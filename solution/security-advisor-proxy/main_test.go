package main

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestLoadConfigRequiresEndpoint(t *testing.T) {
	t.Setenv("LLM_ENDPOINT", "")

	_, err := loadConfig()
	if err == nil {
		t.Fatal("expected an error when LLM_ENDPOINT is missing")
	}
}

func TestLoadConfigDefaultsOpenAIStyleAPIKey(t *testing.T) {
	t.Setenv("LLM_ENDPOINT", "https://example.test")
	t.Setenv("LLM_API_KEY", "test-key")
	t.Setenv("LISTEN_ADDR", "")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig() error = %v", err)
	}

	if cfg.ListenAddr != defaultListenAddr {
		t.Fatalf("ListenAddr = %q, want %q", cfg.ListenAddr, defaultListenAddr)
	}
	if cfg.AuthHeader != defaultAuthHeader {
		t.Fatalf("AuthHeader = %q, want %q", cfg.AuthHeader, defaultAuthHeader)
	}
	if cfg.AuthValue != "Bearer test-key" {
		t.Fatalf("AuthValue = %q, want bearer token", cfg.AuthValue)
	}
}

func TestLoadConfigUsesCustomAuthHeaderWithRawAPIKey(t *testing.T) {
	t.Setenv("LLM_ENDPOINT", "https://example.test")
	t.Setenv("LLM_AUTH_HEADER", "x-api-key")
	t.Setenv("LLM_API_KEY", "test-key")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig() error = %v", err)
	}

	if cfg.AuthHeader != "x-api-key" {
		t.Fatalf("AuthHeader = %q, want custom header", cfg.AuthHeader)
	}
	if cfg.AuthValue != "test-key" {
		t.Fatalf("AuthValue = %q, want raw API key", cfg.AuthValue)
	}
}

func TestLoadConfigFallbackURL(t *testing.T) {
	t.Setenv("LLM_ENDPOINT", "https://example.test")
	t.Setenv(defaultFallbackEnvVar, "https://fallback.test")

	cfg, err := loadConfig()
	if err != nil {
		t.Fatalf("loadConfig() error = %v", err)
	}
	if cfg.FallbackUpstreamURL == nil {
		t.Fatal("FallbackUpstreamURL = nil, want parsed URL")
	}
	if cfg.FallbackUpstreamURL.String() != "https://fallback.test" {
		t.Fatalf("FallbackUpstreamURL = %q, want %q", cfg.FallbackUpstreamURL.String(), "https://fallback.test")
	}
}

func TestProxyForwardsRequestToUpstream(t *testing.T) {
	var gotMethod, gotPath, gotQuery, gotBody, gotAuth, gotForwardedHost string

	proxy := newReverseProxy(config{
		UpstreamURL: mustParseURL(t, "https://upstream.test/llm"),
		AuthHeader:  "Authorization",
		AuthValue:   "Bearer upstream-token",
	}, slog.Default())
	proxy.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		gotAuth = r.Header.Get("Authorization")
		gotForwardedHost = r.Header.Get("X-Forwarded-Host")

		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("ReadAll() error = %v", err)
		}
		gotBody = string(body)

		return &http.Response{
			StatusCode: http.StatusCreated,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
			Request:    r,
		}, nil
	})

	req := httptest.NewRequest(http.MethodPost, "http://proxy.test/v1/messages?stream=true", strings.NewReader(`{"prompt":"hello"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Host = "proxy.test"

	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("response status = %d, want %d; body: %s", rec.Code, http.StatusCreated, rec.Body.String())
	}
	if rec.Body.String() != `{"ok":true}` {
		t.Fatalf("response body = %q, want upstream response", rec.Body.String())
	}
	if gotMethod != http.MethodPost {
		t.Fatalf("method = %q, want POST", gotMethod)
	}
	if gotPath != "/llm/v1/messages" {
		t.Fatalf("path = %q, want joined upstream/request path", gotPath)
	}
	if gotQuery != "stream=true" {
		t.Fatalf("query = %q, want request query", gotQuery)
	}
	if gotBody != `{"prompt":"hello"}` {
		t.Fatalf("body = %q, want original body", gotBody)
	}
	if gotAuth != "Bearer upstream-token" {
		t.Fatalf("Authorization = %q, want configured upstream auth", gotAuth)
	}
	if gotForwardedHost != "proxy.test" {
		t.Fatalf("X-Forwarded-Host = %q, want inbound host", gotForwardedHost)
	}
}

func TestHealthzIsLocal(t *testing.T) {
	handler := newHandler(config{UpstreamURL: mustParseURL(t, "https://upstream.test")}, slog.Default())
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://proxy.test/healthz", nil)

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("response status = %d, want %d", rec.Code, http.StatusOK)
	}
	if rec.Body.String() != "ok\n" {
		t.Fatalf("response body = %q, want health response", rec.Body.String())
	}
}

func TestProxyFallbackOn429ForMatchingRequest(t *testing.T) {
	var primaryCalls int
	var fallbackCalls int
	var fallbackPath string
	var fallbackBody string

	proxy := newReverseProxy(config{
		UpstreamURL:         mustParseURL(t, "https://primary.test"),
		FallbackUpstreamURL: mustParseURL(t, "https://fallback.test"),
	}, slog.Default())
	proxy.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "primary.test":
			primaryCalls++
			return &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"error":"rate_limited"}`)),
				Request:    r,
			}, nil
		case "fallback.test":
			fallbackCalls++
			fallbackPath = r.URL.Path
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatalf("ReadAll() error = %v", err)
			}
			fallbackBody = string(body)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"provider":"fallback"}`)),
				Request:    r,
			}, nil
		default:
			t.Fatalf("unexpected host = %q", r.URL.Host)
			return nil, nil
		}
	})

	body := `{"system":[{"type":"text","text":"ignored"},{"type":"text","text":"You are a security monitor for autonomous AI coding agents.\nextra"}]}`
	req := httptest.NewRequest(http.MethodPost, "http://proxy.test/v1/messages", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	proxy.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("response status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if rec.Body.String() != `{"provider":"fallback"}` {
		t.Fatalf("response body = %q, want fallback response", rec.Body.String())
	}
	if primaryCalls != 1 {
		t.Fatalf("primary calls = %d, want 1", primaryCalls)
	}
	if fallbackCalls != 1 {
		t.Fatalf("fallback calls = %d, want 1", fallbackCalls)
	}
	if fallbackPath != "/v1/messages" {
		t.Fatalf("fallback path = %q, want %q", fallbackPath, "/v1/messages")
	}
	if fallbackBody != body {
		t.Fatalf("fallback body = %q, want original request body", fallbackBody)
	}
}

func TestProxyDoesNotFallbackWhenRequestDoesNotMatch(t *testing.T) {
	var primaryCalls int
	var fallbackCalls int

	proxy := newReverseProxy(config{
		UpstreamURL:         mustParseURL(t, "https://primary.test"),
		FallbackUpstreamURL: mustParseURL(t, "https://fallback.test"),
	}, slog.Default())
	proxy.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "primary.test":
			primaryCalls++
			return &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"error":"rate_limited"}`)),
				Request:    r,
			}, nil
		case "fallback.test":
			fallbackCalls++
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"provider":"fallback"}`)),
				Request:    r,
			}, nil
		default:
			t.Fatalf("unexpected host = %q", r.URL.Host)
			return nil, nil
		}
	})

	body := `{"system":[{"type":"text","text":"some other prompt"}]}`
	req := httptest.NewRequest(http.MethodPost, "http://proxy.test/v1/messages", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	proxy.ServeHTTP(rec, req)

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("response status = %d, want %d", rec.Code, http.StatusTooManyRequests)
	}
	if primaryCalls != 1 {
		t.Fatalf("primary calls = %d, want 1", primaryCalls)
	}
	if fallbackCalls != 0 {
		t.Fatalf("fallback calls = %d, want 0", fallbackCalls)
	}
}

func mustParseURL(t *testing.T, rawURL string) *url.URL {
	t.Helper()

	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("url.Parse(%q) error = %v", rawURL, err)
	}
	return parsedURL
}

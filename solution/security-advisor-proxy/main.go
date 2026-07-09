package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	defaultListenAddr       = ":8080"
	defaultAuthHeader       = "Authorization"
	securityMonitorPrefix   = "You are a security monitor for autonomous AI coding agents."
	defaultFallbackEnvVar   = "LLM_FALLBACK_ENDPOINT"
	defaultFallbackPathHint = "/v1/messages"
)

type config struct {
	ListenAddr          string
	UpstreamURL         *url.URL
	AuthHeader          string
	AuthValue           string
	FallbackUpstreamURL *url.URL
	FallbackAuthHeader  string
	FallbackAuthValue   string
}

type fallbackEligibleKey struct{}
type inboundPathKey struct{}
type inboundQueryKey struct{}

type messagesRequest struct {
	System []messageBlock `json:"system"`
}

type messageBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

	cfg, err := loadConfig()
	if err != nil {
		logger.Error("invalid configuration", "error", err)
		os.Exit(1)
	}

	server := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           newHandler(cfg, logger),
		ReadHeaderTimeout: 15 * time.Second,
	}

	logger.Info("starting LLM proxy", "listen_addr", cfg.ListenAddr, "upstream", cfg.UpstreamURL.String())
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

func loadConfig() (config, error) {
	upstreamURL, err := parseEndpointEnv("LLM_ENDPOINT", true)
	if err != nil {
		return config{}, err
	}

	authHeader := strings.TrimSpace(os.Getenv("LLM_AUTH_HEADER"))
	authValue := strings.TrimSpace(os.Getenv("LLM_AUTH_VALUE"))
	apiKey := strings.TrimSpace(os.Getenv("LLM_API_KEY"))

	if authValue != "" && authHeader == "" {
		authHeader = defaultAuthHeader
	}
	if authValue == "" && apiKey != "" {
		if authHeader == "" {
			authHeader = defaultAuthHeader
			authValue = "Bearer " + apiKey
		} else {
			authValue = apiKey
		}
	}

	fallbackURL, err := parseEndpointEnv(defaultFallbackEnvVar, false)
	if err != nil {
		return config{}, err
	}

	fallbackAuthHeader := strings.TrimSpace(os.Getenv("LLM_FALLBACK_AUTH_HEADER"))
	fallbackAuthValue := strings.TrimSpace(os.Getenv("LLM_FALLBACK_AUTH_VALUE"))
	fallbackAPIKey := strings.TrimSpace(os.Getenv("LLM_FALLBACK_API_KEY"))

	if fallbackAuthValue != "" && fallbackAuthHeader == "" {
		fallbackAuthHeader = defaultAuthHeader
	}
	if fallbackAuthValue == "" && fallbackAPIKey != "" {
		if fallbackAuthHeader == "" {
			fallbackAuthHeader = defaultAuthHeader
			fallbackAuthValue = "Bearer " + fallbackAPIKey
		} else {
			fallbackAuthValue = fallbackAPIKey
		}
	}

	return config{
		ListenAddr:          valueOrDefault(strings.TrimSpace(os.Getenv("LISTEN_ADDR")), defaultListenAddr),
		UpstreamURL:         upstreamURL,
		AuthHeader:          authHeader,
		AuthValue:           authValue,
		FallbackUpstreamURL: fallbackURL,
		FallbackAuthHeader:  fallbackAuthHeader,
		FallbackAuthValue:   fallbackAuthValue,
	}, nil
}

func newHandler(cfg config, logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.Handle("/", newReverseProxy(cfg, logger))
	return mux
}

func newReverseProxy(cfg config, logger *slog.Logger) *httputil.ReverseProxy {
	proxy := httputil.NewSingleHostReverseProxy(cfg.UpstreamURL)
	proxy.FlushInterval = 100 * time.Millisecond

	baseDirector := proxy.Director
	proxy.Director = func(req *http.Request) {
		inboundHost := req.Host
		inboundPath := req.URL.Path
		inboundQuery := req.URL.RawQuery

		putRequestContextValue(req, inboundPathKey{}, inboundPath)
		putRequestContextValue(req, inboundQueryKey{}, inboundQuery)

		if cfg.FallbackUpstreamURL != nil && requestIsFallbackCandidate(req) {
			putRequestContextValue(req, fallbackEligibleKey{}, inspectAndPrepareFallbackRequest(req, logger))
		} else {
			putRequestContextValue(req, fallbackEligibleKey{}, false)
		}

		baseDirector(req)
		req.Host = cfg.UpstreamURL.Host

		if inboundHost != "" {
			req.Header.Set("X-Forwarded-Host", inboundHost)
		}
		if cfg.AuthHeader != "" && cfg.AuthValue != "" {
			req.Header.Set(cfg.AuthHeader, cfg.AuthValue)
		}
	}

	proxy.ModifyResponse = func(resp *http.Response) error {
		if cfg.FallbackUpstreamURL == nil || resp.StatusCode != http.StatusTooManyRequests || resp.Request == nil {
			return nil
		}
		if !requestMarkedForFallback(resp.Request) {
			return nil
		}

		fallbackResp, err := sendFallbackRequest(resp.Request, cfg, proxy.Transport)
		if err != nil {
			logger.Warn("fallback retry failed", "error", err)
			return nil
		}

		_ = resp.Body.Close()
		*resp = *fallbackResp
		logger.Info("request forwarded to fallback upstream after 429", "path", fallbackResp.Request.URL.Path)
		return nil
	}

	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		logger.Error("proxy request failed", "method", r.Method, "path", r.URL.Path, "error", err)
		http.Error(w, "bad gateway\n", http.StatusBadGateway)
	}

	return proxy
}

func valueOrDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func parseEndpointEnv(envName string, required bool) (*url.URL, error) {
	endpoint := strings.TrimSpace(os.Getenv(envName))
	if endpoint == "" {
		if required {
			return nil, fmt.Errorf("%s is required", envName)
		}
		return nil, nil
	}

	parsedURL, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", envName, err)
	}
	if parsedURL.Scheme != "http" && parsedURL.Scheme != "https" {
		return nil, fmt.Errorf("%s must start with http:// or https://", envName)
	}
	if parsedURL.Host == "" {
		return nil, fmt.Errorf("%s must include a host", envName)
	}

	return parsedURL, nil
}

func requestIsFallbackCandidate(req *http.Request) bool {
	if req.URL.Path != defaultFallbackPathHint {
		return false
	}

	mediaType, _, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
	if err != nil {
		return false
	}
	return strings.EqualFold(mediaType, "application/json")
}

func inspectAndPrepareFallbackRequest(req *http.Request, logger *slog.Logger) bool {
	if req.Body == nil {
		return false
	}

	bodyBytes, err := io.ReadAll(req.Body)
	if err != nil {
		logger.Warn("failed to read request body for fallback inspection", "error", err)
		return false
	}
	_ = req.Body.Close()

	req.Body = io.NopCloser(bytes.NewReader(bodyBytes))
	req.ContentLength = int64(len(bodyBytes))
	req.GetBody = func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(bodyBytes)), nil
	}

	return messagePayloadMatches(bodyBytes)
}

func messagePayloadMatches(body []byte) bool {
	var payload messagesRequest
	if err := json.Unmarshal(body, &payload); err != nil {
		return false
	}

	for _, block := range payload.System {
		if !strings.EqualFold(block.Type, "text") {
			continue
		}
		if strings.HasPrefix(block.Text, securityMonitorPrefix) {
			return true
		}
	}
	return false
}

func putRequestContextValue(req *http.Request, key, value any) {
	updated := req.WithContext(context.WithValue(req.Context(), key, value))
	*req = *updated
}

func requestMarkedForFallback(req *http.Request) bool {
	eligible, ok := req.Context().Value(fallbackEligibleKey{}).(bool)
	return ok && eligible
}

func sendFallbackRequest(original *http.Request, cfg config, transport http.RoundTripper) (*http.Response, error) {
	if original.GetBody == nil {
		return nil, errors.New("request body is not replayable")
	}

	body, err := original.GetBody()
	if err != nil {
		return nil, fmt.Errorf("rebuild request body: %w", err)
	}

	inboundPath, _ := original.Context().Value(inboundPathKey{}).(string)
	inboundQuery, _ := original.Context().Value(inboundQueryKey{}).(string)
	if inboundPath == "" {
		inboundPath = original.URL.Path
	}
	if inboundQuery == "" {
		inboundQuery = original.URL.RawQuery
	}

	fallbackReq := original.Clone(original.Context())
	fallbackReq.Body = body
	fallbackReq.GetBody = original.GetBody
	fallbackReq.URL.Scheme = cfg.FallbackUpstreamURL.Scheme
	fallbackReq.URL.Host = cfg.FallbackUpstreamURL.Host
	fallbackReq.URL.Path = singleJoiningSlash(cfg.FallbackUpstreamURL.Path, inboundPath)
	fallbackReq.URL.RawPath = ""
	fallbackReq.URL.RawQuery = joinQuery(cfg.FallbackUpstreamURL.RawQuery, inboundQuery)
	fallbackReq.Host = cfg.FallbackUpstreamURL.Host

	if cfg.FallbackAuthHeader != "" && cfg.FallbackAuthValue != "" {
		fallbackReq.Header.Set(cfg.FallbackAuthHeader, cfg.FallbackAuthValue)
	}

	transportToUse := transport
	if transportToUse == nil {
		transportToUse = http.DefaultTransport
	}
	return transportToUse.RoundTrip(fallbackReq)
}

func joinQuery(targetQuery, requestQuery string) string {
	if targetQuery == "" || requestQuery == "" {
		return targetQuery + requestQuery
	}
	return targetQuery + "&" + requestQuery
}

func singleJoiningSlash(a, b string) string {
	aHasSlash := strings.HasSuffix(a, "/")
	bHasSlash := strings.HasPrefix(b, "/")
	switch {
	case aHasSlash && bHasSlash:
		return a + b[1:]
	case !aHasSlash && !bHasSlash:
		return a + "/" + b
	default:
		return a + b
	}
}

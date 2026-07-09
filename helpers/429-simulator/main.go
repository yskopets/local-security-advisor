package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
)

type config struct {
	ListenAddr  string
	HeadersFile string
	BodyFile    string
	StatusCode  int
}

func loadConfig() config {
	return config{
		ListenAddr:  getEnv("LISTEN_ADDR", ":8080"),
		HeadersFile: getEnv("RESPONSE_HEADERS_FILE", "anthropic_response_headers.json"),
		BodyFile:    getEnv("RESPONSE_BODY_FILE", "anthropic_response_body.json"),
		StatusCode:  getEnvInt("RESPONSE_STATUS_CODE", 429),
	}
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}

	n, err := strconv.Atoi(v)
	if err != nil || n < 100 || n > 999 {
		log.Printf("invalid %s=%q, using %d", key, v, fallback)
		return fallback
	}
	return n
}

func loadHeaders(path string) (map[string]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read headers file: %w", err)
	}

	var headers map[string]string
	if err := json.Unmarshal(b, &headers); err != nil {
		return nil, fmt.Errorf("parse headers JSON: %w", err)
	}
	if headers == nil {
		headers = map[string]string{}
	}
	return headers, nil
}

func main() {
	cfg := loadConfig()

	headers, err := loadHeaders(cfg.HeadersFile)
	if err != nil {
		log.Fatalf("failed to load headers: %v", err)
	}

	body, err := os.ReadFile(cfg.BodyFile)
	if err != nil {
		log.Fatalf("failed to load body: %v", err)
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for k, v := range headers {
			w.Header().Set(k, v)
		}
		w.WriteHeader(cfg.StatusCode)
		_, _ = w.Write(body)
	})

	log.Printf("serving %s on %s (headers=%s body=%s status=%d)", cfg.BodyFile, cfg.ListenAddr, cfg.HeadersFile, cfg.BodyFile, cfg.StatusCode)
	if err := http.ListenAndServe(cfg.ListenAddr, handler); err != nil {
		log.Fatalf("server error: %v", err)
	}
}

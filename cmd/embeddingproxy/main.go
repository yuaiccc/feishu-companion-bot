package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"feishu-companion-bot/internal/memory"
)

const (
	defaultListenAddress = "127.0.0.1:9622"
	maxBatchSize         = 64
	maxTextBytes         = 512 * 1024
)

type proxy struct {
	embedder memory.Embedder
	model    string
	apiKey   string
}

type embeddingRequest struct {
	Model      string          `json:"model"`
	Input      json.RawMessage `json:"input"`
	Dimensions int             `json:"dimensions"`
}

type embeddingDatum struct {
	Object    string    `json:"object"`
	Embedding []float32 `json:"embedding"`
	Index     int       `json:"index"`
}

func main() {
	baseURL := strings.TrimSpace(os.Getenv("ARK_EMBEDDING_BASE_URL"))
	apiKey := strings.TrimSpace(os.Getenv("ARK_EMBEDDING_API_KEY"))
	model := strings.TrimSpace(os.Getenv("ARK_EMBEDDING_MODEL"))
	localAPIKey := strings.TrimSpace(os.Getenv("EMBEDDING_PROXY_API_KEY"))
	dimension := envInt("ARK_EMBEDDING_DIMENSION", 1024)
	listenAddress := strings.TrimSpace(os.Getenv("EMBEDDING_PROXY_LISTEN"))
	if listenAddress == "" {
		listenAddress = defaultListenAddress
	}
	if baseURL == "" || apiKey == "" || model == "" || localAPIKey == "" {
		log.Fatal("ARK_EMBEDDING_BASE_URL, ARK_EMBEDDING_API_KEY, ARK_EMBEDDING_MODEL, and EMBEDDING_PROXY_API_KEY are required")
	}
	host, _, err := net.SplitHostPort(listenAddress)
	if err != nil || (host != "127.0.0.1" && host != "localhost" && host != "::1") {
		log.Fatalf("embedding proxy must listen on loopback, got %q", listenAddress)
	}

	handler := &proxy{
		embedder: memory.NewArkEmbedder(baseURL, apiKey, model, dimension),
		model:    model,
		apiKey:   localAPIKey,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", handler.health)
	mux.HandleFunc("/v1/embeddings", handler.embeddings)
	server := &http.Server{
		Addr:              listenAddress,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      5 * time.Minute,
		IdleTimeout:       60 * time.Second,
	}
	log.Printf("Ark Agent Plan embedding proxy listening on %s model=%s dim=%d", listenAddress, model, dimension)
	log.Fatal(server.ListenAndServe())
}

func (p *proxy) health(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"status":"ok"}`))
}

func (p *proxy) embeddings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "POST required")
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+p.apiKey {
		writeError(w, http.StatusUnauthorized, "invalid_api_key", "invalid local proxy API key")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxTextBytes)
	var request embeddingRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON request")
		return
	}
	texts, err := decodeInput(request.Input)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if len(texts) == 0 || len(texts) > maxBatchSize {
		writeError(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("input batch must contain 1-%d texts", maxBatchSize))
		return
	}

	data := make([]embeddingDatum, 0, len(texts))
	for index, text := range texts {
		if strings.TrimSpace(text) == "" {
			writeError(w, http.StatusBadRequest, "invalid_request", "input text must not be empty")
			return
		}
		vector, embedErr := p.embedder.Embed(text)
		if embedErr != nil {
			log.Printf("Agent Plan embedding request failed: %v", embedErr)
			writeError(w, http.StatusBadGateway, "upstream_error", "Agent Plan embedding request failed")
			return
		}
		data = append(data, embeddingDatum{Object: "embedding", Embedding: vector, Index: index})
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"object": "list",
		"data":   data,
		"model":  p.model,
		"usage": map[string]int{
			"prompt_tokens": 0,
			"total_tokens":  0,
		},
	})
}

func decodeInput(raw json.RawMessage) ([]string, error) {
	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		return []string{single}, nil
	}
	var batch []string
	if err := json.Unmarshal(raw, &batch); err != nil {
		return nil, fmt.Errorf("input must be a string or an array of strings")
	}
	return batch, nil
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]string{
			"code":    code,
			"message": message,
			"type":    code,
		},
	})
}

func envInt(name string, fallback int) int {
	value, err := strconv.Atoi(strings.TrimSpace(os.Getenv(name)))
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}

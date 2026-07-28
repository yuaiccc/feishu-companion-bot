package memory

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
)

// Embedder produces vector embeddings for text.
type Embedder interface {
	Embed(text string) ([]float32, error)
}

// NewProviderEmbedder creates the configured embedding backend. Ark uses the
// Agent Plan multimodal endpoint for text embeddings; Ollama remains available
// for deployments that intentionally keep embeddings local.
func NewProviderEmbedder(provider, baseURL, apiKey, model, ollamaBaseURL, ollamaModel string, dimension int) Embedder {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "ark", "volcengine", "agent-plan", "ark-agent-plan":
		return NewArkEmbedder(baseURL, apiKey, model, dimension)
	case "ollama":
		return NewOllamaEmbedder(ollamaBaseURL, ollamaModel)
	default:
		return &HashEmbedder{}
	}
}

// HashEmbedder is a local fallback that produces deterministic
// "fake" embeddings from content hash. Privacy-safe since no external call.
type HashEmbedder struct{}

func (e *HashEmbedder) Embed(text string) ([]float32, error) {
	h := sha256.Sum256([]byte(text))
	vec := make([]float32, 256)
	for i := 0; i < 256; i++ {
		vec[i] = float32(h[i%32]) / 255.0
	}
	normalize(vec)
	return vec, nil
}

// OllamaEmbedder calls a local Ollama server for real embeddings.
type OllamaEmbedder struct {
	BaseURL string
	Model   string
	Timeout time.Duration
}

func NewOllamaEmbedder(baseURL, model string) *OllamaEmbedder {
	return &OllamaEmbedder{
		BaseURL: strings.TrimSuffix(baseURL, "/"),
		Model:   model,
		Timeout: 30 * time.Second,
	}
}

func (e *OllamaEmbedder) Embed(text string) ([]float32, error) {
	if e.BaseURL == "" || e.Model == "" {
		return nil, fmt.Errorf("ollama: baseURL or model not configured")
	}

	body, _ := json.Marshal(map[string]string{
		"model":  e.Model,
		"prompt": text,
	})
	req, err := http.NewRequest("POST", e.BaseURL+"/api/embeddings", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: e.Timeout}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("ollama: status %d: %s", resp.StatusCode, string(bodyBytes))
	}

	var result struct {
		Embedding []float32 `json:"embedding"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}
	return result.Embedding, nil
}

// ArkEmbedder calls Volcengine Ark's multimodal embeddings API. Agent Plan
// subscribers must provide a base URL ending in /api/plan/v3 so requests stay
// inside the package instead of falling through to the pay-as-you-go endpoint.
type ArkEmbedder struct {
	BaseURL   string
	APIKey    string
	Model     string
	Dimension int
	Timeout   time.Duration
}

func NewArkEmbedder(baseURL, apiKey, model string, dimension int) *ArkEmbedder {
	if dimension <= 0 {
		dimension = 1024
	}
	return &ArkEmbedder{
		BaseURL:   strings.TrimSuffix(baseURL, "/"),
		APIKey:    strings.TrimSpace(apiKey),
		Model:     strings.TrimSpace(model),
		Dimension: dimension,
		Timeout:   30 * time.Second,
	}
}

func (e *ArkEmbedder) endpoint() string {
	if strings.HasSuffix(e.BaseURL, "/embeddings/multimodal") {
		return e.BaseURL
	}
	return e.BaseURL + "/embeddings/multimodal"
}

func (e *ArkEmbedder) Embed(text string) ([]float32, error) {
	if e.BaseURL == "" || e.APIKey == "" || e.Model == "" {
		return nil, fmt.Errorf("ark embedding: baseURL, API key, or model not configured")
	}
	if !strings.Contains(strings.ToLower(e.BaseURL), "/api/plan/v3") {
		return nil, fmt.Errorf("ark embedding: refusing non-Agent-Plan base URL %q", e.BaseURL)
	}

	body, err := json.Marshal(struct {
		Model          string           `json:"model"`
		Input          []map[string]any `json:"input"`
		Dimensions     int              `json:"dimensions"`
		EncodingFormat string           `json:"encoding_format"`
	}{
		Model: e.Model,
		Input: []map[string]any{{
			"type": "text",
			"text": text,
		}},
		Dimensions:     e.Dimension,
		EncodingFormat: "float",
	})
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequest(http.MethodPost, e.endpoint(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+e.APIKey)
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: e.Timeout}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("ark embedding: status %d: %s", resp.StatusCode, strings.TrimSpace(string(bodyBytes)))
	}

	var result struct {
		Data struct {
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("ark embedding: decode response: %w", err)
	}
	if len(result.Data.Embedding) != e.Dimension {
		return nil, fmt.Errorf("ark embedding: expected %d dimensions, got %d", e.Dimension, len(result.Data.Embedding))
	}
	return result.Data.Embedding, nil
}

// CosineSim computes cosine similarity between two vectors.
func CosineSim(a, b []float32) float32 {
	if len(a) != len(b) || len(a) == 0 {
		return 0
	}
	var dot, na, nb float32
	for i := range a {
		dot += a[i] * b[i]
		na += a[i] * a[i]
		nb += b[i] * b[i]
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (float32(math.Sqrt(float64(na))) * float32(math.Sqrt(float64(nb))))
}

func normalize(v []float32) {
	var norm float32
	for _, x := range v {
		norm += x * x
	}
	if norm == 0 {
		return
	}
	norm = float32(math.Sqrt(float64(norm)))
	for i := range v {
		v[i] /= norm
	}
}

// SearchOptions controls the retrieval phase.
type SearchOptions struct {
	TopK        int
	MinScore    float32
	FilterOwner string // "owner" or "target"
}

// SearchStore augments Store with embedding-based retrieval.
type SearchStore struct {
	*Store
	embedder Embedder
}

// NewSearchStore creates a search-capable memory store.
func NewSearchStore(profileID, dataDir string, embedder Embedder) (*SearchStore, error) {
	store, err := NewStore(profileID, dataDir)
	if err != nil {
		return nil, err
	}
	if embedder == nil {
		embedder = &HashEmbedder{}
	}
	return &SearchStore{Store: store, embedder: embedder}, nil
}

// SemanticSearch finds memories by embedding similarity.
func (s *SearchStore) SemanticSearch(query string, opts SearchOptions) []string {
	if opts.TopK <= 0 {
		opts.TopK = 5
	}
	queryVec, err := s.embedder.Embed(query)
	if err != nil || queryVec == nil {
		return KeywordSearch(s.Store, query, opts.TopK, opts.FilterOwner)
	}

	var scored []struct {
		text  string
		score float32
	}

	for _, m := range s.All() {
		// visibility filter
		if opts.FilterOwner == "owner" && m.Visibility == VisPrivate {
			continue
		}
		if opts.FilterOwner == "target" && (m.Visibility == VisOwnerOnly || m.Visibility == VisPrivate) {
			continue
		}

		memVec, err := s.embedder.Embed(m.Content)
		if err != nil || memVec == nil {
			continue
		}
		score := CosineSim(queryVec, memVec)
		if score >= opts.MinScore {
			scored = append(scored, struct {
				text  string
				score float32
			}{m.Content, score})
		}
	}

	// sort by score descending
	for i := 0; i < len(scored); i++ {
		for j := i + 1; j < len(scored); j++ {
			if scored[j].score > scored[i].score {
				scored[i], scored[j] = scored[j], scored[i]
			}
		}
	}

	var results []string
	for i := 0; i < min(opts.TopK, len(scored)); i++ {
		results = append(results, scored[i].text)
	}
	return results
}

// KeywordSearch does simple substring matching.
func KeywordSearch(store *Store, query string, topK int, filterOwner string) []string {
	if topK <= 0 {
		topK = 5
	}
	lower := strings.ToLower(query)
	var matched []Memory
	for _, m := range store.All() {
		if filterOwner == "owner" && m.Visibility == VisPrivate {
			continue
		}
		if filterOwner == "target" && (m.Visibility == VisOwnerOnly || m.Visibility == VisPrivate) {
			continue
		}
		if strings.Contains(strings.ToLower(m.Content), lower) {
			matched = append(matched, m)
		}
	}
	if len(matched) > topK {
		matched = matched[:topK]
	}
	var results []string
	for _, m := range matched {
		results = append(results, m.Content)
	}
	return results
}

// KeywordSearch does simple substring matching on the search store.
func (s *SearchStore) KeywordSearch(query string, opts SearchOptions) []string {
	return KeywordSearch(s.Store, query, opts.TopK, opts.FilterOwner)
}

// Search delegates to KeywordSearch for backward compatibility with Store.Search.
func (s *SearchStore) Search(query string, audience string) []string {
	return s.KeywordSearch(query, SearchOptions{TopK: 5, FilterOwner: audience})
}

func (s *SearchStore) SearchRelevant(query string, audience string) []RetrievedMemory {
	texts := s.Search(query, audience)
	results := make([]RetrievedMemory, 0, len(texts))
	for _, text := range texts {
		results = append(results, RetrievedMemory{
			Text:       text,
			MemoryType: InferMemoryType(text),
			SourceType: "local_memory",
			Importance: NormalizeImportance(0, InferMemoryType(text)),
			Confidence: NormalizeConfidence(0, InferMemoryType(text)),
		})
	}
	sortRetrievedMemories(results)
	return results
}

// Delete removes a memory by ID.
func (s *SearchStore) Delete(id string) error {
	return s.Store.Delete(id)
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

var _ = json.Marshal // compile check

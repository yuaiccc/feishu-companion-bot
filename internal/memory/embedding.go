package memory

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strings"
	"sync"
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
	embedder   Embedder
	vectorMu   sync.RWMutex
	vectorMemo map[string][]float32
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
	return &SearchStore{Store: store, embedder: embedder, vectorMemo: make(map[string][]float32)}, nil
}

// SemanticSearch finds memories by embedding similarity.
func (s *SearchStore) SemanticSearch(query string, opts SearchOptions) []string {
	retrieved := s.searchSemantic(query, opts.FilterOwner, opts.TopK, opts.MinScore)
	results := make([]string, 0, len(retrieved))
	for _, item := range retrieved {
		results = append(results, item.Text)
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

// Search performs semantic retrieval while retaining the MemoryStore API.
func (s *SearchStore) Search(query string, audience string) []string {
	results := s.SearchRelevantWithOptions(query, audience, RetrievalOptions{TopK: 5, IncludeBotMemory: true})
	texts := make([]string, 0, len(results))
	for _, result := range results {
		texts = append(texts, result.Text)
	}
	return texts
}

func (s *SearchStore) SearchRelevant(query string, audience string) []RetrievedMemory {
	return s.SearchRelevantWithOptions(query, audience, RetrievalOptions{TopK: 8, IncludeBotMemory: true})
}

func (s *SearchStore) SearchRelevantWithOptions(query, audience string, opts RetrievalOptions) []RetrievedMemory {
	if !opts.IncludeBotMemory {
		return nil
	}
	if opts.TopK <= 0 {
		opts.TopK = 8
	}
	// Positive cosine alone is not enough for semantic relevance: modern
	// embedding models often assign a small positive score to unrelated prose.
	results := s.searchSemantic(query, audience, opts.TopK, 0.35)
	if len(results) == 0 {
		results = s.keywordRetrieved(query, audience, opts.TopK)
	}
	s.Store.mu.Lock()
	s.Store.touchRetrieved(results)
	s.Store.mu.Unlock()
	return results
}

type semanticResult struct {
	memory RetrievedMemory
	score  float32
}

func (s *SearchStore) searchSemantic(query, audience string, topK int, minScore float32) []RetrievedMemory {
	query = strings.TrimSpace(query)
	if query == "" || s.embedder == nil {
		return nil
	}
	queryVec, err := s.embedder.Embed(query)
	if err != nil || len(queryVec) == 0 {
		return nil
	}

	memories := s.All()
	scored := make([]semanticResult, 0, len(memories))
	var scoredMu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, item := range memories {
		if IsExpired(item.ExpiresAt) || !s.Store.visibleTo(item, audience) {
			continue
		}
		item := item
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			vector, vectorErr := s.memoryVector(item)
			<-sem
			if vectorErr != nil || len(vector) == 0 {
				return
			}
			score := CosineSim(queryVec, vector)
			if score < minScore {
				return
			}
			result := retrievedFromMemory(item)
			scoredMu.Lock()
			scored = append(scored, semanticResult{memory: result, score: score})
			scoredMu.Unlock()
		}()
	}
	wg.Wait()
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].score == scored[j].score {
			return scored[i].memory.Importance > scored[j].memory.Importance
		}
		return scored[i].score > scored[j].score
	})
	if len(scored) > topK {
		scored = scored[:topK]
	}
	results := make([]RetrievedMemory, 0, len(scored))
	for _, item := range scored {
		results = append(results, item.memory)
	}
	return results
}

func (s *SearchStore) memoryVector(item Memory) ([]float32, error) {
	// Derive the cache key from the current content. A caller may update an
	// existing Memory while accidentally retaining its old persisted Hash.
	key := HashContent(item.Content)
	s.vectorMu.RLock()
	cached := s.vectorMemo[key]
	s.vectorMu.RUnlock()
	if len(cached) > 0 {
		return cached, nil
	}
	vector, err := s.embedder.Embed(item.Content)
	if err != nil || len(vector) == 0 {
		return vector, err
	}
	s.vectorMu.Lock()
	s.vectorMemo[key] = vector
	s.vectorMu.Unlock()
	return vector, nil
}

func (s *SearchStore) keywordRetrieved(query, audience string, topK int) []RetrievedMemory {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return nil
	}
	results := make([]RetrievedMemory, 0, topK)
	for _, item := range s.All() {
		if IsExpired(item.ExpiresAt) || !s.Store.visibleTo(item, audience) ||
			!strings.Contains(strings.ToLower(item.Content), query) {
			continue
		}
		results = append(results, retrievedFromMemory(item))
		if len(results) >= topK {
			break
		}
	}
	return results
}

func retrievedFromMemory(item Memory) RetrievedMemory {
	memoryType := NormalizeMemoryType(item.MemoryType, item.Content)
	return RetrievedMemory{
		ID:         item.ID,
		Text:       item.Content,
		MemoryType: memoryType,
		SourceType: item.SourceType,
		Importance: NormalizeImportance(item.Importance, memoryType),
		Confidence: NormalizeConfidence(item.Confidence, memoryType),
		LastUsedAt: item.LastUsedAt,
		ExpiresAt:  item.ExpiresAt,
		CreatedAt:  item.CreatedAt,
	}
}

// Delete removes a memory by ID.
func (s *SearchStore) Delete(id string) error {
	return s.Store.Delete(id)
}

var _ = json.Marshal // compile check

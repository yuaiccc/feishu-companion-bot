package memory

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type fakeSemanticEmbedder struct {
	mu      sync.Mutex
	vectors map[string][]float32
	calls   map[string]int
}

func (f *fakeSemanticEmbedder) Embed(text string) ([]float32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[text]++
	return f.vectors[text], nil
}

func TestArkEmbedderUsesAgentPlanMultimodalEndpoint(t *testing.T) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/plan/v3/embeddings/multimodal" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("authorization = %q", got)
		}
		var request struct {
			Model      string `json:"model"`
			Dimensions int    `json:"dimensions"`
			Input      []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if request.Model != "doubao-embedding-vision-251215" || request.Dimensions != 3 {
			t.Errorf("unexpected request: %+v", request)
		}
		if len(request.Input) != 1 || request.Input[0].Type != "text" || request.Input[0].Text != "hello" {
			t.Errorf("unexpected input: %+v", request.Input)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"embedding":[0.1,0.2,0.3],"object":"embedding"}}`))
	}))
	defer server.Close()

	embedder := NewArkEmbedder(server.URL+"/api/plan/v3", "test-key", "doubao-embedding-vision-251215", 3)
	vector, err := embedder.Embed("hello")
	if err != nil {
		t.Fatal(err)
	}
	if len(vector) != 3 {
		t.Fatalf("vector dimensions = %d", len(vector))
	}
}

func TestArkEmbedderRejectsNonPlanURL(t *testing.T) {
	embedder := NewArkEmbedder("https://ark.cn-beijing.volces.com/api/v3", "test-key", "model", 3)
	_, err := embedder.Embed("hello")
	if err == nil || !strings.Contains(err.Error(), "refusing non-Agent-Plan") {
		t.Fatalf("expected Agent Plan URL error, got %v", err)
	}
}

func TestSearchStoreUsesSemanticRetrievalAndCachesMemoryVectors(t *testing.T) {
	embedder := &fakeSemanticEmbedder{
		vectors: map[string][]float32{
			"平时喝什么":   {1, 0},
			"喜欢无糖饮料":  {1, 0},
			"周末学习 Go": {0, 1},
		},
		calls: make(map[string]int),
	}
	store, err := NewSearchStore("profile", t.TempDir(), embedder)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Add(Memory{ID: "drink", Content: "喜欢无糖饮料", Visibility: VisOwnerOnly}); err != nil {
		t.Fatal(err)
	}
	if err := store.Add(Memory{ID: "code", Content: "周末学习 Go", Visibility: VisOwnerOnly}); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		results := store.SearchRelevant("平时喝什么", "owner")
		if len(results) == 0 || results[0].ID != "drink" {
			t.Fatalf("semantic results = %#v", results)
		}
	}
	if embedder.calls["喜欢无糖饮料"] != 1 || embedder.calls["周末学习 Go"] != 1 {
		t.Fatalf("memory vectors were not cached: %#v", embedder.calls)
	}
}

func TestSearchStoreSemanticRetrievalPreservesVisibility(t *testing.T) {
	embedder := &fakeSemanticEmbedder{
		vectors: map[string][]float32{
			"query":   {1, 0},
			"private": {1, 0},
			"shared":  {0.8, 0.2},
		},
		calls: make(map[string]int),
	}
	store, err := NewSearchStore("profile", t.TempDir(), embedder)
	if err != nil {
		t.Fatal(err)
	}
	_ = store.Add(Memory{ID: "private", Content: "private", Visibility: VisOwnerOnly})
	_ = store.Add(Memory{ID: "shared", Content: "shared", Visibility: VisPublicToTarget})
	results := store.SearchRelevant("query", "target")
	if len(results) != 1 || results[0].ID != "shared" {
		t.Fatalf("target-visible results = %#v", results)
	}
}

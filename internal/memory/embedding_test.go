package memory

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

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

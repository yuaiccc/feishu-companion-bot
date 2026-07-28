package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

type fixedEmbedder struct{}

func (fixedEmbedder) Embed(text string) ([]float32, error) {
	return []float32{float32(len(text)), 1}, nil
}

func TestEmbeddingsConvertsBatchToOpenAIResponse(t *testing.T) {
	handler := &proxy{embedder: fixedEmbedder{}, model: "doubao-embedding-vision-251215", apiKey: "local-key"}
	request := httptest.NewRequest(http.MethodPost, "/v1/embeddings", bytes.NewBufferString(`{"input":["one","three"],"model":"ignored"}`))
	request.Header.Set("Authorization", "Bearer local-key")
	response := httptest.NewRecorder()

	handler.embeddings(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	var body struct {
		Data []embeddingDatum `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Data) != 2 || body.Data[0].Embedding[0] != 3 || body.Data[1].Embedding[0] != 5 {
		t.Fatalf("unexpected response: %+v", body.Data)
	}
}

func TestEmbeddingsRequiresLocalKey(t *testing.T) {
	handler := &proxy{embedder: fixedEmbedder{}, apiKey: "local-key"}
	request := httptest.NewRequest(http.MethodPost, "/v1/embeddings", bytes.NewBufferString(`{"input":"one"}`))
	response := httptest.NewRecorder()

	handler.embeddings(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", response.Code)
	}
}

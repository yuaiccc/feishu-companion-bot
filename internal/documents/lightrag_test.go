package documents

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestLightRAGInsertTrackAndQuery(t *testing.T) {
	const apiKey = "test-key"
	var inserted bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != apiKey {
			http.Error(w, "missing key", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/documents/text":
			var request map[string]any
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("decode insert: %v", err)
			}
			if request["file_source"] != "paper.md" {
				t.Errorf("file_source=%v", request["file_source"])
			}
			inserted = true
			_, _ = w.Write([]byte(`{"track_id":"track-1"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/documents/track_status/track-1":
			_, _ = w.Write([]byte(`{"track_id":"track-1","documents":[{"status":"processed"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/query":
			var request map[string]any
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("decode query: %v", err)
			}
			if request["mode"] != "mix" || request["only_need_context"] != true {
				t.Errorf("unexpected query request: %#v", request)
			}
			_, _ = w.Write([]byte(`{
				"response":"context",
				"references":[{"reference_id":"7","file_path":"paper.md","content":["图谱检索结果"]}]
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, err := newLightRAGClient(server.URL, apiKey, "mix", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	trackID, err := client.insertText(context.Background(), "# Paper", "paper.md")
	if err != nil {
		t.Fatal(err)
	}
	if err := client.waitForTrack(context.Background(), trackID); err != nil {
		t.Fatal(err)
	}
	results, err := client.query(context.Background(), "结论是什么", 3)
	if err != nil {
		t.Fatal(err)
	}
	if !inserted || len(results) != 1 {
		t.Fatalf("inserted=%v results=%#v", inserted, results)
	}
	if results[0].Citation() != "[paper.md#7]" || results[0].Text != "图谱检索结果" {
		t.Fatalf("unexpected result: %#v", results[0])
	}
}

func TestCollectTrackStatuses(t *testing.T) {
	value := map[string]any{
		"status": "processing",
		"documents": []any{
			map[string]any{"status": "processed"},
		},
	}
	statuses := collectStatusStrings(value)
	if len(statuses) != 2 || allStatusesComplete(statuses) {
		t.Fatalf("unexpected statuses: %#v", statuses)
	}
	if !containsStatus([]string{"processed", "failed"}, "failed") {
		t.Fatal("failed status was not detected")
	}
}

func TestLightRAGDuplicateAndNoContext(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/documents/text" {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"detail":"already exists"}`))
			return
		}
		_, _ = w.Write([]byte(`{"response":"Sorry.[no-context]","references":[]}`))
	}))
	defer server.Close()
	client, err := newLightRAGClient(server.URL, "", "mix", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.insertText(context.Background(), "text", "paper.md"); !errors.Is(err, errLightRAGDuplicate) {
		t.Fatalf("duplicate error=%v", err)
	}
	results, err := client.query(context.Background(), "missing", 3)
	if err != nil || len(results) != 0 {
		t.Fatalf("results=%#v err=%v", results, err)
	}
}

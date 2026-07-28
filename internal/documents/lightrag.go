package documents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const maxLightRAGResponseBytes = 4 << 20

var errLightRAGDuplicate = errors.New("document already exists in LightRAG")

type lightRAGHTTPError struct {
	StatusCode int
	Body       string
}

func (e *lightRAGHTTPError) Error() string {
	return fmt.Sprintf("LightRAG returned HTTP %d: %s", e.StatusCode, e.Body)
}

type lightRAGClient struct {
	baseURL    string
	apiKey     string
	queryMode  string
	httpClient *http.Client
}

type lightRAGReference struct {
	ReferenceID string          `json:"reference_id"`
	FilePath    string          `json:"file_path"`
	Content     json.RawMessage `json:"content"`
}

type lightRAGQueryResponse struct {
	Response   string              `json:"response"`
	References []lightRAGReference `json:"references"`
}

func newLightRAGClient(baseURL, apiKey, queryMode string, timeout time.Duration) (*lightRAGClient, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		return nil, fmt.Errorf("LightRAG base URL is empty")
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return nil, fmt.Errorf("invalid LightRAG base URL %q", baseURL)
	}
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	if strings.TrimSpace(queryMode) == "" {
		queryMode = "mix"
	}
	return &lightRAGClient{
		baseURL: baseURL, apiKey: strings.TrimSpace(apiKey), queryMode: queryMode,
		httpClient: &http.Client{Timeout: timeout},
	}, nil
}

func (c *lightRAGClient) health(ctx context.Context) error {
	var response map[string]any
	return c.doJSON(ctx, http.MethodGet, "/health", nil, &response)
}

func (c *lightRAGClient) insertText(ctx context.Context, text, fileSource string) (string, error) {
	request := map[string]any{
		"text":        text,
		"file_source": fileSource,
		"chunking": map[string]any{
			"strategy": "recursive_character",
			"params": map[string]any{
				"chunk_token_size":         1200,
				"chunk_overlap_token_size": 150,
			},
		},
	}
	var response struct {
		TrackID string `json:"track_id"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/documents/text", request, &response); err != nil {
		var httpErr *lightRAGHTTPError
		if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusConflict {
			return "", errLightRAGDuplicate
		}
		return "", err
	}
	if strings.TrimSpace(response.TrackID) == "" {
		return "", fmt.Errorf("LightRAG insert response did not include track_id")
	}
	return response.TrackID, nil
}

func (c *lightRAGClient) waitForTrack(ctx context.Context, trackID string) error {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		var response any
		path := "/documents/track_status/" + url.PathEscape(trackID)
		if err := c.doJSON(ctx, http.MethodGet, path, nil, &response); err != nil {
			return err
		}
		statuses := collectStatusStrings(response)
		if containsStatus(statuses, "failed", "error", "cancelled", "canceled") {
			return fmt.Errorf("LightRAG indexing failed (statuses: %s)", strings.Join(statuses, ", "))
		}
		if len(statuses) > 0 && allStatusesComplete(statuses) {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for LightRAG indexing: %w", ctx.Err())
		case <-ticker.C:
		}
	}
}

func (c *lightRAGClient) query(ctx context.Context, query string, topK int) ([]SearchResult, error) {
	if topK <= 0 {
		topK = 5
	}
	request := map[string]any{
		"query":                 query,
		"mode":                  c.queryMode,
		"top_k":                 topK,
		"chunk_top_k":           topK,
		"only_need_context":     true,
		"include_references":    true,
		"include_chunk_content": true,
		"enable_rerank":         false,
	}
	var response lightRAGQueryResponse
	if err := c.doJSON(ctx, http.MethodPost, "/query", request, &response); err != nil {
		return nil, err
	}
	results := make([]SearchResult, 0, len(response.References))
	for i, ref := range response.References {
		contents := decodeReferenceContent(ref.Content)
		if len(contents) == 0 && strings.TrimSpace(response.Response) != "" && len(response.References) == 1 {
			contents = []string{response.Response}
		}
		for j, content := range contents {
			content = strings.TrimSpace(content)
			if content == "" {
				continue
			}
			chunkID := strings.TrimSpace(ref.ReferenceID)
			if chunkID == "" {
				chunkID = fmt.Sprintf("ref-%d-%d", i+1, j+1)
			}
			results = append(results, SearchResult{
				ChunkID:  chunkID,
				FileName: displaySourceName(ref.FilePath),
				Section:  "LightRAG",
				Text:     content,
				Score:    1,
			})
			if len(results) >= topK {
				return results, nil
			}
		}
	}
	if len(results) == 0 && strings.TrimSpace(response.Response) != "" {
		if strings.Contains(strings.ToLower(response.Response), "[no-context]") {
			return nil, nil
		}
		results = append(results, SearchResult{
			ChunkID: "context-1", FileName: "LightRAG", Section: "检索上下文",
			Text: response.Response, Score: 1,
		})
	}
	return results, nil
}

func (c *lightRAGClient) doJSON(ctx context.Context, method, path string, body any, target any) error {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode LightRAG request: %w", err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return fmt.Errorf("create LightRAG request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.apiKey != "" {
		req.Header.Set("X-API-Key", c.apiKey)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("LightRAG request: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxLightRAGResponseBytes))
	if err != nil {
		return fmt.Errorf("read LightRAG response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &lightRAGHTTPError{StatusCode: resp.StatusCode, Body: tail(string(raw), 800)}
	}
	if target != nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, target); err != nil {
			return fmt.Errorf("decode LightRAG response: %w", err)
		}
	}
	return nil
}

func decodeReferenceContent(raw json.RawMessage) []string {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		return list
	}
	var text string
	if json.Unmarshal(raw, &text) == nil && strings.TrimSpace(text) != "" {
		return []string{text}
	}
	return nil
}

func collectStatusStrings(value any) []string {
	var out []string
	var walk func(any)
	walk = func(current any) {
		switch typed := current.(type) {
		case map[string]any:
			for key, child := range typed {
				if strings.EqualFold(key, "status") {
					if status, ok := child.(string); ok && strings.TrimSpace(status) != "" {
						out = append(out, strings.ToLower(strings.TrimSpace(status)))
					}
					continue
				}
				walk(child)
			}
		case []any:
			for _, child := range typed {
				walk(child)
			}
		}
	}
	walk(value)
	return out
}

func containsStatus(statuses []string, wanted ...string) bool {
	for _, status := range statuses {
		for _, candidate := range wanted {
			if status == candidate {
				return true
			}
		}
	}
	return false
}

func allStatusesComplete(statuses []string) bool {
	for _, status := range statuses {
		switch status {
		case "processed", "completed", "complete", "done", "success", "succeeded":
		default:
			return false
		}
	}
	return true
}

func displaySourceName(source string) string {
	source = strings.TrimSpace(source)
	if source == "" {
		return "LightRAG"
	}
	parts := strings.FieldsFunc(source, func(r rune) bool { return r == '/' || r == '\\' })
	if len(parts) == 0 {
		return source
	}
	return parts[len(parts)-1]
}

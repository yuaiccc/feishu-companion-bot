package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestClaudeCodeChatUsesLocalCLI(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test helper uses a POSIX shell")
	}
	cli := fakeClaudeCLI(t, `printf '%s\n' 'CLI reply'`)
	client := NewClaudeCodeClient(cli)
	reply, err := client.Chat(context.Background(), []Message{{Role: "user", Content: "hello"}})
	if err != nil {
		t.Fatalf("Claude Code chat failed: %v", err)
	}
	if reply != "CLI reply" {
		t.Fatalf("reply=%q", reply)
	}
}

func TestClaudeCodeChatWithToolsParsesAndValidatesToolCall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test helper uses a POSIX shell")
	}
	cli := fakeClaudeCLI(t, `printf '%s\n' '{"content":"","tool_calls":[{"id":"call_1","type":"function","function":{"name":"web_search","arguments":"{\"query\":\"飞书\"}"}}]}'`)
	client := NewClaudeCodeClient(cli)
	message, err := client.ChatWithTools(context.Background(), []Message{{Role: "user", Content: "搜索飞书"}}, []ToolDefinition{{
		Type:     "function",
		Function: FunctionDefinition{Name: "web_search", Parameters: map[string]interface{}{"type": "object"}},
	}})
	if err != nil {
		t.Fatalf("Claude Code tool call failed: %v", err)
	}
	if len(message.ToolCalls) != 1 || message.ToolCalls[0].Function.Name != "web_search" || message.ToolCalls[0].Function.Arguments != `{"query":"飞书"}` {
		t.Fatalf("unexpected tool call: %#v", message.ToolCalls)
	}
}

func fakeClaudeCLI(t *testing.T, command string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return ""
	}
	path := filepath.Join(t.TempDir(), "fake-claude")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+command+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestChatCompletionsURL(t *testing.T) {
	tests := map[string]string{
		"https://api.deepseek.com":                         "https://api.deepseek.com/v1/chat/completions",
		"https://example.com/v1/":                          "https://example.com/v1/chat/completions",
		"https://example.com/v1/chat/completions":          "https://example.com/v1/chat/completions",
		"https://ark.cn-beijing.volces.com/api/plan/v3":    "https://ark.cn-beijing.volces.com/api/plan/v3/chat/completions",
		"https://ark.cn-beijing.volces.com/api/coding/v3/": "https://ark.cn-beijing.volces.com/api/coding/v3/chat/completions",
	}
	for input, want := range tests {
		if got := chatCompletionsURL(input); got != want {
			t.Errorf("chatCompletionsURL(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestAnthropicMessagesURL(t *testing.T) {
	tests := map[string]string{
		"https://api.anthropic.com":           "https://api.anthropic.com/v1/messages",
		"https://example.com/anthropic/v1":    "https://example.com/anthropic/v1/messages",
		"https://example.com/v1/messages":     "https://example.com/v1/messages",
		"https://api.minimaxi.com/anthropic/": "https://api.minimaxi.com/anthropic/v1/messages",
	}
	for input, want := range tests {
		if got := anthropicMessagesURL(input); got != want {
			t.Errorf("anthropicMessagesURL(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestResolveProtocol(t *testing.T) {
	tests := []struct {
		protocol string
		baseURL  string
		model    string
		want     Protocol
	}{
		{"anthropic", "https://gateway.test", "custom-model", ProtocolAnthropic},
		{"openai", "https://api.anthropic.com", "claude-test", ProtocolOpenAI},
		{"auto", "https://api.anthropic.com", "custom-model", ProtocolAnthropic},
		{"auto", "https://gateway.test/anthropic", "custom-model", ProtocolAnthropic},
		{"auto", "https://gateway.test", "claude-sonnet-test", ProtocolAnthropic},
		{"auto", "https://gateway.test", "glm-test", ProtocolOpenAI},
	}
	for _, test := range tests {
		if got := resolveProtocol(test.protocol, test.baseURL, test.model); got != test.want {
			t.Errorf("resolveProtocol(%q, %q, %q) = %q, want %q", test.protocol, test.baseURL, test.model, got, test.want)
		}
	}
}

func TestAnthropicChat(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("path = %q, want /v1/messages", r.URL.Path)
		}
		if r.Header.Get("X-API-Key") != "test-key" ||
			r.Header.Get("Anthropic-Version") != anthropicAPIVersion {
			t.Errorf("missing Anthropic headers")
		}
		var request anthropicRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if request.System != "be concise" || len(request.Messages) != 1 {
			t.Errorf("unexpected request: %#v", request)
		}
		_, _ = w.Write([]byte(`{"content":[{"type":"text","text":"hello from Claude"}],"stop_reason":"end_turn"}`))
	}))
	defer server.Close()

	client := NewClientWithProtocol("test-key", server.URL, "claude-test", "anthropic")
	reply, err := client.Chat(context.Background(), []Message{
		{Role: "system", Content: "be concise"},
		{Role: "user", Content: "hello"},
	}, WithMaxTokens(64))
	if err != nil {
		t.Fatal(err)
	}
	if reply != "hello from Claude" {
		t.Fatalf("reply = %q", reply)
	}
}

func TestAnthropicChatWithTools(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request anthropicRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if len(request.Tools) != 1 ||
			request.Tools[0].Name != "search_documents" ||
			request.ToolChoice["type"] != "auto" {
			t.Fatalf("unexpected tools: %#v", request)
		}
		_, _ = w.Write([]byte(`{"content":[{"type":"tool_use","id":"toolu_1","name":"search_documents","input":{"query":"向量索引"}}],"stop_reason":"tool_use"}`))
	}))
	defer server.Close()

	client := NewClientWithProtocol("test-key", server.URL, "claude-test", "anthropic")
	message, err := client.ChatWithTools(
		context.Background(),
		[]Message{{Role: "user", Content: "检索文档"}},
		[]ToolDefinition{{
			Type: "function",
			Function: FunctionDefinition{
				Name: "search_documents", Description: "检索文档",
				Parameters: map[string]interface{}{"type": "object"},
			},
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(message.ToolCalls) != 1 ||
		message.ToolCalls[0].Function.Name != "search_documents" ||
		!strings.Contains(message.ToolCalls[0].Function.Arguments, "向量索引") {
		t.Fatalf("unexpected tool call: %#v", message)
	}
}

func TestAnthropicChatStream(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: content_block_delta\n"))
		_, _ = w.Write([]byte(`data: {"type":"content_block_delta","delta":{"type":"text_delta","text":"hello"}}` + "\n\n"))
		_, _ = w.Write([]byte("event: content_block_delta\n"))
		_, _ = w.Write([]byte(`data: {"type":"content_block_delta","delta":{"type":"text_delta","text":" Claude"}}` + "\n\n"))
		_, _ = w.Write([]byte(`data: {"type":"message_stop"}` + "\n\n"))
	}))
	defer server.Close()

	client := NewClientWithProtocol("test-key", server.URL, "claude-test", "anthropic")
	var full strings.Builder
	err := client.ChatStream(context.Background(), []Message{{Role: "user", Content: "hi"}}, func(text string) {
		full.WriteString(text)
	})
	if err != nil {
		t.Fatal(err)
	}
	if full.String() != "hello Claude" {
		t.Fatalf("stream = %q", full.String())
	}
}

func TestChatRequest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("missing or wrong Authorization header")
		}
		var request ChatRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if request.Thinking == nil || request.Thinking.Type != "disabled" {
			t.Fatalf("thinking = %#v, want disabled", request.Thinking)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"hello back"}}]}`))
	}))
	defer server.Close()

	client := NewClient("test-key", server.URL, "test-model")
	msgs := []Message{{Role: "user", Content: "hello"}}
	reply, err := client.Chat(context.Background(), msgs, WithThinkingDisabled())
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if reply != "hello back" {
		t.Errorf("reply = %q, want %q", reply, "hello back")
	}
}

func TestChatStream(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		// SSE format: "data: {...}\n\n"
		type delta struct {
			Content string `json:"content"`
		}
		chunk1 := StreamChunk{Choices: []StreamChoice{{Delta: delta{Content: "hello"}}}}
		chunk2 := StreamChunk{Choices: []StreamChoice{{Delta: delta{Content: " world"}}}}
		data1, _ := json.Marshal(chunk1)
		data2, _ := json.Marshal(chunk2)
		_, _ = w.Write([]byte("data: " + string(data1) + "\n"))
		_, _ = w.Write([]byte("data: " + string(data2) + "\n"))
		_, _ = w.Write([]byte("data: [DONE]\n"))
	}))
	defer server.Close()

	client := NewClient("test-key", server.URL, "test-model")
	var full strings.Builder
	err := client.ChatStream(context.Background(), []Message{{Role: "user", Content: "hi"}},
		func(chunk string) { full.WriteString(chunk) })
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	if full.String() != "hello world" {
		t.Errorf("stream = %q, want %q", full.String(), "hello world")
	}
}

func TestChatWithTools(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request ChatRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if len(request.Tools) != 1 || request.Tools[0].Function.Name != "search_documents" {
			t.Fatalf("unexpected tools: %#v", request.Tools)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"search_documents","arguments":"{\"query\":\"PagedAttention\"}"}}]}}]}`))
	}))
	defer server.Close()

	client := NewClient("test-key", server.URL, "test-model")
	message, err := client.ChatWithTools(context.Background(), []Message{{Role: "user", Content: "文档里怎么说？"}}, []ToolDefinition{{
		Type: "function",
		Function: FunctionDefinition{
			Name: "search_documents", Description: "检索文档",
			Parameters: map[string]interface{}{"type": "object"},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(message.ToolCalls) != 1 || message.ToolCalls[0].Function.Name != "search_documents" {
		t.Fatalf("unexpected tool call: %#v", message)
	}
}

func TestChatRejectsEmptyContent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":""}}]}`))
	}))
	defer server.Close()
	_, err := NewClient("test-key", server.URL, "test-model").Chat(
		context.Background(), []Message{{Role: "user", Content: "json"}},
	)
	if err == nil || !strings.Contains(err.Error(), "empty content") {
		t.Fatalf("expected empty-content error, got %v", err)
	}
}

func TestChatWithToolsRejectsEmptyAssistantMessage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":""}}]}`))
	}))
	defer server.Close()
	_, err := NewClient("test-key", server.URL, "test-model").ChatWithTools(
		context.Background(), []Message{{Role: "user", Content: "choose"}},
		[]ToolDefinition{{Type: "function", Function: FunctionDefinition{Name: "noop", Parameters: map[string]interface{}{"type": "object"}}}},
	)
	if err == nil || !strings.Contains(err.Error(), "empty assistant message") {
		t.Fatalf("expected empty-assistant error, got %v", err)
	}
}

func TestLiveChat(t *testing.T) {
	if os.Getenv("LIVE_LLM_TEST") != "1" {
		t.Skip("set LIVE_LLM_TEST=1 to run against a configured provider")
	}
	apiKey := os.Getenv("LLM_API_KEY")
	baseURL := os.Getenv("LLM_BASE_URL")
	model := os.Getenv("LLM_MODEL")
	if apiKey == "" || baseURL == "" || model == "" {
		t.Fatal("LLM_API_KEY, LLM_BASE_URL, and LLM_MODEL are required")
	}
	reply, err := NewClient(apiKey, baseURL, model).Chat(
		context.Background(),
		[]Message{{Role: "user", Content: "Reply only: OK"}},
		WithMaxTokens(128),
	)
	if err != nil {
		t.Fatalf("live chat: %v", err)
	}
	if strings.TrimSpace(reply) != "OK" {
		t.Fatalf("reply = %q, want OK", reply)
	}
}

func TestLiveToolCall(t *testing.T) {
	if os.Getenv("LIVE_LLM_TEST") != "1" {
		t.Skip("set LIVE_LLM_TEST=1 to run against a configured provider")
	}
	apiKey := os.Getenv("LLM_API_KEY")
	baseURL := os.Getenv("LLM_BASE_URL")
	model := os.Getenv("LLM_MODEL")
	if apiKey == "" || baseURL == "" || model == "" {
		t.Fatal("LLM_API_KEY, LLM_BASE_URL, and LLM_MODEL are required")
	}
	message, err := NewClient(apiKey, baseURL, model).ChatWithTools(
		context.Background(),
		[]Message{{Role: "user", Content: "请检索我上传的 PDF 里关于向量索引的内容"}},
		[]ToolDefinition{{
			Type: "function",
			Function: FunctionDefinition{
				Name: "search_documents", Description: "检索用户上传的 PDF",
				Parameters: map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"query": map[string]interface{}{"type": "string"},
					},
					"required": []string{"query"},
				},
			},
		}},
		WithTemperature(0), WithMaxTokens(160),
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(message.ToolCalls) != 1 || message.ToolCalls[0].Function.Name != "search_documents" {
		t.Fatalf("expected search_documents tool call, got %#v", message)
	}
}

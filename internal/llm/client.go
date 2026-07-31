package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Client struct {
	apiKey   string
	baseURL  string
	model    string
	protocol Protocol
	httpCli  *http.Client
}

type Protocol string

const (
	ProtocolAuto      Protocol = "auto"
	ProtocolOpenAI    Protocol = "openai"
	ProtocolAnthropic Protocol = "anthropic"
)

func NewClient(apiKey, baseURL, model string) *Client {
	return NewClientWithProtocol(apiKey, baseURL, model, string(ProtocolAuto))
}

// NewClientWithProtocol creates a client for either OpenAI Chat Completions or
// Anthropic Messages. "auto" detects Anthropic from the model/base URL and
// otherwise preserves the OpenAI-compatible behavior.
func NewClientWithProtocol(apiKey, baseURL, model, protocol string) *Client {
	return &Client{
		apiKey:   apiKey,
		baseURL:  strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		model:    model,
		protocol: resolveProtocol(protocol, baseURL, model),
		httpCli:  &http.Client{Timeout: 60 * time.Second},
	}
}

func resolveProtocol(protocol, baseURL, model string) Protocol {
	switch strings.ToLower(strings.TrimSpace(protocol)) {
	case "anthropic", "claude", "messages":
		return ProtocolAnthropic
	case "openai", "chat_completions", "chat-completions":
		return ProtocolOpenAI
	}
	hint := strings.ToLower(baseURL + " " + model)
	if strings.Contains(hint, "api.anthropic.com") ||
		strings.Contains(hint, "/anthropic") ||
		strings.HasPrefix(strings.ToLower(strings.TrimSpace(model)), "claude-") {
		return ProtocolAnthropic
	}
	return ProtocolOpenAI
}

func chatCompletionsURL(baseURL string) string {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(baseURL, "/chat/completions") {
		return baseURL
	}
	if strings.HasSuffix(baseURL, "/v1") || strings.HasSuffix(baseURL, "/v3") {
		return baseURL + "/chat/completions"
	}
	return baseURL + "/v1/chat/completions"
}

type Message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
}

type FunctionDefinition struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	Parameters  map[string]interface{} `json:"parameters"`
}

type ToolDefinition struct {
	Type     string             `json:"type"`
	Function FunctionDefinition `json:"function"`
}

type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function FunctionCall `json:"function"`
}

type FunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type ChatRequest struct {
	Model       string           `json:"model"`
	Messages    []Message        `json:"messages"`
	Temperature float64          `json:"temperature,omitempty"`
	MaxTokens   int              `json:"max_tokens,omitempty"`
	Thinking    *ThinkingConfig  `json:"thinking,omitempty"`
	Stream      bool             `json:"stream,omitempty"`
	Tools       []ToolDefinition `json:"tools,omitempty"`
	ToolChoice  interface{}      `json:"tool_choice,omitempty"`
}

type ThinkingConfig struct {
	Type string `json:"type"`
}

type ChatResponse struct {
	ID      string   `json:"id"`
	Choices []Choice `json:"choices"`
}

type Choice struct {
	Message Message `json:"message"`
}

type StreamChunk struct {
	Choices []StreamChoice `json:"choices"`
}

type StreamChoice struct {
	Delta struct {
		Content string `json:"content"`
	} `json:"delta"`
}

func (c *Client) Chat(ctx context.Context, msgs []Message, opts ...Option) (string, error) {
	req := ChatRequest{
		Model:    c.model,
		Messages: msgs,
	}
	for _, o := range opts {
		o(&req)
	}
	if c.protocol == ProtocolAnthropic {
		message, err := c.anthropicChat(ctx, req)
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(message.Content) == "" {
			return "", fmt.Errorf("empty content in response")
		}
		return message.Content, nil
	}

	body, err := json.Marshal(req)
	if err != nil {
		return "", fmt.Errorf("marshal request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, "POST", chatCompletionsURL(c.baseURL), bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("create request: %w", err)
	}
	httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.httpCli.Do(httpReq)
	if err != nil {
		return "", fmt.Errorf("http request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("http %d: %s", resp.StatusCode, string(data))
	}

	var result ChatResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", fmt.Errorf("decode response: %w", err)
	}
	if len(result.Choices) == 0 {
		return "", fmt.Errorf("no choices in response")
	}
	content := result.Choices[0].Message.Content
	if strings.TrimSpace(content) == "" {
		return "", fmt.Errorf("empty content in response")
	}
	return content, nil
}

// ChatWithTools performs one standard OpenAI-compatible tool selection turn.
// Tool execution is deliberately left to the caller so authorization,
// argument validation, timeouts and side effects remain under application
// control.
func (c *Client) ChatWithTools(ctx context.Context, msgs []Message, tools []ToolDefinition, opts ...Option) (Message, error) {
	req := ChatRequest{
		Model: c.model, Messages: msgs, Tools: tools, ToolChoice: "auto",
	}
	for _, option := range opts {
		option(&req)
	}
	if c.protocol == ProtocolAnthropic {
		message, err := c.anthropicChat(ctx, req)
		if err != nil {
			return Message{}, err
		}
		if strings.TrimSpace(message.Content) == "" && len(message.ToolCalls) == 0 {
			return Message{}, fmt.Errorf("empty assistant message in response")
		}
		return message, nil
	}
	body, err := json.Marshal(req)
	if err != nil {
		return Message{}, fmt.Errorf("marshal request: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, "POST", chatCompletionsURL(c.baseURL), bytes.NewReader(body))
	if err != nil {
		return Message{}, fmt.Errorf("create request: %w", err)
	}
	httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := c.httpCli.Do(httpReq)
	if err != nil {
		return Message{}, fmt.Errorf("http request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(resp.Body)
		return Message{}, fmt.Errorf("http %d: %s", resp.StatusCode, string(data))
	}
	var result ChatResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return Message{}, fmt.Errorf("decode response: %w", err)
	}
	if len(result.Choices) == 0 {
		return Message{}, fmt.Errorf("no choices in response")
	}
	message := result.Choices[0].Message
	if strings.TrimSpace(message.Content) == "" && len(message.ToolCalls) == 0 {
		return Message{}, fmt.Errorf("empty assistant message in response")
	}
	return message, nil
}

func (c *Client) ChatStream(ctx context.Context, msgs []Message, onChunk func(text string), opts ...Option) error {
	req := ChatRequest{
		Model:    c.model,
		Messages: msgs,
		Stream:   true,
	}
	for _, o := range opts {
		o(&req)
	}
	if c.protocol == ProtocolAnthropic {
		return c.anthropicChatStream(ctx, req, onChunk)
	}

	body, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("marshal request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, "POST", chatCompletionsURL(c.baseURL), bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.httpCli.Do(httpReq)
	if err != nil {
		return fmt.Errorf("http request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("http %d: %s", resp.StatusCode, string(data))
	}

	// SSE format: each line is "data: {...}" or "data: [DONE]"
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		data := strings.TrimPrefix(line, "data: ")
		if data == "[DONE]" {
			break
		}
		var chunk StreamChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}
		if len(chunk.Choices) > 0 && chunk.Choices[0].Delta.Content != "" {
			onChunk(chunk.Choices[0].Delta.Content)
		}
	}
	return scanner.Err()
}

type Option func(*ChatRequest)

func WithTemperature(t float64) Option {
	return func(r *ChatRequest) { r.Temperature = t }
}

func WithMaxTokens(m int) Option {
	return func(r *ChatRequest) { r.MaxTokens = m }
}

func WithThinkingDisabled() Option {
	return func(r *ChatRequest) {
		r.Thinking = &ThinkingConfig{Type: "disabled"}
	}
}

func WithJSONResponse() Option {
	return func(r *ChatRequest) {
		// handled by caller setting response_format in extra
	}
}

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
)

const anthropicAPIVersion = "2023-06-01"

type anthropicMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type anthropicTool struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description,omitempty"`
	InputSchema map[string]interface{} `json:"input_schema"`
}

type anthropicRequest struct {
	Model       string                 `json:"model"`
	System      string                 `json:"system,omitempty"`
	Messages    []anthropicMessage     `json:"messages"`
	MaxTokens   int                    `json:"max_tokens"`
	Temperature *float64               `json:"temperature,omitempty"`
	Stream      bool                   `json:"stream,omitempty"`
	Tools       []anthropicTool        `json:"tools,omitempty"`
	ToolChoice  map[string]interface{} `json:"tool_choice,omitempty"`
}

type anthropicContentBlock struct {
	Type  string          `json:"type"`
	Text  string          `json:"text,omitempty"`
	ID    string          `json:"id,omitempty"`
	Name  string          `json:"name,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`
}

type anthropicResponse struct {
	Content    []anthropicContentBlock `json:"content"`
	StopReason string                  `json:"stop_reason"`
}

func anthropicMessagesURL(baseURL string) string {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(baseURL, "/v1/messages") {
		return baseURL
	}
	if strings.HasSuffix(baseURL, "/v1") {
		return baseURL + "/messages"
	}
	return baseURL + "/v1/messages"
}

func buildAnthropicRequest(req ChatRequest) anthropicRequest {
	result := anthropicRequest{
		Model:     req.Model,
		MaxTokens: req.MaxTokens,
		Stream:    req.Stream,
	}
	if result.MaxTokens <= 0 {
		result.MaxTokens = 1024
	}
	if req.Temperature != 0 {
		temperature := req.Temperature
		result.Temperature = &temperature
	}
	var system []string
	for _, message := range req.Messages {
		switch message.Role {
		case "system":
			if strings.TrimSpace(message.Content) != "" {
				system = append(system, message.Content)
			}
		case "user", "assistant":
			result.Messages = append(result.Messages, anthropicMessage{
				Role: message.Role, Content: message.Content,
			})
		}
	}
	result.System = strings.Join(system, "\n\n")
	for _, tool := range req.Tools {
		result.Tools = append(result.Tools, anthropicTool{
			Name:        tool.Function.Name,
			Description: tool.Function.Description,
			InputSchema: tool.Function.Parameters,
		})
	}
	if len(result.Tools) > 0 {
		result.ToolChoice = map[string]interface{}{"type": "auto"}
	}
	return result
}

func (c *Client) newAnthropicHTTPRequest(ctx context.Context, req ChatRequest) (*http.Request, error) {
	body, err := json.Marshal(buildAnthropicRequest(req))
	if err != nil {
		return nil, fmt.Errorf("marshal anthropic request: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(
		ctx, http.MethodPost, anthropicMessagesURL(c.baseURL), bytes.NewReader(body),
	)
	if err != nil {
		return nil, fmt.Errorf("create anthropic request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("X-API-Key", c.apiKey)
	httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)
	httpReq.Header.Set("Anthropic-Version", anthropicAPIVersion)
	return httpReq, nil
}

func (c *Client) anthropicChat(ctx context.Context, req ChatRequest) (Message, error) {
	httpReq, err := c.newAnthropicHTTPRequest(ctx, req)
	if err != nil {
		return Message{}, err
	}
	resp, err := c.httpCli.Do(httpReq)
	if err != nil {
		return Message{}, fmt.Errorf("anthropic http request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		return Message{}, fmt.Errorf("anthropic http %d: %s", resp.StatusCode, string(data))
	}
	var result anthropicResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return Message{}, fmt.Errorf("decode anthropic response: %w", err)
	}
	message := Message{Role: "assistant"}
	var textParts []string
	for _, block := range result.Content {
		switch block.Type {
		case "text":
			textParts = append(textParts, block.Text)
		case "tool_use":
			arguments := string(block.Input)
			if arguments == "" {
				arguments = "{}"
			}
			message.ToolCalls = append(message.ToolCalls, ToolCall{
				ID: block.ID, Type: "function",
				Function: FunctionCall{Name: block.Name, Arguments: arguments},
			})
		}
	}
	message.Content = strings.Join(textParts, "")
	if message.Content == "" && len(message.ToolCalls) == 0 {
		return Message{}, fmt.Errorf("anthropic response contained no text or tool use")
	}
	return message, nil
}

func (c *Client) anthropicChatStream(ctx context.Context, req ChatRequest, onChunk func(string)) error {
	req.Stream = true
	httpReq, err := c.newAnthropicHTTPRequest(ctx, req)
	if err != nil {
		return err
	}
	resp, err := c.httpCli.Do(httpReq)
	if err != nil {
		return fmt.Errorf("anthropic stream request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
		return fmt.Errorf("anthropic http %d: %s", resp.StatusCode, string(data))
	}
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var event struct {
			Type  string `json:"type"`
			Delta struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"delta"`
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &event); err != nil {
			continue
		}
		if event.Type == "content_block_delta" && event.Delta.Type == "text_delta" && event.Delta.Text != "" {
			onChunk(event.Delta.Text)
		}
	}
	return scanner.Err()
}

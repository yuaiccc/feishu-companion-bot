package search

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

type Backend string

const (
	BackendDeerFlow   Backend = "deerflow"
	BackendClaudeCode Backend = "claude_code"
)

type Result struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Summary string `json:"summary"`
}

type Client struct {
	backend            Backend
	deerflowDir        string
	deerflowPython     string
	deerflowGatewayURL string
	claudeCodeCLI      string
	httpCli            *http.Client
}

func NewClient(backend, deerflowDir, deerflowPython, deerflowGatewayURL string, claudeCodeCLI ...string) *Client {
	claudeCLI := "claude"
	if len(claudeCodeCLI) > 0 && strings.TrimSpace(claudeCodeCLI[0]) != "" {
		claudeCLI = claudeCodeCLI[0]
	}
	return &Client{
		backend:            Backend(backend),
		deerflowDir:        deerflowDir,
		deerflowPython:     deerflowPython,
		deerflowGatewayURL: deerflowGatewayURL,
		claudeCodeCLI:      claudeCLI,
		httpCli:            &http.Client{Timeout: 60 * time.Second},
	}
}

func (c *Client) Search(ctx context.Context, query string) ([]Result, error) {
	switch c.backend {
	case BackendDeerFlow:
		return c.searchDeerFlow(ctx, query)
	case BackendClaudeCode:
		return c.searchClaudeCode(ctx, query)
	default:
		return nil, fmt.Errorf("unknown search backend: %s", c.backend)
	}
}

func (c *Client) searchClaudeCode(ctx context.Context, query string) ([]Result, error) {
	if strings.TrimSpace(query) == "" {
		return nil, fmt.Errorf("empty search query")
	}
	prompt := fmt.Sprintf(`你是一个严格的联网搜索代理。请搜索下面的问题，并只返回 JSON 数组，不要 Markdown、解释、前后缀：

问题：%s

数组元素必须是对象，字段只有 title、url、summary。url 必须是你通过当前可用的网页搜索或浏览工具实际打开/确认过的 HTTP(S) 链接；如果当前会话没有可用的联网搜索或浏览工具，返回 []，绝对不要凭记忆编造链接。最多返回 8 条最相关结果。`, query)

	searchCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(searchCtx, c.claudeCodeCLI, "-p", prompt,
		"--output-format", "text",
		"--no-session-persistence",
		"--permission-mode", "dontAsk",
		"--no-chrome",
		"--disallowed-tools", "Bash", "Edit", "Write", "NotebookEdit", "Agent", "Skill", "Read", "Glob", "Grep",
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if searchCtx.Err() != nil {
			return nil, fmt.Errorf("claude code search timeout: %w", searchCtx.Err())
		}
		return nil, fmt.Errorf("claude code: %v, stderr: %s", err, strings.TrimSpace(stderr.String()))
	}
	results, err := parseClaudeResults(stdout.Bytes())
	if err != nil {
		return nil, fmt.Errorf("parse claude code output: %w", err)
	}
	return results, nil
}

func parseClaudeResults(data []byte) ([]Result, error) {
	text := strings.TrimSpace(string(data))
	if text == "" {
		return nil, nil
	}
	if strings.HasPrefix(text, "```") {
		lines := strings.Split(text, "\n")
		if len(lines) >= 2 {
			lines = lines[1:]
			if last := lines[len(lines)-1]; strings.TrimSpace(last) == "```" {
				lines = lines[:len(lines)-1]
			}
			text = strings.TrimSpace(strings.Join(lines, "\n"))
		}
	}

	var results []Result
	if err := json.Unmarshal([]byte(text), &results); err == nil {
		return sanitizeResults(results), nil
	}
	// Claude may add a short sentence despite the output contract. Recover only
	// a JSON array; never turn arbitrary prose into a search result.
	start, end := strings.Index(text, "["), strings.LastIndex(text, "]")
	if start < 0 || end <= start {
		return nil, fmt.Errorf("expected JSON array, got %q", truncate(text, 300))
	}
	if err := json.Unmarshal([]byte(text[start:end+1]), &results); err != nil {
		return nil, err
	}
	return sanitizeResults(results), nil
}

func sanitizeResults(results []Result) []Result {
	out := make([]Result, 0, len(results))
	for _, result := range results {
		result.Title = strings.TrimSpace(result.Title)
		result.URL = strings.TrimSpace(result.URL)
		result.Summary = strings.TrimSpace(result.Summary)
		if result.Title == "" || result.URL == "" ||
			(!strings.HasPrefix(result.URL, "https://") && !strings.HasPrefix(result.URL, "http://")) {
			continue
		}
		out = append(out, result)
	}
	return out
}

func truncate(value string, max int) string {
	if len(value) <= max {
		return value
	}
	return value[:max] + "..."
}

func (c *Client) searchDeerFlow(ctx context.Context, query string) ([]Result, error) {
	if c.deerflowGatewayURL != "" {
		return c.searchDeerFlowHTTP(ctx, query)
	}

	// Call local DeerFlow Python client
	python := c.deerflowPython
	if python == "" {
		python = "python"
	}
	script := c.deerflowDir + "/client.py"
	if script == "/client.py" {
		return nil, fmt.Errorf("DEERFLOW_BACKEND_DIR not set")
	}

	cmd := exec.CommandContext(ctx, python, script, "--query", query)
	cmd.Dir = c.deerflowDir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	done := make(chan error, 1)
	go func() {
		done <- cmd.Run()
	}()

	select {
	case <-ctx.Done():
		_ = cmd.Process.Signal(syscall.SIGKILL)
		return nil, ctx.Err()
	case err := <-done:
		if err != nil {
			return nil, fmt.Errorf("deerflow: %v, stderr: %s", err, stderr.String())
		}
	}

	var results []Result
	if err := json.Unmarshal(stdout.Bytes(), &results); err != nil {
		return nil, fmt.Errorf("parse deerflow output: %w", err)
	}
	return results, nil
}

// Summarize converts raw search results into a natural language summary.
func Summarize(query string, results []Result) string {
	if len(results) == 0 {
		return fmt.Sprintf("关于「%s」，没有找到相关信息。", query)
	}
	var b strings.Builder
	_, _ = fmt.Fprintf(&b, "关于「%s」：\n\n", query)
	for _, r := range results {
		if r.Summary != "" {
			_, _ = fmt.Fprintf(&b, "• %s\n", r.Summary)
		} else {
			_, _ = fmt.Fprintf(&b, "• %s：%s\n", r.Title, r.URL)
		}
	}
	return b.String()
}

func (c *Client) searchDeerFlowHTTP(ctx context.Context, query string) ([]Result, error) {
	reqBody, err := json.Marshal(map[string]string{"query": query})
	if err != nil {
		return nil, err
	}

	url := strings.TrimSuffix(c.deerflowGatewayURL, "/") + "/api/search"
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewBuffer(reqBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpCli.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http request to deerflow gateway failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		var errData bytes.Buffer
		_, _ = errData.ReadFrom(resp.Body)
		return nil, fmt.Errorf("deerflow gateway returned status %d: %s", resp.StatusCode, errData.String())
	}

	var results []Result
	if err := json.NewDecoder(resp.Body).Decode(&results); err != nil {
		return nil, fmt.Errorf("failed to parse deerflow gateway response: %w", err)
	}
	return results, nil
}

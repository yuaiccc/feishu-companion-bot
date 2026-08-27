package search

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestParseClaudeResults(t *testing.T) {
	results, err := parseClaudeResults([]byte("```json\n[{\"title\":\"官方文档\",\"url\":\"https://example.com/docs\",\"summary\":\"摘要\"}]\n```"))
	if err != nil {
		t.Fatalf("parseClaudeResults failed: %v", err)
	}
	if len(results) != 1 || results[0].Title != "官方文档" {
		t.Fatalf("unexpected results: %#v", results)
	}
}

func TestParseClaudeResultsRejectsUnverifiedURLs(t *testing.T) {
	results, err := parseClaudeResults([]byte("[{\"title\":\"bad\",\"url\":\"javascript:alert(1)\",\"summary\":\"no\"}]"))
	if err != nil {
		t.Fatalf("unexpected parse error: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("expected invalid URL to be dropped: %#v", results)
	}
}

func TestClaudeCodeSearchUsesCLIOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test helper uses a POSIX shell")
	}
	dir := t.TempDir()
	cli := filepath.Join(dir, "fake-claude")
	script := "#!/bin/sh\nprintf '%s\\n' '[{\"title\":\"CLI result\",\"url\":\"https://example.com\",\"summary\":\"from cli\"}]'\n"
	if err := os.WriteFile(cli, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	client := NewClient(string(BackendClaudeCode), "", "", "", cli)
	results, err := client.Search(context.Background(), "test query")
	if err != nil {
		t.Fatalf("claude code search failed: %v", err)
	}
	if len(results) != 1 || results[0].Title != "CLI result" {
		t.Fatalf("unexpected results: %#v", results)
	}
}

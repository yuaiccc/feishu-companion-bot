package github

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseOpenCodeReviewOutputAndBuildSummary(t *testing.T) {
	output := []byte(`progress line
{
  "status": "success",
  "summary": {"files_reviewed": 1, "comments": 2},
  "comments": [
    {
      "content": "resp.Body.Close 的错误被忽略，可能掩盖连接复用问题。",
      "category": "maintainability",
      "severity": "low"
    },
    {
      "content": "错误路径缺少测试。",
      "category": "testing",
      "severity": "medium"
    }
  ]
}`)
	result, err := parseOpenCodeReviewOutput(output)
	if err != nil {
		t.Fatal(err)
	}
	summary := buildOpenCodeReviewSummary(Activity{
		Text: "向 owner/repo 推送了 1 个提交：fix: handle response body",
	}, result)
	if !strings.Contains(summary, "中风险测试问题") || !strings.Contains(summary, "错误路径缺少测试") {
		t.Fatalf("unexpected summary: %q", summary)
	}
}

func TestBuildOpenCodeReviewSummaryWithoutComments(t *testing.T) {
	var result openCodeReviewResult
	result.Status = "success"
	result.Summary.FilesReviewed = 3
	summary := buildOpenCodeReviewSummary(Activity{Text: "提交了 README 更新"}, result)
	if !strings.Contains(summary, "检查了 3 个文件") || !strings.Contains(summary, "未发现明确问题") {
		t.Fatalf("unexpected summary: %q", summary)
	}
}

func TestNormalizeGitHubRemote(t *testing.T) {
	for _, remote := range []string{
		"git@github.com:yuaiccc/feishu-companion-bot.git",
		"ssh://git@github.com/yuaiccc/feishu-companion-bot.git",
		"https://github.com/yuaiccc/feishu-companion-bot.git",
	} {
		if got := normalizeGitHubRemote(remote); got != "yuaiccc/feishu-companion-bot" {
			t.Errorf("normalizeGitHubRemote(%q) = %q", remote, got)
		}
	}
}

func TestOpenCodeReviewerRejectsNonPush(t *testing.T) {
	reviewer := NewOpenCodeReviewer("/bin/echo", 0, 0, nil)
	if _, err := reviewer.Review(t.Context(), RepositoryContext{}, Activity{
		Type: "DeleteEvent", Repo: "owner/repo", CommitSHA: "abcdef1",
	}); err == nil {
		t.Fatal("expected non-push event to be rejected")
	}
}

func TestOpenCodeReviewerEndToEndWithLocalCheckout(t *testing.T) {
	root := t.TempDir()
	repoDir := filepath.Join(root, "repo")
	if err := os.Mkdir(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repoDir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, output)
		}
		return strings.TrimSpace(string(output))
	}
	runGit("init", "-q")
	runGit("remote", "add", "origin", "https://github.com/owner/repo.git")
	if err := os.WriteFile(filepath.Join(repoDir, "review.go"), []byte("package review\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "review.go")
	runGit("commit", "-qm", "initial")
	if err := os.WriteFile(filepath.Join(repoDir, "review.go"), []byte("package review\n\nfunc Ready() bool { return true }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "review.go")
	runGit("commit", "-qm", "add ready helper")
	commitSHA := runGit("rev-parse", "HEAD")

	fakeOCR := filepath.Join(root, "ocr")
	if err := os.WriteFile(fakeOCR, []byte(`#!/bin/sh
printf '%s\n' '{"status":"success","summary":{"files_reviewed":1,"comments":1},"comments":[{"content":"缺少针对 false 分支的测试。","category":"testing","severity":"medium"}]}'
`), 0o755); err != nil {
		t.Fatal(err)
	}

	reviewer := NewOpenCodeReviewer(fakeOCR, time.Minute, 12, []string{root})
	summary, err := reviewer.Review(t.Context(), RepositoryContext{}, Activity{
		Type:      "PushEvent",
		Repo:      "owner/repo",
		CommitSHA: commitSHA,
		Text:      "向 owner/repo 推送了 1 个提交：add ready helper",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(summary, "中风险测试问题") || !strings.Contains(summary, "false 分支") {
		t.Fatalf("unexpected summary: %q", summary)
	}
}

func TestOpenCodeReviewEnvironmentIncludesCommandDirectory(t *testing.T) {
	command := filepath.Join(t.TempDir(), "bin", "ocr")
	env := openCodeReviewEnvironment(command)
	var pathValue string
	for _, value := range env {
		if strings.HasPrefix(value, "PATH=") {
			pathValue = strings.TrimPrefix(value, "PATH=")
			break
		}
	}
	if pathValue == "" {
		t.Fatal("PATH was not set")
	}
	first := strings.Split(pathValue, string(os.PathListSeparator))[0]
	if first != filepath.Dir(command) {
		t.Fatalf("PATH starts with %q, want %q", first, filepath.Dir(command))
	}
}

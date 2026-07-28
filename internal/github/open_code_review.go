package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var commitSHAPattern = regexp.MustCompile(`^[0-9a-fA-F]{7,40}$`)

// ProjectReviewer evaluates a code-changing activity. Implementations must be
// read-only, bounded and safe to skip when the repository is unavailable.
type ProjectReviewer interface {
	Review(context.Context, RepositoryContext, Activity) (string, error)
}

// OpenCodeReviewer adapts Alibaba Open Code Review's agent-oriented JSON
// output into one short Feishu-friendly evaluation.
type OpenCodeReviewer struct {
	command  string
	timeout  time.Duration
	maxFiles int
	roots    []string
	slot     chan struct{}
}

func NewOpenCodeReviewer(command string, timeout time.Duration, maxFiles int, roots []string) *OpenCodeReviewer {
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	if maxFiles <= 0 {
		maxFiles = 12
	}
	return &OpenCodeReviewer{
		command:  resolveOpenCodeReviewCommand(command),
		timeout:  timeout,
		maxFiles: maxFiles,
		roots:    append([]string(nil), roots...),
		slot:     make(chan struct{}, 1),
	}
}

func (r *OpenCodeReviewer) Available() bool {
	return r != nil && r.command != ""
}

func (r *OpenCodeReviewer) Review(parent context.Context, _ RepositoryContext, activity Activity) (string, error) {
	if !r.Available() {
		return "", errors.New("open-code-review command is unavailable")
	}
	if activity.Type != "PushEvent" || !commitSHAPattern.MatchString(activity.CommitSHA) {
		return "", errors.New("activity does not identify a reviewable commit")
	}

	select {
	case r.slot <- struct{}{}:
		defer func() { <-r.slot }()
	case <-parent.Done():
		return "", parent.Err()
	}

	ctx, cancel := context.WithTimeout(parent, r.timeout)
	defer cancel()
	repoDir, err := r.resolveLocalRepository(ctx, activity.Repo, activity.CommitSHA)
	if err != nil {
		return "", err
	}
	fileCount, err := changedFileCount(ctx, repoDir, activity.CommitSHA)
	if err != nil {
		return "", err
	}
	if fileCount == 0 {
		return "", errors.New("commit has no reviewable changed files")
	}
	if fileCount > r.maxFiles {
		return "", fmt.Errorf("commit changes %d files, limit is %d", fileCount, r.maxFiles)
	}

	timeoutMinutes := int((r.timeout + time.Minute - 1) / time.Minute)
	cmd := exec.CommandContext(
		ctx,
		r.command,
		"review",
		"--repo", repoDir,
		"--commit", activity.CommitSHA,
		"--audience", "agent",
		"--format", "json",
		"--timeout", strconv.Itoa(timeoutMinutes),
		"--concurrency", "2",
	)
	cmd.Dir = repoDir
	cmd.Env = openCodeReviewEnvironment(r.command)
	output, err := cmd.CombinedOutput()
	if err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("open-code-review timed out: %w", ctx.Err())
		}
		return "", fmt.Errorf("open-code-review failed: %w: %s", err, boundedText(string(output), 300))
	}
	result, err := parseOpenCodeReviewOutput(output)
	if err != nil {
		return "", err
	}
	return buildOpenCodeReviewSummary(activity, result), nil
}

func openCodeReviewEnvironment(command string) []string {
	pathEntries := []string{filepath.Dir(command)}
	if home, err := os.UserHomeDir(); err == nil {
		pathEntries = append(pathEntries,
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".hermes", "node", "bin"),
		)
	}
	pathEntries = append(pathEntries, "/opt/homebrew/bin", "/usr/local/bin", os.Getenv("PATH"))

	seen := make(map[string]bool)
	var unique []string
	for _, entry := range pathEntries {
		for _, part := range filepath.SplitList(entry) {
			part = strings.TrimSpace(part)
			if part != "" && !seen[part] {
				seen[part] = true
				unique = append(unique, part)
			}
		}
	}
	env := append([]string(nil), os.Environ()...)
	for i := range env {
		if strings.HasPrefix(env[i], "PATH=") {
			env[i] = "PATH=" + strings.Join(unique, string(os.PathListSeparator))
			return env
		}
	}
	return append(env, "PATH="+strings.Join(unique, string(os.PathListSeparator)))
}

type openCodeReviewComment struct {
	Content  string `json:"content"`
	Category string `json:"category"`
	Severity string `json:"severity"`
}

type openCodeReviewResult struct {
	Status  string `json:"status"`
	Summary struct {
		FilesReviewed int `json:"files_reviewed"`
		Comments      int `json:"comments"`
	} `json:"summary"`
	Comments []openCodeReviewComment `json:"comments"`
}

func parseOpenCodeReviewOutput(output []byte) (openCodeReviewResult, error) {
	var result openCodeReviewResult
	text := strings.TrimSpace(string(output))
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start < 0 || end < start {
		return result, fmt.Errorf("open-code-review returned no JSON")
	}
	if err := json.Unmarshal([]byte(text[start:end+1]), &result); err != nil {
		return result, fmt.Errorf("decode Open Code Review output: %w", err)
	}
	if result.Status != "success" {
		return result, fmt.Errorf("open-code-review status is %q", result.Status)
	}
	return result, nil
}

func buildOpenCodeReviewSummary(activity Activity, result openCodeReviewResult) string {
	change := activityChangeLabel(activity.Text)
	if len(result.Comments) == 0 {
		return sanitizeProjectSummary(
			fmt.Sprintf("“%s”目标明确；Open Code Review 检查了 %d 个文件，未发现明确问题", change, result.Summary.FilesReviewed),
			140,
		)
	}
	comment := highestSeverityComment(result.Comments)
	risk := translateSeverity(comment.Severity)
	category := translateReviewCategory(comment.Category)
	detail := boundedText(comment.Content, 62)
	return sanitizeProjectSummary(
		fmt.Sprintf("“%s”有实际改动；Open Code Review 发现%s%s问题：%s", change, risk, category, detail),
		140,
	)
}

func activityChangeLabel(text string) string {
	text = strings.TrimSpace(text)
	if index := strings.LastIndex(text, "："); index >= 0 && index+len("：") < len(text) {
		text = text[index+len("："):]
	}
	text = strings.TrimSuffix(strings.TrimSpace(text), "。")
	if text == "" {
		text = "本次提交"
	}
	return boundedText(text, 34)
}

func highestSeverityComment(comments []openCodeReviewComment) openCodeReviewComment {
	best := comments[0]
	for _, comment := range comments[1:] {
		if severityRank(comment.Severity) > severityRank(best.Severity) {
			best = comment
		}
	}
	return best
}

func severityRank(severity string) int {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "critical":
		return 4
	case "high":
		return 3
	case "medium":
		return 2
	case "low":
		return 1
	default:
		return 0
	}
}

func translateSeverity(severity string) string {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "critical":
		return "严重"
	case "high":
		return "高风险"
	case "medium":
		return "中风险"
	case "low":
		return "低风险"
	default:
		return ""
	}
}

func translateReviewCategory(category string) string {
	switch strings.ToLower(strings.TrimSpace(category)) {
	case "maintainability":
		return "可维护性"
	case "security":
		return "安全"
	case "performance":
		return "性能"
	case "correctness", "bug":
		return "正确性"
	case "testing", "test":
		return "测试"
	default:
		return ""
	}
}

func boundedText(text string, maxRunes int) string {
	text = strings.TrimSpace(strings.Trim(text, "`"))
	text = strings.Join(strings.Fields(text), " ")
	if maxRunes <= 0 {
		return text
	}
	runes := []rune(text)
	if len(runes) <= maxRunes {
		return text
	}
	return strings.TrimSpace(string(runes[:maxRunes])) + "…"
}

func resolveOpenCodeReviewCommand(configured string) string {
	configured = strings.TrimSpace(configured)
	if configured != "" {
		if path, err := exec.LookPath(configured); err == nil {
			return path
		}
		return ""
	}
	if path, err := exec.LookPath("ocr"); err == nil {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	for _, candidate := range []string{
		filepath.Join(home, ".hermes", "node", "bin", "ocr"),
		filepath.Join(home, ".local", "bin", "ocr"),
		"/opt/homebrew/bin/ocr",
	} {
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			return candidate
		}
	}
	return ""
}

func (r *OpenCodeReviewer) resolveLocalRepository(ctx context.Context, repository, commitSHA string) (string, error) {
	repository = strings.ToLower(strings.TrimSpace(repository))
	if repository == "" {
		return "", errors.New("empty repository name")
	}
	_, name, ok := strings.Cut(repository, "/")
	if !ok || name == "" {
		return "", fmt.Errorf("invalid repository name %q", repository)
	}

	var candidates []string
	if cwd, err := os.Getwd(); err == nil {
		candidates = append(candidates, cwd)
	}
	home, _ := os.UserHomeDir()
	if home != "" {
		candidates = append(candidates, filepath.Join(home, "Code", name))
	}
	for _, root := range r.roots {
		root = strings.TrimSpace(root)
		if root != "" {
			candidates = append(candidates, filepath.Join(root, name))
		}
	}

	seen := make(map[string]bool)
	for _, candidate := range candidates {
		candidate = filepath.Clean(candidate)
		if seen[candidate] {
			continue
		}
		seen[candidate] = true
		if _, err := os.Stat(filepath.Join(candidate, ".git")); err != nil {
			continue
		}
		remote, err := gitOutput(ctx, candidate, "remote", "get-url", "origin")
		if err != nil || normalizeGitHubRemote(remote) != repository {
			continue
		}
		if _, err := gitOutput(ctx, candidate, "cat-file", "-e", commitSHA+"^{commit}"); err != nil {
			continue
		}
		return candidate, nil
	}
	return "", fmt.Errorf("no local checkout for %s at %s", repository, commitSHA)
}

func changedFileCount(ctx context.Context, repoDir, commitSHA string) (int, error) {
	output, err := gitOutput(ctx, repoDir, "diff-tree", "--no-commit-id", "--name-only", "-r", "-m", commitSHA)
	if err != nil {
		return 0, fmt.Errorf("list changed files: %w", err)
	}
	files := make(map[string]bool)
	for _, line := range strings.Split(output, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			files[line] = true
		}
	}
	return len(files), nil
}

func gitOutput(ctx context.Context, repoDir string, args ...string) (string, error) {
	cmdArgs := append([]string{"-C", repoDir}, args...)
	output, err := exec.CommandContext(ctx, "git", cmdArgs...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, boundedText(string(output), 200))
	}
	return strings.TrimSpace(string(output)), nil
}

func normalizeGitHubRemote(remote string) string {
	remote = strings.TrimSpace(remote)
	for _, prefix := range []string{
		"git@github.com:",
		"ssh://git@github.com/",
		"https://github.com/",
		"http://github.com/",
	} {
		remote = strings.TrimPrefix(remote, prefix)
	}
	remote = strings.TrimSuffix(strings.TrimSuffix(remote, "/"), ".git")
	return strings.ToLower(remote)
}

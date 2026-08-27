package github

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	urlpkg "net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"feishu-companion-bot/internal/redisstore"
)

type Client struct {
	username  string
	token     string
	apiBase   string
	httpCli   *http.Client
	repoMu    sync.RWMutex
	repoCache map[string]repositoryCacheEntry
	cache     redisstore.JSONCache
	cacheTTL  time.Duration
	repoTTL   time.Duration
}

// SetCache enables the optional Redis-backed cache. A nil cache leaves the
// client on its original network-only path, which keeps tests and degraded
// deployments working when Redis is unavailable.
func (c *Client) SetCache(cache redisstore.JSONCache, eventTTL, repoTTL time.Duration) {
	c.cache = cache
	if eventTTL <= 0 {
		eventTTL = 5 * time.Minute
	}
	if repoTTL <= 0 {
		repoTTL = 12 * time.Hour
	}
	c.cacheTTL = eventTTL
	c.repoTTL = repoTTL
}

func NewClient(username, token string) *Client {
	return NewClientWithBaseURL(username, token, "https://api.github.com")
}

func NewClientWithBaseURL(username, token, apiBase string) *Client {
	return &Client{
		username:  username,
		token:     token,
		apiBase:   strings.TrimRight(apiBase, "/"),
		httpCli:   &http.Client{Timeout: 30 * time.Second},
		repoCache: make(map[string]repositoryCacheEntry),
	}
}

type Event struct {
	ID        string                 `json:"id"`
	Type      string                 `json:"type"`
	Repo      map[string]interface{} `json:"repo"`
	Actor     map[string]interface{} `json:"actor"`
	Payload   map[string]interface{} `json:"payload"`
	CreatedAt string                 `json:"created_at"`
	Public    bool                   `json:"public"`
}

type Activity struct {
	Type                 string
	Repo                 string
	CommitSHA            string
	CreatedAt            string
	Text                 string
	ProjectSummary       string `json:",omitempty"`
	ProjectSummarySource string `json:"-"`
}

type RepositoryContext struct {
	FullName      string   `json:"full_name"`
	Description   string   `json:"description,omitempty"`
	Language      string   `json:"language,omitempty"`
	Topics        []string `json:"topics,omitempty"`
	Homepage      string   `json:"homepage,omitempty"`
	HTMLURL       string   `json:"html_url,omitempty"`
	DefaultBranch string   `json:"default_branch,omitempty"`
	ReadmeExcerpt string   `json:"readme_excerpt,omitempty"`
}

type repositoryCacheEntry struct {
	context   RepositoryContext
	expiresAt time.Time
}

// FetchEvents fetches public events for the authenticated user.
func (c *Client) FetchEvents(ctx context.Context) ([]Event, error) {
	cacheKey := fmt.Sprintf("github:cache:events:%s", c.username)
	if c.cache != nil {
		var cached []Event
		if hit, err := c.cache.GetJSON(ctx, cacheKey, &cached); err == nil && hit {
			return cached, nil
		}
	}
	url := fmt.Sprintf("%s/users/%s/events", c.apiBase, c.username)
	events, err := c.fetchPaginatedEvents(ctx, url)
	if err == nil && c.cache != nil {
		_ = c.cache.SetJSON(ctx, cacheKey, events, c.cacheTTL)
	}
	return events, err
}

const githubEventsPageSize = 100

// fetchPaginatedEvents fetches every page exposed by GitHub's events API.
// GitHub defaults this endpoint to 30 items, which silently truncates a busy
// day unless per_page and pagination are handled explicitly.
func (c *Client) fetchPaginatedEvents(ctx context.Context, rawURL string) ([]Event, error) {
	nextURL := withPageSize(rawURL, githubEventsPageSize)
	var all []Event
	for page := 1; page <= 100 && nextURL != ""; page++ {
		events, linkHeader, err := c.fetchEventsPage(ctx, nextURL)
		if err != nil {
			if len(all) > 0 && isPaginationLimitError(err) {
				return all, nil
			}
			return nil, err
		}
		all = append(all, events...)

		// GitHub normally supplies a Link header. The length fallback keeps
		// this client compatible with GitHub-compatible APIs that omit it.
		nextURL = nextLink(linkHeader)
		if nextURL == "" && len(events) == githubEventsPageSize {
			nextURL = withPage(rawURL, page+1, githubEventsPageSize)
		}
	}
	return all, nil
}

func (c *Client) fetchEventsPage(ctx context.Context, requestURL string) ([]Event, string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", requestURL, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")

	resp, err := c.httpCli.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(resp.Body)
		return nil, "", fmt.Errorf("github api %d: %s", resp.StatusCode, string(data))
	}

	var events []Event
	if err := json.NewDecoder(resp.Body).Decode(&events); err != nil {
		return nil, "", err
	}
	return events, resp.Header.Get("Link"), nil
}

func withPageSize(rawURL string, pageSize int) string {
	return withPage(rawURL, 1, pageSize)
}

func withPage(rawURL string, page, pageSize int) string {
	parsed, err := urlpkg.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	query := parsed.Query()
	query.Set("page", fmt.Sprintf("%d", page))
	query.Set("per_page", fmt.Sprintf("%d", pageSize))
	parsed.RawQuery = query.Encode()
	return parsed.String()
}

func nextLink(linkHeader string) string {
	for _, link := range strings.Split(linkHeader, ",") {
		parts := strings.SplitN(strings.TrimSpace(link), ";", 2)
		if len(parts) != 2 || !strings.Contains(parts[1], `rel="next"`) {
			continue
		}
		return strings.Trim(strings.TrimSpace(parts[0]), "<>")
	}
	return ""
}

// FetchPrivateCommits fetches recent commits from a private repo.
func (c *Client) FetchPrivateCommits(ctx context.Context, repo string) ([]Event, error) {
	cacheKey := fmt.Sprintf("github:cache:commits:%s:%s:recent", c.username, repo)
	if c.cache != nil {
		var cached []Event
		if hit, err := c.cache.GetJSON(ctx, cacheKey, &cached); err == nil && hit {
			return cached, nil
		}
	}
	events, err := c.fetchPrivateCommits(ctx, repo, nil, false)
	if err == nil && c.cache != nil {
		_ = c.cache.SetJSON(ctx, cacheKey, events, c.cacheTTL)
	}
	return events, err
}

// FetchPrivateCommitsSince fetches private-repository commits after since,
// following all pages so the daily digest is not limited by GitHub's default
// 30-item response size.
func (c *Client) FetchPrivateCommitsSince(ctx context.Context, repo string, since time.Time) ([]Event, error) {
	bucket := since.UTC().Truncate(5 * time.Minute).Format("20060102T150405Z")
	cacheKey := fmt.Sprintf("github:cache:commits:%s:%s:%s", c.username, repo, bucket)
	if c.cache != nil {
		var cached []Event
		if hit, err := c.cache.GetJSON(ctx, cacheKey, &cached); err == nil && hit {
			return cached, nil
		}
	}
	events, err := c.fetchPrivateCommits(ctx, repo, &since, true)
	if err == nil && c.cache != nil {
		_ = c.cache.SetJSON(ctx, cacheKey, events, c.cacheTTL)
	}
	return events, err
}

func (c *Client) fetchPrivateCommits(ctx context.Context, repo string, since *time.Time, paginate bool) ([]Event, error) {
	requestURL := fmt.Sprintf("%s/repos/%s/commits", c.apiBase, repo)
	if since != nil {
		parsed, err := urlpkg.Parse(requestURL)
		if err != nil {
			return nil, err
		}
		query := parsed.Query()
		query.Set("since", since.UTC().Format(time.RFC3339))
		parsed.RawQuery = query.Encode()
		requestURL = parsed.String()
	}

	pageSize := githubEventsPageSize
	if paginate {
		requestURL = withPageSize(requestURL, pageSize)
	}
	var commits []map[string]interface{}
	for page := 1; ; page++ {
		pageCommits, linkHeader, err := c.fetchPrivateCommitsPage(ctx, requestURL)
		if err != nil {
			if len(commits) > 0 && isPaginationLimitError(err) {
				break
			}
			return nil, err
		}
		commits = append(commits, pageCommits...)
		if !paginate {
			break
		}
		nextURL := nextLink(linkHeader)
		if nextURL == "" && len(pageCommits) == pageSize {
			nextURL = withPage(requestURL, page+1, pageSize)
		}
		if nextURL == "" || page >= 100 {
			break
		}
		requestURL = nextURL
	}

	var events []Event
	for _, commit := range commits {
		sha, _ := commit["sha"].(string)
		commitMap, _ := commit["commit"].(map[string]interface{})
		commitDetail, _ := commitMap["message"].(string)
		htmlURL, _ := commit["html_url"].(string)
		// Use actual commit author date, fallback to now only if missing
		createdAt := time.Now().Format(time.RFC3339)
		if author, ok := commitMap["author"].(map[string]interface{}); ok {
			if dateStr, ok := author["date"].(string); ok {
				createdAt = dateStr
			}
		}

		events = append(events, Event{
			ID:   sha,
			Type: "PushEvent",
			Repo: map[string]interface{}{"name": repo},
			Payload: map[string]interface{}{
				"ref":  "refs/heads/main",
				"head": sha,
				"size": float64(1),
				"commits": []interface{}{
					map[string]interface{}{"sha": sha, "message": commitDetail, "url": htmlURL},
				},
			},
			CreatedAt: createdAt,
			Public:    true,
		})
	}
	return events, nil
}

func isPaginationLimitError(err error) bool {
	if err == nil {
		return false
	}
	message := err.Error()
	return strings.Contains(message, "github api 422:") &&
		strings.Contains(message, "pagination is limited for this resource")
}

func (c *Client) fetchPrivateCommitsPage(ctx context.Context, requestURL string) ([]map[string]interface{}, string, error) {
	req, err := c.newRequest(ctx, http.MethodGet, requestURL)
	if err != nil {
		return nil, "", err
	}
	resp, err := c.httpCli.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("github api %d", resp.StatusCode)
	}
	var commits []map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&commits); err != nil {
		return nil, "", err
	}
	return commits, resp.Header.Get("Link"), nil
}

var repoNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

// FetchRepositoryContext reads bounded public/private repository metadata and
// a short README excerpt. Results are cached because several events may refer
// to the same repository.
func (c *Client) FetchRepositoryContext(ctx context.Context, repo string) (RepositoryContext, error) {
	repo = strings.TrimSpace(repo)
	if !repoNamePattern.MatchString(repo) {
		return RepositoryContext{}, fmt.Errorf("invalid repository name %q", repo)
	}
	c.repoMu.RLock()
	cached, ok := c.repoCache[repo]
	c.repoMu.RUnlock()
	if ok && time.Now().Before(cached.expiresAt) {
		return cached.context, nil
	}
	repoTTL := c.repoTTL
	if repoTTL <= 0 {
		repoTTL = 12 * time.Hour
	}
	cacheKey := fmt.Sprintf("github:cache:repo:%s:%s", c.username, repo)
	if c.cache != nil {
		var cachedContext RepositoryContext
		if hit, err := c.cache.GetJSON(ctx, cacheKey, &cachedContext); err == nil && hit {
			c.repoMu.Lock()
			c.repoCache[repo] = repositoryCacheEntry{context: cachedContext, expiresAt: time.Now().Add(repoTTL)}
			c.repoMu.Unlock()
			return cachedContext, nil
		}
	}

	var metadata struct {
		FullName      string   `json:"full_name"`
		Description   string   `json:"description"`
		Language      string   `json:"language"`
		Topics        []string `json:"topics"`
		Homepage      string   `json:"homepage"`
		HTMLURL       string   `json:"html_url"`
		DefaultBranch string   `json:"default_branch"`
	}
	if err := c.getJSON(ctx, fmt.Sprintf("%s/repos/%s", c.apiBase, repo), &metadata); err != nil {
		return RepositoryContext{}, err
	}
	result := RepositoryContext{
		FullName: metadata.FullName, Description: metadata.Description,
		Language: metadata.Language, Topics: metadata.Topics,
		Homepage: metadata.Homepage, HTMLURL: metadata.HTMLURL,
		DefaultBranch: metadata.DefaultBranch,
	}
	readme, err := c.getBoundedText(ctx, fmt.Sprintf("%s/repos/%s/readme", c.apiBase, repo), 24*1024)
	if err == nil {
		result.ReadmeExcerpt = readme
	}
	c.repoMu.Lock()
	c.repoCache[repo] = repositoryCacheEntry{context: result, expiresAt: time.Now().Add(repoTTL)}
	c.repoMu.Unlock()
	if c.cache != nil {
		_ = c.cache.SetJSON(ctx, cacheKey, result, repoTTL)
	}
	return result, nil
}

func (c *Client) newRequest(ctx context.Context, method, requestURL string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, requestURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	return req, nil
}

func (c *Client) getJSON(ctx context.Context, requestURL string, target interface{}) error {
	req, err := c.newRequest(ctx, http.MethodGet, requestURL)
	if err != nil {
		return err
	}
	resp, err := c.httpCli.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 8*1024))
		return fmt.Errorf("github api %d: %s", resp.StatusCode, string(data))
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 256*1024)).Decode(target)
}

func (c *Client) getBoundedText(ctx context.Context, requestURL string, maxBytes int64) (string, error) {
	req, err := c.newRequest(ctx, http.MethodGet, requestURL)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github.raw+json")
	resp, err := c.httpCli.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("github api %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return "", err
	}
	if int64(len(data)) > maxBytes {
		data = data[:maxBytes]
	}
	return strings.TrimSpace(string(data)), nil
}

// DedupEvents removes duplicate events by ID and PushEvent head_sha.
func DedupEvents(events []Event) []Event {
	seen := make(map[string]bool)
	pushIndex := make(map[string]int)
	var out []Event

	for _, e := range events {
		if seen[e.ID] {
			continue
		}
		seen[e.ID] = true

		if key := pushEventKey(e); key != "" {
			if index, ok := pushIndex[key]; ok {
				if pushEventDetailScore(e) > pushEventDetailScore(out[index]) {
					out[index] = e
				}
				continue
			}
			pushIndex[key] = len(out)
		}
		out = append(out, e)
	}
	return out
}

func pushEventKey(event Event) string {
	if event.Type != "PushEvent" {
		return ""
	}
	if head, _ := event.Payload["head"].(string); strings.TrimSpace(head) != "" {
		return head
	}
	commits, _ := event.Payload["commits"].([]interface{})
	if len(commits) == 0 {
		return ""
	}
	first, _ := commits[0].(map[string]interface{})
	sha, _ := first["sha"].(string)
	return strings.TrimSpace(sha)
}

func pushEventDetailScore(event Event) int {
	commits, _ := event.Payload["commits"].([]interface{})
	if len(commits) == 0 {
		return 0
	}
	first, _ := commits[0].(map[string]interface{})
	message, _ := first["message"].(string)
	if strings.TrimSpace(message) != "" {
		return 2
	}
	return 1
}

// ParseActivity converts an event to a human-readable activity text.
func ParseActivity(e Event) Activity {
	repo, _ := e.Repo["name"].(string)
	commitSHA := ""

	createdAt := e.CreatedAt
	if createdAt != "" {
		if t, err := time.Parse(time.RFC3339, createdAt); err == nil {
			createdAt = t.In(time.FixedZone("CST", 8*3600)).Format("01-02 15:04")
		}
	}

	text := ""
	switch e.Type {
	case "PushEvent":
		commitSHA, _ = e.Payload["head"].(string)
		commits, _ := e.Payload["commits"].([]interface{})
		size, _ := e.Payload["size"].(float64)
		if len(commits) > 0 {
			if c, ok := commits[0].(map[string]interface{}); ok {
				if commitSHA == "" {
					commitSHA, _ = c["sha"].(string)
				}
				msg, _ := c["message"].(string)
				msg = firstLine(msg)
				text = fmt.Sprintf("向 %s 推送了 %d 个提交：%s", repo, int(size), msg)
			}
		} else {
			text = fmt.Sprintf("向 %s 推送了代码", repo)
		}
	case "CreateEvent":
		refType, _ := e.Payload["ref_type"].(string)
		ref, _ := e.Payload["ref"].(string)
		text = fmt.Sprintf("在 %s 创建了 %s：%s", repo, refType, ref)
	case "DeleteEvent":
		refType, _ := e.Payload["ref_type"].(string)
		ref, _ := e.Payload["ref"].(string)
		text = fmt.Sprintf("在 %s 删除了 %s：%s", repo, refType, ref)
	case "IssuesEvent":
		action, _ := e.Payload["action"].(string)
		if issue, ok := e.Payload["issue"].(map[string]interface{}); ok {
			title, _ := issue["title"].(string)
			text = fmt.Sprintf("在 %s %s了 Issue：%s", repo, action, title)
		}
	case "PullRequestEvent":
		action, _ := e.Payload["action"].(string)
		if pr, ok := e.Payload["pull_request"].(map[string]interface{}); ok {
			title, _ := pr["title"].(string)
			text = fmt.Sprintf("在 %s %s了 PR：%s", repo, action, title)
		}
	case "WatchEvent":
		text = fmt.Sprintf("收藏了 %s", repo)
	case "ForkEvent":
		if forkee, ok := e.Payload["forkee"].(map[string]interface{}); ok {
			fullName, _ := forkee["full_name"].(string)
			text = fmt.Sprintf("Fork 了 %s 到 %s", repo, fullName)
		}
	case "ReleaseEvent":
		action, _ := e.Payload["action"].(string)
		if release, ok := e.Payload["release"].(map[string]interface{}); ok {
			tag, _ := release["tag_name"].(string)
			text = fmt.Sprintf("在 %s %s了 Release %s", repo, action, tag)
		}
	default:
		text = fmt.Sprintf("%s 在 %s", e.Type, repo)
	}

	return Activity{
		Type:      e.Type,
		Repo:      repo,
		CommitSHA: commitSHA,
		CreatedAt: createdAt,
		Text:      text,
	}
}

func firstLine(s string) string {
	if i := strings.Index(s, "\n"); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSpace(s)
	// strip emoji prefix
	re := regexp.MustCompile(`^[\x{1F300}-\x{1F9FF}]+\s*`)
	s = re.ReplaceAllString(s, "")
	return s
}

func SortByCreatedAt(events []Event) {
	sort.Slice(events, func(i, j int) bool {
		return events[i].CreatedAt > events[j].CreatedAt
	})
}

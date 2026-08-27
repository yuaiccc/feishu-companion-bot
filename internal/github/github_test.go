package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type fakeJSONCache struct {
	values map[string][]byte
	sets   int
}

func (f *fakeJSONCache) GetJSON(_ context.Context, key string, target interface{}) (bool, error) {
	raw, ok := f.values[key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, target)
}

func (f *fakeJSONCache) SetJSON(_ context.Context, key string, value interface{}, _ time.Duration) error {
	if f.values == nil {
		f.values = make(map[string][]byte)
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	f.values[key] = raw
	f.sets++
	return nil
}

func TestFetchEventsUsesOptionalCache(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path != "/users/owner/events" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode([]Event{{ID: "cached-event", Type: "PushEvent"}})
	}))
	defer server.Close()

	cache := &fakeJSONCache{}
	client := NewClientWithBaseURL("owner", "", server.URL)
	client.SetCache(cache, time.Minute, time.Hour)

	first, err := client.FetchEvents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	second, err := client.FetchEvents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if requests != 1 || len(first) != 1 || len(second) != 1 || cache.sets != 1 {
		t.Fatalf("cache was not used: requests=%d first=%d second=%d sets=%d", requests, len(first), len(second), cache.sets)
	}
}

func TestFetchEventsPaginatesBeyondGitHubDefaultPage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/users/owner/events" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("per_page") != "100" {
			t.Fatalf("per_page = %q, want 100", r.URL.Query().Get("per_page"))
		}
		page := r.URL.Query().Get("page")
		events := []Event{{ID: "page-" + page + "-1"}}
		if page == "1" {
			for i := 0; i < 99; i++ {
				events = append(events, Event{ID: "page-1-" + string(rune('a'+i%26))})
			}
			w.Header().Set("Link", `<http://`+r.Host+`/users/owner/events?page=2&per_page=100>; rel="next"`)
		}
		_ = json.NewEncoder(w).Encode(events)
	}))
	defer server.Close()

	events, err := NewClientWithBaseURL("owner", "", server.URL).FetchEvents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 101 {
		t.Fatalf("fetched %d events, want 101", len(events))
	}
}

func TestFetchPrivateCommitsSincePaginates(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/owner/private/commits" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("since") != "2026-08-26T00:00:00Z" || r.URL.Query().Get("per_page") != "100" {
			t.Fatalf("unexpected query: %s", r.URL.RawQuery)
		}
		page := r.URL.Query().Get("page")
		count := 1
		if page == "1" {
			count = 100
			w.Header().Set("Link", `<http://`+r.Host+`/repos/owner/private/commits?page=2&per_page=100&since=2026-08-26T00%3A00%3A00Z>; rel="next"`)
		}
		commits := make([]map[string]interface{}, 0, count)
		for i := 0; i < count; i++ {
			commits = append(commits, map[string]interface{}{
				"sha": "sha-" + page + "-" + string(rune('a'+i%26)),
				"commit": map[string]interface{}{
					"message": "commit",
					"author":  map[string]interface{}{"date": "2026-08-26T01:00:00Z"},
				},
			})
		}
		_ = json.NewEncoder(w).Encode(commits)
	}))
	defer server.Close()

	events, err := NewClientWithBaseURL("owner", "", server.URL).FetchPrivateCommitsSince(
		context.Background(), "owner/private", time.Date(2026, 8, 26, 0, 0, 0, 0, time.UTC),
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 101 {
		t.Fatalf("fetched %d private commits, want 101", len(events))
	}
}

func TestDedupEvents(t *testing.T) {
	events := []Event{
		{ID: "1", Type: "PushEvent", Payload: map[string]interface{}{"commits": []interface{}{map[string]interface{}{"sha": "abc"}}}},
		{ID: "2", Type: "PushEvent", Payload: map[string]interface{}{"commits": []interface{}{map[string]interface{}{"sha": "abc"}}}},
		{ID: "1", Type: "StarEvent"},
		{ID: "3", Type: "PushEvent", Payload: map[string]interface{}{"commits": []interface{}{map[string]interface{}{"sha": "def"}}}},
	}

	deduped := DedupEvents(events)
	if len(deduped) != 2 {
		t.Errorf("deduped %d events, want 2", len(deduped))
	}
}

func TestDedupEventsPrefersPushWithCommitMessage(t *testing.T) {
	events := []Event{
		{
			ID: "public", Type: "PushEvent",
			Payload: map[string]interface{}{"head": "abc", "commits": []interface{}{}},
		},
		{
			ID: "private", Type: "PushEvent",
			Payload: map[string]interface{}{
				"head": "abc",
				"commits": []interface{}{
					map[string]interface{}{"sha": "abc", "message": "让近况更容易读懂"},
				},
			},
		},
	}
	deduped := DedupEvents(events)
	if len(deduped) != 1 {
		t.Fatalf("deduped %d events, want 1", len(deduped))
	}
	activity := ParseActivity(deduped[0])
	if !strings.Contains(activity.Text, "让近况更容易读懂") {
		t.Fatalf("richer push detail was not retained: %q", activity.Text)
	}
}

func TestParseActivity(t *testing.T) {
	pushEvent := Event{
		Type:      "PushEvent",
		Repo:      map[string]interface{}{"name": "owner/repo"},
		CreatedAt: "2026-07-02T10:00:00Z",
		Payload: map[string]interface{}{
			"size": 3.0,
			"commits": []interface{}{
				map[string]interface{}{"sha": "abc", "message": "feat: add new feature\n\nDetailed description"},
			},
		},
	}

	activity := ParseActivity(pushEvent)
	if activity.Type != "PushEvent" {
		t.Errorf("Type = %q, want %q", activity.Type, "PushEvent")
	}
	if activity.Repo != "owner/repo" {
		t.Errorf("Repo = %q, want %q", activity.Repo, "owner/repo")
	}
	if activity.Text == "" {
		t.Errorf("Text should not be empty")
	}
	if activity.CommitSHA != "abc" {
		t.Errorf("CommitSHA = %q, want first commit SHA", activity.CommitSHA)
	}
}

func TestParseActivityPrefersPushHead(t *testing.T) {
	activity := ParseActivity(Event{
		Type: "PushEvent",
		Repo: map[string]interface{}{"name": "owner/repo"},
		Payload: map[string]interface{}{
			"head": "1234567890abcdef1234567890abcdef12345678",
			"commits": []interface{}{
				map[string]interface{}{"sha": "abcdef1", "message": "feat: first commit"},
			},
		},
	})
	if activity.CommitSHA != "1234567890abcdef1234567890abcdef12345678" {
		t.Fatalf("CommitSHA = %q, want push head", activity.CommitSHA)
	}
}

func TestParsePrivateCommitActivity(t *testing.T) {
	event := Event{
		Type:      "PushEvent",
		Repo:      map[string]interface{}{"name": "owner/private"},
		CreatedAt: "2026-07-02T10:00:00Z",
		Payload: map[string]interface{}{
			"size": float64(1),
			"commits": []interface{}{
				map[string]interface{}{"sha": "abc", "message": "中文化 GitHub 动态"},
			},
		},
	}
	activity := ParseActivity(event)
	if activity.Text == "" {
		t.Fatalf("Text should not be empty")
	}
	if activity.Text == "向 owner/private 推送了代码" {
		t.Fatalf("private commit message was not parsed: %q", activity.Text)
	}
}

func TestSortByCreatedAt(t *testing.T) {
	events := []Event{
		{ID: "1", CreatedAt: "2026-07-01T10:00:00Z"},
		{ID: "2", CreatedAt: "2026-07-02T10:00:00Z"},
		{ID: "3", CreatedAt: "2026-06-30T10:00:00Z"},
	}
	SortByCreatedAt(events)
	if events[0].ID != "2" || events[2].ID != "3" {
		t.Errorf("sort order wrong: %v", events)
	}
}

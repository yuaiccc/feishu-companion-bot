package feishu

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func TestParseBotInfoResponseShape(t *testing.T) {
	var result struct {
		Bot BotInfo `json:"bot"`
	}
	data := []byte(`{"bot":{"app_name":"每日简报","open_id":"ou_bot"}}`)
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	if result.Bot.AppName != "每日简报" || result.Bot.OpenID != "ou_bot" {
		t.Fatalf("unexpected bot info: %+v", result.Bot)
	}
}

func TestExtractFileInfo(t *testing.T) {
	key, name := ExtractFileInfo("file", `{"file_key":"file_v2_abc","file_name":"研究报告.pdf"}`)
	if key != "file_v2_abc" || name != "研究报告.pdf" {
		t.Fatalf("key=%q name=%q", key, name)
	}
	key, name = ExtractFileInfo("text", `{"file_key":"should_not_parse"}`)
	if key != "" || name != "" {
		t.Fatalf("non-file message parsed as file: key=%q name=%q", key, name)
	}
}

func TestRedactSDKLog(t *testing.T) {
	got := redactSDKLog("wss://example.test/connect?access_key=secret-a&ticket=secret-b token=secret-c")
	want := "wss://example.test/connect?access_key=[REDACTED]&ticket=[REDACTED] token=[REDACTED]"
	if got != want {
		t.Fatalf("redactSDKLog() = %q, want %q", got, want)
	}
}

func TestMessageResourceEndpoint(t *testing.T) {
	got := messageResourceEndpoint("https://example.test/", "om_msg/1", "img/key", "image")
	want := "https://example.test/open-apis/im/v1/messages/om_msg%2F1/resources/img%2Fkey?type=image"
	if got != want {
		t.Fatalf("messageResourceEndpoint() = %q, want %q", got, want)
	}
}

func TestDownloadMessageResourceValidation(t *testing.T) {
	client := NewClient("", "", "")
	if _, err := client.DownloadMessageImage(t.Context(), "", "key", 1); err == nil {
		t.Fatal("expected empty message id validation error")
	}
	if _, err := client.DownloadMessageResource(t.Context(), "msg", "key", "audio", 1); err == nil {
		t.Fatal("expected unsupported resource type error")
	}
}

func TestParseRateLimitReset(t *testing.T) {
	got := parseRateLimitReset("7")
	if got != 8*time.Second {
		t.Fatalf("parseRateLimitReset() = %s, want 8s cushion", got)
	}
	if got := parseRateLimitReset("not-a-number"); got != 0 {
		t.Fatalf("invalid reset = %s, want 0", got)
	}
}

func TestRateLimitRetryAfter(t *testing.T) {
	err := &rateLimitError{cause: fmt.Errorf("ocr api 99991400: frequency limit"), retryAfter: 9 * time.Second}
	got, ok := RateLimitRetryAfter(err)
	if !ok || got != 9*time.Second {
		t.Fatalf("RateLimitRetryAfter() = %s, %v", got, ok)
	}
}

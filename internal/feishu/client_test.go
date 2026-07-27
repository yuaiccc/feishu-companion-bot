package feishu

import "testing"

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

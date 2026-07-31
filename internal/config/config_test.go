package config

import (
	"testing"
	"time"
)

func TestGetEnv(t *testing.T) {
	t.Setenv("TEST_KEY", "test_value")

	if got := getEnv("TEST_KEY", "default"); got != "test_value" {
		t.Errorf("getEnv = %q, want %q", got, "test_value")
	}
	if got := getEnv("NONEXISTENT", "default"); got != "default" {
		t.Errorf("getEnv = %q, want %q", got, "default")
	}
}

func TestGetEnvBool(t *testing.T) {
	t.Setenv("TEST_BOOL_TRUE", "true")
	t.Setenv("TEST_BOOL_FALSE", "false")

	if got := getEnvBool("TEST_BOOL_TRUE", false); !got {
		t.Errorf("getEnvBool true = %v, want true", got)
	}
	if got := getEnvBool("TEST_BOOL_FALSE", true); got {
		t.Errorf("getEnvBool false = %v, want false", got)
	}
	if got := getEnvBool("NONEXISTENT", true); !got {
		t.Errorf("getEnvBool default = %v, want true", got)
	}
}

func TestGetEnvInt(t *testing.T) {
	t.Setenv("TEST_INT", "42")

	if got := getEnvInt("TEST_INT", 0); got != 42 {
		t.Errorf("getEnvInt = %d, want 42", got)
	}
	if got := getEnvInt("NONEXISTENT", 99); got != 99 {
		t.Errorf("getEnvInt default = %d, want 99", got)
	}
}

func TestGetEnvDurationUnit(t *testing.T) {
	t.Setenv("TEST_HOURS", "24")
	if got := getEnvDurationUnit("TEST_HOURS", time.Hour, time.Hour); got != 24*time.Hour {
		t.Fatalf("hours=%s, want 24h", got)
	}
	t.Setenv("TEST_MINUTES", "15m")
	if got := getEnvDurationUnit("TEST_MINUTES", time.Hour, time.Minute); got != 15*time.Minute {
		t.Fatalf("minutes=%s, want 15m", got)
	}
}

func TestSplitEnv(t *testing.T) {
	if got := splitEnv("a,b,c", ","); len(got) != 3 {
		t.Errorf("splitEnv len = %d, want 3", len(got))
	}
	if got := splitEnv("", ","); len(got) != 0 {
		t.Errorf("splitEnv empty len = %d, want 0", len(got))
	}
	if got := splitEnv("a, b , c", ","); len(got) != 3 {
		t.Errorf("splitEnv with spaces len = %d, want 3", len(got))
	}
}

func TestNormalizeJDBCMySQLDSN(t *testing.T) {
	got := normalizeJDBCMySQLDSN("jdbc:mysql://127.0.0.1:2881/companion_memory")
	want := "root@tcp(127.0.0.1:2881)/companion_memory?parseTime=true&charset=utf8mb4"
	if got != want {
		t.Errorf("normalizeJDBCMySQLDSN = %q, want %q", got, want)
	}
}

func TestLLMProviderDefaults(t *testing.T) {
	tests := []struct {
		provider string
		protocol string
		baseURL  string
	}{
		{"anthropic", "anthropic", "https://api.anthropic.com"},
		{"openai", "openai", "https://api.openai.com"},
		{"deepseek", "openai", "https://api.deepseek.com"},
		{"volcengine-agent-plan", "openai", "https://ark.cn-beijing.volces.com/api/plan/v3"},
		{"auto", "auto", "https://api.deepseek.com"},
	}
	for _, test := range tests {
		protocol, baseURL, model := llmProviderDefaults(test.provider)
		if protocol != test.protocol || baseURL != test.baseURL || model == "" {
			t.Errorf("%s defaults = (%q, %q, %q)", test.provider, protocol, baseURL, model)
		}
	}
}

func TestAgentPlanDefaultsToArkEmbedding(t *testing.T) {
	if got := defaultEmbeddingProvider("https://ark.cn-beijing.volces.com/api/plan/v3"); got != "ark" {
		t.Fatalf("embedding provider = %q, want ark", got)
	}
	if got := defaultEmbeddingProvider("https://api.openai.com/v1"); got != "ollama" {
		t.Fatalf("embedding provider = %q, want ollama", got)
	}
}

func TestUnansweredReminderDefaultsAndOverrides(t *testing.T) {
	t.Setenv("UNANSWERED_REMINDER_ENABLED", "false")
	t.Setenv("UNANSWERED_REMINDER_AFTER_SECONDS", "12")
	t.Setenv("UNANSWERED_REMINDER_CHECK_SECONDS", "3")
	cfg := Load()
	if cfg.UnansweredReminderEnabled {
		t.Fatal("reminder enabled despite explicit false")
	}
	if cfg.UnansweredReminderAfter != 12*time.Second || cfg.UnansweredReminderCheck != 3*time.Second {
		t.Fatalf("reminder durations = %s/%s", cfg.UnansweredReminderAfter, cfg.UnansweredReminderCheck)
	}
}

func TestLLMProviderAPIKeyPrefersMatchingProvider(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "anthropic-key")
	t.Setenv("OPENAI_API_KEY", "openai-key")
	t.Setenv("DEEPSEEK_API_KEY", "deepseek-key")
	t.Setenv("ARK_AGENT_PLAN_API_KEY", "ark-key")

	tests := map[string]string{
		"anthropic":             "anthropic-key",
		"openai":                "openai-key",
		"deepseek":              "deepseek-key",
		"volcengine-agent-plan": "ark-key",
	}
	for provider, want := range tests {
		if got := llmProviderAPIKey(provider, "auto"); got != want {
			t.Errorf("%s key = %q, want %q", provider, got, want)
		}
	}
}

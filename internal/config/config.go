package config

import (
	"bufio"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	// Feishu
	FeishuAppID        string
	FeishuAppSecret    string
	FeishuChatID       string
	FeishuChatName     string
	FeishuBotOpenID    string
	FeishuBotName      string
	FeishuOwnerOpenID  string
	FeishuTargetOpenID string
	FeishuReadMsg      bool

	// LLM provider (legacy field names retained for compatibility)
	LLMBackend      string
	LLMProvider     string
	LLMProtocol     string
	DeepSeekAPIKey  string
	DeepSeekBaseURL string
	DeepSeekModel   string

	// Ollama (for embeddings and local vision)
	OllamaBaseURL     string
	OllamaModel       string
	OllamaVisionModel string

	// Text embeddings. Agent Plan uses the multimodal embeddings endpoint even
	// when the input contains text only.
	MemoryEmbeddingProvider string
	MemoryEmbeddingBaseURL  string
	MemoryEmbeddingAPIKey   string
	MemoryEmbeddingModel    string

	// Image understanding
	FeishuOCREnabled   bool
	FeishuOCRCooldown  time.Duration
	LocalOCREnabled    bool
	LocalOCRBackend    string
	AppleVisionOCRPath string
	LocalOCRTimeout    time.Duration
	LocalVisionEnabled bool

	// GitHub
	GitHubUsername     string
	GitHubToken        string
	GitHubPrivateRepos []string
	// PollInterval is deprecated: GitHub activity is now summarised once per day
	// via GitHubDailyDigestTime. Kept for backward compatibility with old .env files.
	PollInterval time.Duration
	// GitHubDailyDigestTime is the local (UTC+8) HH:MM at which the daily
	// GitHub activity digest card is sent. Empty disables the digest.
	GitHubDailyDigestTime string
	// GitHubDailyDigestWindowHours is how many hours back the digest scans for
	// new events (default 24, i.e. roughly "today").
	GitHubDailyDigestWindowHours  int
	GitHubProjectAgentEnabled     bool
	GitHubProjectAgentTimeout     time.Duration
	GitHubProjectAgentConcurrency int
	GitHubOpenCodeReviewEnabled   bool
	GitHubOpenCodeReviewCommand   string
	GitHubOpenCodeReviewTimeout   time.Duration
	GitHubOpenCodeReviewMaxFiles  int
	GitHubLocalRepoRoots          []string

	// Redis Streams job queue
	RedisQueueEnabled    bool
	RedisURL             string
	RedisStream          string
	RedisGroup           string
	RedisConsumer        string
	RedisMessageStream   string
	RedisMessageGroup    string
	RedisMessageConsumer string
	RedisFeaturesEnabled bool
	RedisCacheTTL        time.Duration
	RedisIdempotencyTTL  time.Duration
	RedisLockTTL         time.Duration

	// Memory
	MemoryEnabled             bool
	MemoryConfirmationEnabled bool
	MemoryDatabaseDSN         string
	MemoryEmbeddingDimension  int
	MemoryIncludeChatArchive  bool
	MemoryChatVisibility      string
	// Chat archive source (read-only long-term chat memory). Table/column
	// names are configurable so other deployments can point at their own
	// chat-archive schema without editing code.
	MemoryChatArchiveTable      string
	MemoryChatArchiveTextColumn string
	MemoryChatArchiveTimeColumn string
	MemoryIncludeMediaArchive   bool
	MemoryMediaVisibility       string
	MemoryMediaArchiveTable     string
	MemoryMediaOCRColumn        string
	MemoryMediaCaptionColumn    string
	MemoryMediaTimeColumn       string
	MemoryMediaSenderColumn     string
	MemoryMediaFilePathColumn   string
	MemoryMediaMsgIDColumn      string
	MemoryMediaStatusColumn     string
	MemoryMediaRoot             string
	MemoryMediaVault            string
	MemoryMediaSendImage        bool

	// Profile
	ProfileID string

	// Behavior
	DryRun                       bool
	StreamingReplyEnabled        bool
	StreamingReplyUpdateInterval time.Duration
	ProactiveTopicEnabled        bool
	ProactiveTopicCheckInterval  time.Duration
	ProactiveTopicCooldown       time.Duration
	ProactiveTopicQuietPeriod    time.Duration
	UnansweredReminderEnabled    bool
	UnansweredReminderAfter      time.Duration
	UnansweredReminderCheck      time.Duration

	// Local document RAG (MinerU)
	DocumentRAGEnabled       bool
	MinerUCommand            string
	MinerUBackend            string
	MinerUModelSource        string
	DocumentStorageDir       string
	DocumentMaxBytes         int64
	DocumentParseTimeout     time.Duration
	DocumentChunkChars       int
	DocumentChunkOverlap     int
	DocumentRetrievalBackend string
	LightRAGBaseURL          string
	LightRAGAPIKey           string
	LightRAGAPIKeyFile       string
	LightRAGQueryMode        string
	LightRAGTimeout          time.Duration
	LightRAGIngestTimeout    time.Duration
	LightRAGFallbackLocal    bool

	// External search
	ExternalSearchEnabled bool
	ExternalSearchBackend string
	DeerFlowBackendDir    string
	DeerFlowPython        string
	DeerFlowGatewayURL    string
	ClaudeCodeCLI         string

	// Local daily job
	LocalDailyJobModule      string
	LocalDailyJobRunAt       string
	LoveNoteDocToken         string
	LoveNoteWikiToken        string
	LoveNoteEnabled          bool
	LoveNoteCheckInterval    time.Duration
	LoveNoteMaxDailyComments int

	// Health
	HealthCheckCooldown time.Duration

	// Event
	EventMaxAgeSeconds int
}

func Load() *Config {
	loadDotEnv(".env")
	llmProvider := strings.ToLower(getEnv("LLM_PROVIDER", "auto"))
	llmProtocol, llmBaseURL, llmModel := llmProviderDefaults(llmProvider)
	llmProtocol = getEnv("LLM_PROTOCOL", llmProtocol)
	llmBaseURL = getEnv("LLM_BASE_URL", getEnv("DEEPSEEK_BASE_URL", llmBaseURL))
	llmModel = getEnv("LLM_MODEL", getEnv("DEEPSEEK_MODEL", getEnv("ANTHROPIC_MODEL", llmModel)))
	llmAPIKey := getEnv("LLM_API_KEY", llmProviderAPIKey(llmProvider, llmProtocol))
	lightRAGKeyFile := getEnv("LIGHTRAG_API_KEY_FILE", ".lightrag-api-key")
	documentBackendDefault := "local"
	if _, err := os.Stat(lightRAGKeyFile); err == nil {
		documentBackendDefault = "lightrag"
	}
	redisQueueEnabled := getEnvBool("REDIS_QUEUE_ENABLED", false)
	redisFeaturesEnabled := getEnvBool("REDIS_FEATURES_ENABLED", redisQueueEnabled)
	c := &Config{
		FeishuAppID:        getEnv("FEISHU_APP_ID", ""),
		FeishuAppSecret:    getEnv("FEISHU_APP_SECRET", ""),
		FeishuChatID:       getEnv("FEISHU_CHAT_ID", ""),
		FeishuChatName:     getEnv("FEISHU_CHAT_NAME", ""),
		FeishuBotOpenID:    getEnv("FEISHU_BOT_OPEN_ID", ""),
		FeishuBotName:      getEnv("FEISHU_BOT_NAME", ""),
		FeishuOwnerOpenID:  getEnv("FEISHU_OWNER_OPEN_ID", ""),
		FeishuTargetOpenID: getEnv("FEISHU_TARGET_OPEN_ID", ""),
		FeishuReadMsg:      getEnvBool("FEISHU_READ_MESSAGES", true),

		LLMProvider:     llmProvider,
		LLMBackend:      strings.ToLower(getEnv("LLM_BACKEND", "api")),
		LLMProtocol:     llmProtocol,
		DeepSeekAPIKey:  llmAPIKey,
		DeepSeekBaseURL: llmBaseURL,
		DeepSeekModel:   llmModel,

		OllamaBaseURL:     getEnv("OLLAMA_BASE_URL", getEnv("MEMORY_OLLAMA_BASE_URL", "http://localhost:11434")),
		OllamaModel:       getEnv("OLLAMA_MODEL", getEnv("MEMORY_OLLAMA_EMBED_MODEL", "qwen3-embedding:0.6b")),
		OllamaVisionModel: getEnv("OLLAMA_VISION_MODEL", "qwen3-vl:4b"),
		MemoryEmbeddingProvider: strings.ToLower(getEnv(
			"MEMORY_EMBEDDING_PROVIDER",
			defaultEmbeddingProvider(llmBaseURL),
		)),
		MemoryEmbeddingBaseURL: getEnv("MEMORY_EMBEDDING_BASE_URL", llmBaseURL),
		MemoryEmbeddingAPIKey:  getEnv("MEMORY_EMBEDDING_API_KEY", llmAPIKey),
		MemoryEmbeddingModel:   getEnv("MEMORY_EMBEDDING_MODEL", "doubao-embedding-vision-251215"),
		FeishuOCREnabled:       getEnvBool("FEISHU_OCR_ENABLED", true),
		FeishuOCRCooldown:      getEnvDuration("FEISHU_OCR_COOLDOWN_SECONDS", 5*time.Minute),
		LocalOCREnabled:        getEnvBool("LOCAL_OCR_ENABLED", true),
		LocalOCRBackend:        getEnv("LOCAL_OCR_BACKEND", "feishu"),
		AppleVisionOCRPath:     getEnv("APPLE_VISION_OCR_BINARY", "bin/macos-vision-ocr"),
		LocalOCRTimeout:        getEnvDuration("LOCAL_OCR_TIMEOUT_SECONDS", 15*time.Second),
		// Keep local image captioning opt-in until the model store is available.
		LocalVisionEnabled: getEnvBool("LOCAL_VISION_ENABLED", false),

		GitHubUsername:                getEnv("GH_USERNAME", getEnv("GITHUB_USERNAME", "")),
		GitHubToken:                   getEnv("GH_TOKEN", getEnv("GITHUB_TOKEN", "")),
		PollInterval:                  getEnvDuration("POLL_INTERVAL_SECONDS", time.Minute),
		GitHubDailyDigestTime:         getEnv("GITHUB_DAILY_DIGEST_TIME", "23:00"),
		GitHubDailyDigestWindowHours:  getEnvInt("GITHUB_DAILY_DIGEST_WINDOW_HOURS", 24),
		GitHubProjectAgentEnabled:     getEnvBool("GITHUB_PROJECT_AGENT_ENABLED", true),
		GitHubProjectAgentTimeout:     getEnvDurationUnit("GITHUB_PROJECT_AGENT_TIMEOUT_SECONDS", 12*time.Second, time.Second),
		GitHubProjectAgentConcurrency: getEnvInt("GITHUB_PROJECT_AGENT_CONCURRENCY", 3),
		GitHubOpenCodeReviewEnabled:   getEnvBool("GITHUB_OPEN_CODE_REVIEW_ENABLED", true),
		GitHubOpenCodeReviewCommand:   getEnv("GITHUB_OPEN_CODE_REVIEW_COMMAND", ""),
		GitHubOpenCodeReviewTimeout:   getEnvDurationUnit("GITHUB_OPEN_CODE_REVIEW_TIMEOUT_SECONDS", 2*time.Minute, time.Second),
		GitHubOpenCodeReviewMaxFiles:  getEnvInt("GITHUB_OPEN_CODE_REVIEW_MAX_FILES", 12),
		GitHubLocalRepoRoots:          splitEnv(getEnv("GITHUB_LOCAL_REPO_ROOTS", ""), ","),
		RedisQueueEnabled:             redisQueueEnabled,
		RedisURL:                      getEnv("REDIS_URL", "redis://127.0.0.1:6379/0"),
		RedisStream:                   getEnv("REDIS_STREAM", "github_digest_jobs"),
		RedisGroup:                    getEnv("REDIS_GROUP", "github-digest-workers"),
		RedisConsumer:                 getEnv("REDIS_CONSUMER", "mac-local"),
		RedisMessageStream:            getEnv("REDIS_MESSAGE_STREAM", "feishu_message_jobs"),
		RedisMessageGroup:             getEnv("REDIS_MESSAGE_GROUP", "feishu-message-workers"),
		RedisMessageConsumer:          getEnv("REDIS_MESSAGE_CONSUMER", getEnv("REDIS_CONSUMER", "mac-local")+"-messages"),
		RedisFeaturesEnabled:          redisFeaturesEnabled,
		RedisCacheTTL:                 getEnvDuration("REDIS_CACHE_TTL_SECONDS", 5*time.Minute),
		RedisIdempotencyTTL:           getEnvDuration("REDIS_IDEMPOTENCY_TTL_SECONDS", 30*24*time.Hour),
		RedisLockTTL:                  getEnvDuration("REDIS_LOCK_TTL_SECONDS", 30*time.Minute),

		MemoryEnabled:             getEnvBool("MEMORY_ENABLED", true),
		MemoryConfirmationEnabled: getEnvBool("MEMORY_CONFIRMATION_ENABLED", true),
		MemoryDatabaseDSN:         normalizeJDBCMySQLDSN(getEnv("MEMORY_DATABASE_DSN", "")),
		MemoryEmbeddingDimension:  getEnvInt("MEMORY_EMBEDDING_DIMENSION", 1024),
		MemoryIncludeChatArchive:  getEnvBool("MEMORY_INCLUDE_CHAT_ARCHIVE", false),
		MemoryChatVisibility:      getEnv("MEMORY_CHAT_ARCHIVE_VISIBILITY", "owner_only"),

		MemoryChatArchiveTable:      getEnv("MEMORY_CHAT_ARCHIVE_TABLE", "chat_message_chunks"),
		MemoryChatArchiveTextColumn: getEnv("MEMORY_CHAT_ARCHIVE_TEXT_COLUMN", "chunk_text"),
		MemoryChatArchiveTimeColumn: getEnv("MEMORY_CHAT_ARCHIVE_TIME_COLUMN", "end_time"),
		MemoryIncludeMediaArchive:   getEnvBool("MEMORY_INCLUDE_MEDIA_ARCHIVE", false),
		MemoryMediaVisibility:       getEnv("MEMORY_MEDIA_ARCHIVE_VISIBILITY", "owner_only"),
		MemoryMediaArchiveTable:     getEnv("MEMORY_MEDIA_ARCHIVE_TABLE", "media_assets"),
		MemoryMediaOCRColumn:        getEnv("MEMORY_MEDIA_OCR_COLUMN", "ocr_text"),
		MemoryMediaCaptionColumn:    getEnv("MEMORY_MEDIA_CAPTION_COLUMN", "caption"),
		MemoryMediaTimeColumn:       getEnv("MEMORY_MEDIA_TIME_COLUMN", "sent_at"),
		MemoryMediaSenderColumn:     getEnv("MEMORY_MEDIA_SENDER_COLUMN", "sender"),
		MemoryMediaFilePathColumn:   getEnv("MEMORY_MEDIA_FILE_PATH_COLUMN", "file_path"),
		MemoryMediaMsgIDColumn:      getEnv("MEMORY_MEDIA_MSGID_COLUMN", "msgid"),
		MemoryMediaStatusColumn:     getEnv("MEMORY_MEDIA_STATUS_COLUMN", "path_status"),
		MemoryMediaRoot:             getEnv("MEMORY_MEDIA_ROOT", ""),
		MemoryMediaVault:            getEnv("MEMORY_MEDIA_VAULT", filepath.Join("memory_data", getEnv("PROFILE_ID", "default"), "media")),
		MemoryMediaSendImage:        getEnvBool("MEMORY_MEDIA_SEND_IMAGE", true),

		ProfileID: getEnv("PROFILE_ID", "default"),

		DryRun:                       getEnvBool("DRY_RUN", true),
		StreamingReplyEnabled:        getEnvBool("STREAMING_REPLY_ENABLED", true),
		StreamingReplyUpdateInterval: getEnvDuration("STREAMING_REPLY_UPDATE_INTERVAL_SECONDS", 350*time.Millisecond),
		// Proactive messages are opt-in: a companion bot should not start a
		// periodic conversation unless its owner explicitly enables it.
		ProactiveTopicEnabled:       getEnvBool("PROACTIVE_TOPIC_ENABLED", false),
		ProactiveTopicCheckInterval: getEnvDuration("PROACTIVE_TOPIC_CHECK_INTERVAL_SECONDS", 5*time.Minute),
		ProactiveTopicCooldown:      getEnvDurationUnit("PROACTIVE_TOPIC_COOLDOWN_HOURS", 24*time.Hour, time.Hour),
		ProactiveTopicQuietPeriod:   getEnvDurationUnit("PROACTIVE_TOPIC_QUIET_PERIOD_MINUTES", 30*time.Minute, time.Minute),
		UnansweredReminderEnabled:   getEnvBool("UNANSWERED_REMINDER_ENABLED", true),
		UnansweredReminderAfter:     getEnvDuration("UNANSWERED_REMINDER_AFTER_SECONDS", 90*time.Second),
		UnansweredReminderCheck:     getEnvDuration("UNANSWERED_REMINDER_CHECK_SECONDS", 15*time.Second),

		DocumentRAGEnabled:       getEnvBool("DOCUMENT_RAG_ENABLED", true),
		MinerUCommand:            getEnv("MINERU_COMMAND", filepath.Join(".venv-mineru", "bin", "mineru")),
		MinerUBackend:            getEnv("MINERU_BACKEND", "pipeline"),
		MinerUModelSource:        getEnv("MINERU_MODEL_SOURCE", "modelscope"),
		DocumentStorageDir:       getEnv("DOCUMENT_STORAGE_DIR", filepath.Join("memory_data", getEnv("PROFILE_ID", "default"), "documents")),
		DocumentMaxBytes:         int64(getEnvInt("DOCUMENT_MAX_MB", 25)) * 1024 * 1024,
		DocumentParseTimeout:     getEnvDurationUnit("DOCUMENT_PARSE_TIMEOUT_MINUTES", 15*time.Minute, time.Minute),
		DocumentChunkChars:       getEnvInt("DOCUMENT_CHUNK_CHARS", 1200),
		DocumentChunkOverlap:     getEnvInt("DOCUMENT_CHUNK_OVERLAP", 150),
		DocumentRetrievalBackend: strings.ToLower(getEnv("DOCUMENT_RAG_BACKEND", documentBackendDefault)),
		LightRAGBaseURL:          getEnv("LIGHTRAG_BASE_URL", "http://127.0.0.1:9621"),
		LightRAGAPIKey:           getEnv("LIGHTRAG_API_KEY", readSecretFile(lightRAGKeyFile)),
		LightRAGAPIKeyFile:       lightRAGKeyFile,
		LightRAGQueryMode:        getEnv("LIGHTRAG_QUERY_MODE", "mix"),
		LightRAGTimeout:          getEnvDurationUnit("LIGHTRAG_TIMEOUT_SECONDS", 300*time.Second, time.Second),
		LightRAGIngestTimeout:    getEnvDurationUnit("LIGHTRAG_INGEST_TIMEOUT_MINUTES", 15*time.Minute, time.Minute),
		LightRAGFallbackLocal:    getEnvBool("LIGHTRAG_FALLBACK_LOCAL", true),

		ExternalSearchEnabled: getEnvBool("EXTERNAL_SEARCH_ENABLED", false),
		ExternalSearchBackend: getEnv("EXTERNAL_SEARCH_BACKEND", "deerflow"),
		DeerFlowBackendDir:    getEnv("DEERFLOW_BACKEND_DIR", ""),
		DeerFlowPython:        getEnv("DEERFLOW_PYTHON", "python"),
		DeerFlowGatewayURL:    getEnv("DEERFLOW_GATEWAY_URL", ""),
		ClaudeCodeCLI:         getEnv("CLAUDE_CODE_CLI", "claude"),

		LocalDailyJobModule:      getEnv("LOCAL_DAILY_JOB_MODULE", ""),
		LocalDailyJobRunAt:       getEnv("LOCAL_DAILY_JOB_RUN_AT", "23:55"),
		LoveNoteDocToken:         getEnv("LOVE_NOTE_DOC_TOKEN", ""),
		LoveNoteWikiToken:        getEnv("LOVE_NOTE_WIKI_TOKEN", ""),
		LoveNoteEnabled:          getEnvBool("LOVE_NOTE_ENABLED", false),
		LoveNoteCheckInterval:    getEnvDuration("LOVE_NOTE_CHECK_INTERVAL_SECONDS", 5*time.Minute),
		LoveNoteMaxDailyComments: getEnvInt("LOVE_NOTE_MAX_DAILY_COMMENTS", 2),

		HealthCheckCooldown: getEnvDuration("STATUS_NOTIFY_COOLDOWN_SECONDS", 5*time.Minute),

		EventMaxAgeSeconds: getEnvInt("FEISHU_EVENT_MAX_AGE_SECONDS", 300),
	}

	if repos := getEnv("GH_PRIVATE_REPOS", getEnv("GITHUB_PRIVATE_REPOS", "")); repos != "" {
		c.GitHubPrivateRepos = splitEnv(repos, ",")
	}

	return c
}

func defaultEmbeddingProvider(llmBaseURL string) string {
	if strings.Contains(strings.ToLower(llmBaseURL), "/api/plan/v3") {
		return "ark"
	}
	return "ollama"
}

func readSecretFile(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func llmProviderDefaults(provider string) (protocol, baseURL, model string) {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "anthropic", "claude":
		return "anthropic", "https://api.anthropic.com", "claude-sonnet-4-6"
	case "openai":
		return "openai", "https://api.openai.com", "gpt-5-mini"
	case "volcengine", "volcengine-agent-plan", "ark-agent-plan":
		return "openai", "https://ark.cn-beijing.volces.com/api/plan/v3", "glm-5.2"
	case "deepseek":
		return "openai", "https://api.deepseek.com", "deepseek-chat"
	default:
		return "auto", "https://api.deepseek.com", "deepseek-chat"
	}
}

func llmProviderAPIKey(provider, protocol string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "anthropic", "claude":
		return getEnv("ANTHROPIC_API_KEY", getEnv("ANTHROPIC_AUTH_TOKEN", ""))
	case "openai":
		return getEnv("OPENAI_API_KEY", "")
	case "deepseek":
		return getEnv("DEEPSEEK_API_KEY", "")
	case "volcengine", "volcengine-agent-plan", "ark-agent-plan":
		return getEnv("ARK_AGENT_PLAN_API_KEY", "")
	}
	if strings.EqualFold(protocol, "anthropic") {
		return getEnv("ANTHROPIC_API_KEY", getEnv("ANTHROPIC_AUTH_TOKEN", ""))
	}
	return getEnv(
		"ARK_AGENT_PLAN_API_KEY",
		getEnv("DEEPSEEK_API_KEY",
			getEnv("OPENAI_API_KEY",
				getEnv("ANTHROPIC_API_KEY", getEnv("ANTHROPIC_AUTH_TOKEN", "")))),
	)
}

func loadDotEnv(path string) {
	file, err := os.Open(path)
	if err != nil {
		return
	}
	defer func() {
		if err := file.Close(); err != nil {
			return
		}
	}()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || !strings.Contains(line, "=") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		key := strings.TrimSpace(parts[0])
		value := strings.Trim(strings.TrimSpace(parts[1]), `"'`)
		if key == "" || os.Getenv(key) != "" {
			continue
		}
		if err := os.Setenv(key, value); err != nil {
			return
		}
	}
}

func getEnv(key, defaultVal string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return defaultVal
}

func getEnvBool(key string, defaultVal bool) bool {
	if v := os.Getenv(key); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return defaultVal
}

func getEnvInt(key string, defaultVal int) int {
	if v := os.Getenv(key); v != "" {
		if i, err := strconv.Atoi(v); err == nil {
			return i
		}
	}
	return defaultVal
}

func getEnvDuration(key string, defaultVal time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if i, err := strconv.Atoi(v); err == nil {
			return time.Duration(i) * time.Second
		}
	}
	return defaultVal
}

func getEnvDurationUnit(key string, defaultVal, unit time.Duration) time.Duration {
	if value := os.Getenv(key); value != "" {
		if number, err := strconv.Atoi(value); err == nil {
			return time.Duration(number) * unit
		}
		if duration, err := time.ParseDuration(value); err == nil {
			return duration
		}
	}
	return defaultVal
}

func splitEnv(v, sep string) []string {
	if v == "" {
		return nil
	}
	var out []string
	for _, part := range splitString(v, sep) {
		part = trimString(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func splitString(s, sep string) []string {
	var out []string
	start := 0
	for i := 0; i <= len(s)-len(sep); i++ {
		if s[i:i+len(sep)] == sep {
			out = append(out, s[start:i])
			start = i + len(sep)
			i += len(sep) - 1
		}
	}
	out = append(out, s[start:])
	return out
}

func trimString(s string) string {
	i, j := 0, len(s)-1
	for i < j && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
		i++
	}
	for j >= i && (s[j] == ' ' || s[j] == '\t' || s[j] == '\n' || s[j] == '\r') {
		j--
	}
	return s[i : j+1]
}

func normalizeJDBCMySQLDSN(dsn string) string {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return ""
	}
	const jdbcPrefix = "jdbc:mysql://"
	if strings.HasPrefix(dsn, jdbcPrefix) {
		return mysqlURLToGoDSN("mysql://" + strings.TrimPrefix(dsn, jdbcPrefix))
	}
	if strings.HasPrefix(dsn, "mysql://") {
		return mysqlURLToGoDSN(dsn)
	}
	return dsn
}

func mysqlURLToGoDSN(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	user := "root"
	if u.User != nil {
		user = u.User.Username()
		if password, ok := u.User.Password(); ok {
			user = fmt.Sprintf("%s:%s", user, password)
		}
	}
	dbName := strings.TrimPrefix(u.Path, "/")
	query := u.RawQuery
	if query == "" {
		query = "parseTime=true&charset=utf8mb4"
	}
	return fmt.Sprintf("%s@tcp(%s)/%s?%s", user, u.Host, dbName, query)
}

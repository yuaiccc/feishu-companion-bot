package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"time"

	"feishu-companion-bot/internal/config"
	"feishu-companion-bot/internal/feishu"
	"feishu-companion-bot/internal/memory"
	"feishu-companion-bot/internal/notes"
	localocr "feishu-companion-bot/internal/ocr"
)

type check struct {
	name     string
	critical bool
	err      error
	detail   string
}

func main() {
	online := flag.Bool("online", false, "同时验证飞书鉴权和群访问")
	flag.Parse()
	cfg := config.Load()
	llmCheck := require(cfg.DeepSeekAPIKey != "", "LLM_API_KEY/ANTHROPIC_API_KEY/DEEPSEEK_API_KEY 未配置")
	llmDetail := cfg.LLMProtocol + "/" + cfg.DeepSeekModel
	if cfg.LLMBackend == "claude_code" {
		_, err := exec.LookPath(cfg.ClaudeCodeCLI)
		llmCheck = err
		llmDetail = "claude_code/" + cfg.ClaudeCodeCLI
	}
	checks := []check{
		{name: "运行环境", detail: runtime.GOOS + "/" + runtime.GOARCH + " go=" + runtime.Version()},
		{name: "飞书凭证", critical: true, err: require(cfg.FeishuAppID != "" && cfg.FeishuAppSecret != "", "FEISHU_APP_ID/SECRET 未配置")},
		{name: "LLM", critical: true, err: llmCheck, detail: llmDetail},
	}
	engine := localocr.NewAppleVision(cfg.AppleVisionOCRPath, cfg.LocalOCRTimeout)
	checks = append(checks, check{name: "Apple Vision OCR", err: engine.Available(), detail: cfg.AppleVisionOCRPath})

	embedder := memory.NewProviderEmbedder(
		cfg.MemoryEmbeddingProvider, cfg.MemoryEmbeddingBaseURL,
		cfg.MemoryEmbeddingAPIKey, cfg.MemoryEmbeddingModel,
		cfg.OllamaBaseURL, cfg.OllamaModel, cfg.MemoryEmbeddingDimension,
	)
	started := time.Now()
	vec, embedErr := embedder.Embed("飞书陪伴机器人健康检查")
	checks = append(checks, check{name: "Embedding", critical: cfg.MemoryEnabled, err: embedErr, detail: fmt.Sprintf("provider=%s model=%s dim=%d latency=%s", cfg.MemoryEmbeddingProvider, cfg.MemoryEmbeddingModel, len(vec), time.Since(started).Round(time.Millisecond))})

	store, localErr := memory.NewSearchStore(cfg.ProfileID, "memory_data", embedder)
	localDetail := "profile=" + cfg.ProfileID
	if localErr == nil {
		localDetail = fmt.Sprintf("profile=%s items=%d", cfg.ProfileID, len(store.All()))
	}
	checks = append(checks, check{name: "本地 JSON 记忆", critical: cfg.MemoryEnabled, err: localErr, detail: localDetail})

	if cfg.DocumentRAGEnabled && cfg.DocumentRetrievalBackend == "lightrag" {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, cfg.LightRAGBaseURL+"/health", nil)
		if reqErr == nil && cfg.LightRAGAPIKey != "" {
			req.Header.Set("X-API-Key", cfg.LightRAGAPIKey)
		}
		var healthErr error
		if reqErr != nil {
			healthErr = reqErr
		} else {
			response, err := http.DefaultClient.Do(req)
			healthErr = err
			if err == nil {
				_ = response.Body.Close()
				if response.StatusCode < 200 || response.StatusCode >= 300 {
					healthErr = fmt.Errorf("HTTP %d", response.StatusCode)
				}
			}
		}
		cancel()
		checks = append(checks, check{name: "LightRAG REST", critical: !cfg.LightRAGFallbackLocal, err: healthErr, detail: cfg.LightRAGBaseURL})
	}

	if *online {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		client := feishu.NewClient(cfg.FeishuAppID, cfg.FeishuAppSecret, cfg.FeishuBotOpenID)
		err := client.HealthCheck(ctx, cfg.FeishuChatID)
		checks = append(checks, check{name: "飞书 OpenAPI", critical: true, err: err, detail: "真实鉴权与群访问"})
		if cfg.LoveNoteEnabled && (cfg.LoveNoteDocToken != "" || cfg.LoveNoteWikiToken != "") {
			noteClient := notes.NewClient(cfg.FeishuAppID, cfg.FeishuAppSecret)
			docToken := cfg.LoveNoteDocToken
			var noteErr error
			if docToken == "" {
				docToken, noteErr = noteClient.ResolveWikiDocToken(ctx, cfg.LoveNoteWikiToken)
			}
			blocks := 0
			if noteErr == nil {
				var items []notes.Block
				items, noteErr = noteClient.GetBlocks(ctx, docToken)
				blocks = len(items)
			}
			checks = append(checks, check{name: "恋爱笔记只读链路", err: noteErr, detail: fmt.Sprintf("blocks=%d", blocks)})
		}
	}

	failed := false
	for _, item := range checks {
		status := "OK"
		if item.err != nil {
			status = "WARN"
			if item.critical {
				status = "FAIL"
				failed = true
			}
		}
		fmt.Printf("%-5s %-22s %s", status, item.name, item.detail)
		if item.err != nil {
			fmt.Printf(" (%v)", item.err)
		}
		fmt.Println()
	}
	if failed {
		os.Exit(1)
	}
}

func require(ok bool, message string) error {
	if !ok {
		return fmt.Errorf("%s", message)
	}
	return nil
}

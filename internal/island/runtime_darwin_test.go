//go:build darwin

package island

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSwiftHelperCompiles(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	binary, err := resolveHelperBinary(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(binary)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&0o100 == 0 {
		t.Fatalf("helper is not executable: %s", binary)
	}
	if filepath.Base(binary) != "feishu-agent-island" {
		t.Fatalf("unexpected binary: %s", binary)
	}
}

func TestVisualPreview(t *testing.T) {
	if os.Getenv("FEISHU_AGENT_ISLAND_VISUAL_TEST") != "1" {
		t.Skip("set FEISHU_AGENT_ISLAND_VISUAL_TEST=1 for a local UI preview")
	}
	ctx, cancel := context.WithCancel(context.Background())
	publisher := Start(ctx)
	defer func() {
		cancel()
		publisher.Close()
	}()

	steps := []Event{
		{ID: "preview", Phase: PhaseReceived, Title: "飞书私聊", Detail: "收到新消息", Visible: true},
		{ID: "preview", Phase: PhasePlanning, Title: "飞书私聊", Detail: "正在理解意图", Visible: true},
		{ID: "preview", Phase: PhaseMemory, Title: "飞书私聊", Detail: "正在检索记忆", Visible: true},
		{ID: "preview", Phase: PhaseGenerating, Title: "飞书私聊", Detail: "正在调用火山方舟", Visible: true},
		{ID: "preview", Phase: PhaseCompleted, Title: "飞书私聊", Detail: "回复已发送", Visible: true},
	}
	for _, step := range steps {
		publisher.Publish(step)
		time.Sleep(1200 * time.Millisecond)
	}
	time.Sleep(3500 * time.Millisecond)
}

//go:build darwin

package island

import (
	"bufio"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed helper.swift
var helperSource []byte

const eventQueueSize = 32

type nativePublisher struct {
	cancel context.CancelFunc
	events chan Event
	done   chan struct{}
	closed atomic.Bool
	once   sync.Once
}

func startPlatform(parent context.Context) Publisher {
	if disabledByEnvironment() {
		return Noop()
	}
	ctx, cancel := context.WithCancel(parent)
	publisher := &nativePublisher{
		cancel: cancel,
		events: make(chan Event, eventQueueSize),
		done:   make(chan struct{}),
	}
	go publisher.run(ctx)
	return publisher
}

func disabledByEnvironment() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("FEISHU_AGENT_ISLAND"))) {
	case "0", "false", "off", "disabled":
		return true
	default:
		return false
	}
}

func (p *nativePublisher) Publish(event Event) {
	if p == nil || p.closed.Load() {
		return
	}
	event = normalizeEvent(event)
	select {
	case p.events <- event:
		return
	default:
	}

	// Keep the newest state when a burst of stream updates fills the queue.
	select {
	case <-p.events:
	default:
	}
	select {
	case p.events <- event:
	default:
	}
}

func (p *nativePublisher) Close() {
	if p == nil {
		return
	}
	p.once.Do(func() {
		p.closed.Store(true)
		p.cancel()
		<-p.done
	})
}

func (p *nativePublisher) run(ctx context.Context) {
	defer close(p.done)

	binary, err := resolveHelperBinary(ctx, "")
	if err != nil {
		log.Printf("[灵动岛] 原生 helper 准备失败，已降级为无界面模式: %v", err)
		return
	}

	cmd := exec.Command(binary)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		log.Printf("[灵动岛] 无法建立 helper 输入管道: %v", err)
		return
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		log.Printf("[灵动岛] 无法建立 helper 输出管道: %v", err)
		return
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		log.Printf("[灵动岛] 无法建立 helper 日志管道: %v", err)
		return
	}
	if err := cmd.Start(); err != nil {
		log.Printf("[灵动岛] helper 启动失败，已降级为无界面模式: %v", err)
		return
	}

	go scanHelperOutput("stdout", stdout)
	go scanHelperOutput("stderr", stderr)

	encoder := json.NewEncoder(stdin)
	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
	}()

	log.Printf("[灵动岛] macOS 原生界面已启动")
	for {
		select {
		case <-ctx.Done():
			_ = encoder.Encode(map[string]string{"type": "shutdown"})
			_ = stdin.Close()
			timer := time.NewTimer(500 * time.Millisecond)
			defer timer.Stop()
			select {
			case <-waitCh:
			case <-timer.C:
				_ = cmd.Process.Kill()
				<-waitCh
			}
			return
		case err := <-waitCh:
			if err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("[灵动岛] helper 已退出，机器人继续无界面运行: %v", err)
			}
			return
		case event := <-p.events:
			if err := encoder.Encode(map[string]any{
				"type":  "update",
				"state": event,
			}); err != nil {
				log.Printf("[灵动岛] 状态发送失败，机器人继续运行: %v", err)
				return
			}
		}
	}
}

func scanHelperOutput(stream string, reader interface{ Read([]byte) (int, error) }) {
	scanner := bufio.NewScanner(reader)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line != "" && line != `{"type":"ready"}` {
			log.Printf("[灵动岛:%s] %s", stream, line)
		}
	}
}

func resolveHelperBinary(ctx context.Context, cacheRoot string) (string, error) {
	if len(helperSource) == 0 {
		return "", errors.New("embedded Swift helper is empty")
	}
	if cacheRoot == "" {
		userCache, err := os.UserCacheDir()
		if err != nil {
			return "", fmt.Errorf("resolve user cache: %w", err)
		}
		cacheRoot = filepath.Join(userCache, "feishu-companion-bot", "agent-island")
	}

	sum := sha256.Sum256(helperSource)
	version := hex.EncodeToString(sum[:8])
	buildDir := filepath.Join(cacheRoot, version)
	sourcePath := filepath.Join(buildDir, "agent-island.swift")
	binaryPath := filepath.Join(buildDir, "feishu-agent-island")
	if info, err := os.Stat(binaryPath); err == nil && info.Mode().IsRegular() {
		return binaryPath, nil
	}
	if err := os.MkdirAll(buildDir, 0o700); err != nil {
		return "", fmt.Errorf("create helper cache: %w", err)
	}
	if err := os.WriteFile(sourcePath, helperSource, 0o600); err != nil {
		return "", fmt.Errorf("write helper source: %w", err)
	}

	output, err := exec.CommandContext(
		ctx,
		"/usr/bin/xcrun",
		"swiftc",
		"-O",
		"-framework", "AppKit",
		"-framework", "SwiftUI",
		sourcePath,
		"-o", binaryPath,
	).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("compile Swift helper: %w: %s", err, strings.TrimSpace(string(output)))
	}
	if err := os.Chmod(binaryPath, 0o700); err != nil {
		return "", fmt.Errorf("mark helper executable: %w", err)
	}
	return binaryPath, nil
}

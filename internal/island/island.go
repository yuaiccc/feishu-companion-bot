// Package island publishes privacy-safe bot activity to the local macOS notch.
//
// The package is deliberately best-effort: failures in the optional native UI
// must never delay or fail a Feishu reply. Non-macOS builds use a no-op
// publisher so unsupported platforms keep the same bot binary.
package island

import (
	"context"
	"strings"
	"unicode/utf8"
)

// Phase describes the small set of states rendered by the native helper.
type Phase string

const (
	PhaseReceived   Phase = "received"
	PhasePlanning   Phase = "planning"
	PhaseMemory     Phase = "memory"
	PhaseTool       Phase = "tool"
	PhaseGenerating Phase = "generating"
	PhasePending    Phase = "pending"
	PhaseCompleted  Phase = "completed"
	PhaseError      Phase = "error"
)

const (
	maxTitleRunes  = 48
	maxDetailRunes = 96
)

// Event is the complete display state for one bot task. Message content and
// Feishu identifiers are intentionally not required by the UI contract.
type Event struct {
	ID      string `json:"id"`
	Phase   Phase  `json:"phase"`
	Title   string `json:"title"`
	Detail  string `json:"detail"`
	Visible bool   `json:"visible"`
}

// Publisher is safe for concurrent use and never blocks the message pipeline.
type Publisher interface {
	Publish(Event)
	Close()
}

// Start launches the platform implementation. On unsupported platforms it
// returns a no-op publisher.
func Start(ctx context.Context) Publisher {
	return startPlatform(ctx)
}

// Noop returns a publisher suitable for tests and disabled configurations.
func Noop() Publisher {
	return noopPublisher{}
}

type noopPublisher struct{}

func (noopPublisher) Publish(Event) {}
func (noopPublisher) Close()        {}

func normalizeEvent(event Event) Event {
	event.ID = strings.TrimSpace(event.ID)
	event.Title = truncateRunes(strings.TrimSpace(event.Title), maxTitleRunes)
	event.Detail = truncateRunes(strings.TrimSpace(event.Detail), maxDetailRunes)
	if event.Title == "" {
		event.Title = "飞书机器人"
	}
	return event
}

func truncateRunes(value string, limit int) string {
	if limit <= 0 || utf8.RuneCountInString(value) <= limit {
		return value
	}
	runes := []rune(value)
	return string(runes[:limit-1]) + "…"
}

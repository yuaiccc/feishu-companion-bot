package island

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestEventAlwaysEncodesEmptyDetailForNativeHelper(t *testing.T) {
	data, err := json.Marshal(Event{ID: "pending", Phase: PhasePending})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"detail":""`) {
		t.Fatalf("native helper requires detail field, got %s", data)
	}
}

func TestNormalizeEventTrimsAndBoundsUserVisibleText(t *testing.T) {
	event := normalizeEvent(Event{
		ID:      " message-1 ",
		Phase:   PhasePlanning,
		Title:   "  " + strings.Repeat("标", 80) + "  ",
		Detail:  strings.Repeat("详", 140),
		Visible: true,
	})

	if event.ID != "message-1" {
		t.Fatalf("unexpected id: %q", event.ID)
	}
	if got := utf8.RuneCountInString(event.Title); got != maxTitleRunes {
		t.Fatalf("title runes = %d, want %d", got, maxTitleRunes)
	}
	if got := utf8.RuneCountInString(event.Detail); got != maxDetailRunes {
		t.Fatalf("detail runes = %d, want %d", got, maxDetailRunes)
	}
	if !strings.HasSuffix(event.Title, "…") || !strings.HasSuffix(event.Detail, "…") {
		t.Fatal("truncated fields must end with an ellipsis")
	}
}

func TestNormalizeEventUsesPrivacySafeFallbackTitle(t *testing.T) {
	event := normalizeEvent(Event{Phase: PhaseReceived, Visible: true})
	if event.Title != "飞书机器人" {
		t.Fatalf("title = %q", event.Title)
	}
}

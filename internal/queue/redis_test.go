package queue

import (
	"testing"

	"github.com/redis/go-redis/v9"
)

func TestJobFromMessageIncludesPayload(t *testing.T) {
	job, err := jobFromMessage(redis.XMessage{Values: map[string]interface{}{
		"job_id": "msg-1", "kind": "feishu_message", "window_hours": "0", "payload": `{"MessageID":"om_1"}`,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if job.ID != "msg-1" || job.Kind != "feishu_message" || job.Payload == "" {
		t.Fatalf("unexpected job: %#v", job)
	}
}

func TestJobFromMessageRejectsMissingFields(t *testing.T) {
	if _, err := jobFromMessage(redis.XMessage{Values: map[string]interface{}{
		"job_id": "msg-1", "kind": "feishu_message", "window_hours": "bad",
	}}); err == nil {
		t.Fatal("expected invalid window_hours error")
	}
}

func TestTruncateError(t *testing.T) {
	if got := truncateError("abcdef", 3); got != "abc" {
		t.Fatalf("truncateError() = %q", got)
	}
}

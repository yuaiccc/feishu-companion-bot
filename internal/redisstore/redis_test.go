package redisstore

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"
)

func TestStoreLockAndIdempotencyMarker(t *testing.T) {
	rawURL := os.Getenv("REDIS_URL")
	if rawURL == "" {
		rawURL = "redis://127.0.0.1:6379/0"
	}
	store, err := New(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := store.Ping(ctx); err != nil {
		t.Skipf("Redis unavailable: %v", err)
	}

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	lockKey := "codex:test:lock:" + suffix
	markerKey := "codex:test:marker:" + suffix

	first, acquired, err := store.TryLock(ctx, lockKey, 2*time.Second)
	if err != nil || !acquired {
		t.Fatalf("first lock = (%v, %v)", acquired, err)
	}
	second, acquired, err := store.TryLock(ctx, lockKey, 2*time.Second)
	if err != nil || acquired || second != nil {
		t.Fatalf("second lock should be rejected: lock=%v acquired=%v err=%v", second, acquired, err)
	}
	if err := first.Release(ctx); err != nil {
		t.Fatal(err)
	}
	third, acquired, err := store.TryLock(ctx, lockKey, 2*time.Second)
	if err != nil || !acquired {
		t.Fatalf("lock after release = (%v, %v)", acquired, err)
	}
	_ = third.Release(ctx)

	if err := store.Mark(ctx, markerKey, 2*time.Second); err != nil {
		t.Fatal(err)
	}
	marked, err := store.Exists(ctx, markerKey)
	if err != nil || !marked {
		t.Fatalf("marker = (%v, %v)", marked, err)
	}
}

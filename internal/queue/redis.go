package queue

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	defaultBlock       = 5 * time.Second
	defaultMinIdle     = 30 * time.Second
	defaultMaxAttempts = 5
)

// Job is the durable unit of work stored in a Redis Stream.
type Job struct {
	ID          string
	Kind        string
	ScheduledAt string
	WindowHours int
	Payload     string
}

type Handler func(context.Context, Job) error
type ErrorHandler func(Job, error)

type Queue struct {
	client           *redis.Client
	stream           string
	group            string
	name             string
	deadLetterStream string
	maxAttempts      int
}

func New(rawURL, stream, group, consumer string) (*Queue, error) {
	options, err := redis.ParseURL(rawURL)
	if err != nil {
		return nil, fmt.Errorf("parse redis url: %w", err)
	}
	if strings.TrimSpace(stream) == "" || strings.TrimSpace(group) == "" || strings.TrimSpace(consumer) == "" {
		return nil, fmt.Errorf("redis stream, group and consumer are required")
	}
	return &Queue{
		client:           redis.NewClient(options),
		stream:           stream,
		group:            group,
		name:             consumer,
		deadLetterStream: stream + ":dead",
		maxAttempts:      defaultMaxAttempts,
	}, nil
}

func (q *Queue) Close() error { return q.client.Close() }

func (q *Queue) Ping(ctx context.Context) error {
	return q.client.Ping(ctx).Err()
}

func (q *Queue) EnsureGroup(ctx context.Context) error {
	err := q.client.XGroupCreateMkStream(ctx, q.stream, q.group, "0-0").Err()
	if err != nil && !strings.Contains(err.Error(), "BUSYGROUP") {
		return err
	}
	return nil
}

// EnqueueOnce uses a short-lived key as an idempotency fence. The stream
// entry remains available for inspection in RedisInsight after it is ACKed.
func (q *Queue) EnqueueOnce(ctx context.Context, job Job) (bool, error) {
	if strings.TrimSpace(job.ID) == "" || strings.TrimSpace(job.Kind) == "" {
		return false, fmt.Errorf("job id and kind are required")
	}
	fenceKey := q.stream + ":job:" + job.ID
	set, err := q.client.SetNX(ctx, fenceKey, "1", 72*time.Hour).Result()
	if err != nil || !set {
		return set, err
	}
	_, err = q.client.XAdd(ctx, &redis.XAddArgs{
		Stream: q.stream,
		MaxLen: 1000,
		Approx: true,
		Values: map[string]interface{}{
			"job_id":       job.ID,
			"kind":         job.Kind,
			"scheduled_at": job.ScheduledAt,
			"window_hours": strconv.Itoa(job.WindowHours),
			"payload":      job.Payload,
		},
	}).Result()
	if err != nil {
		_ = q.client.Del(ctx, fenceKey).Err()
		return false, err
	}
	return true, nil
}

// Consume reads new jobs and periodically reclaims jobs left pending by a
// crashed or disconnected consumer. A failed handler is deliberately not
// ACKed, so it becomes eligible for retry after defaultMinIdle.
func (q *Queue) Consume(ctx context.Context, handler Handler, onError ErrorHandler) error {
	for {
		if err := q.consumePending(ctx, handler, onError); err != nil {
			return err
		}
		streams, err := q.client.XReadGroup(ctx, &redis.XReadGroupArgs{
			Group:    q.group,
			Consumer: q.name,
			Streams:  []string{q.stream, ">"},
			Count:    1,
			Block:    defaultBlock,
		}).Result()
		if err == redis.Nil {
			continue
		}
		if err != nil {
			return err
		}
		for _, stream := range streams {
			for _, message := range stream.Messages {
				if err := q.handleMessage(ctx, message, handler); err != nil && onError != nil {
					onError(jobForError(message), err)
				}
			}
		}
	}
}

func (q *Queue) consumePending(ctx context.Context, handler Handler, onError ErrorHandler) error {
	start := "0-0"
	for {
		messages, next, err := q.client.XAutoClaim(ctx, &redis.XAutoClaimArgs{
			Stream:   q.stream,
			Group:    q.group,
			Consumer: q.name,
			MinIdle:  defaultMinIdle,
			Start:    start,
			Count:    10,
		}).Result()
		if err != nil {
			return err
		}
		for _, message := range messages {
			if err := q.handleMessage(ctx, message, handler); err != nil && onError != nil {
				onError(jobForError(message), err)
			}
		}
		if len(messages) == 0 || next == "0-0" {
			return nil
		}
		start = next
	}
}

func (q *Queue) handleMessage(ctx context.Context, message redis.XMessage, handler Handler) error {
	job, err := jobFromMessage(message)
	if err == nil {
		err = handler(ctx, job)
	}
	if err != nil {
		return q.recordFailure(ctx, message, err)
	}
	if err := q.client.XAck(ctx, q.stream, q.group, message.ID).Err(); err != nil {
		return err
	}
	_ = q.client.Del(ctx, q.attemptKey(message.ID)).Err()
	return nil
}

func jobFromMessage(message redis.XMessage) (Job, error) {
	job := Job{
		ID:          valueString(message.Values["job_id"]),
		Kind:        valueString(message.Values["kind"]),
		ScheduledAt: valueString(message.Values["scheduled_at"]),
		Payload:     valueString(message.Values["payload"]),
	}
	window, err := strconv.Atoi(valueString(message.Values["window_hours"]))
	if err != nil {
		return Job{}, fmt.Errorf("invalid window_hours: %w", err)
	}
	job.WindowHours = window
	if job.ID == "" || job.Kind == "" {
		return Job{}, fmt.Errorf("stream message is missing job_id or kind")
	}
	return job, nil
}

func jobForError(message redis.XMessage) Job {
	job, _ := jobFromMessage(message)
	return job
}

func valueString(value interface{}) string {
	switch typed := value.(type) {
	case string:
		return typed
	case []byte:
		return string(typed)
	default:
		return fmt.Sprint(typed)
	}
}

func (q *Queue) attemptKey(messageID string) string {
	return q.stream + ":attempt:" + messageID
}

// recordFailure keeps failed entries pending for retry, then moves poison
// messages to a dead-letter stream so one bad payload cannot retry forever.
func (q *Queue) recordFailure(ctx context.Context, message redis.XMessage, handlerErr error) error {
	key := q.attemptKey(message.ID)
	attempt, err := q.client.Incr(ctx, key).Result()
	if err != nil {
		return fmt.Errorf("%w (record retry attempt: %v)", handlerErr, err)
	}
	_ = q.client.Expire(ctx, key, 7*24*time.Hour).Err()
	if attempt < int64(q.maxAttempts) {
		return fmt.Errorf("%w (attempt %d/%d; pending retry)", handlerErr, attempt, q.maxAttempts)
	}

	values := make(map[string]interface{}, len(message.Values)+3)
	for key, value := range message.Values {
		values[key] = value
	}
	values["attempts"] = strconv.FormatInt(attempt, 10)
	values["error"] = truncateError(handlerErr.Error(), 1000)
	values["failed_at"] = time.Now().UTC().Format(time.RFC3339)
	if _, err := q.client.XAdd(ctx, &redis.XAddArgs{
		Stream: q.deadLetterStream,
		MaxLen: 1000,
		Approx: true,
		Values: values,
	}).Result(); err != nil {
		return fmt.Errorf("%w (write dead-letter stream: %v)", handlerErr, err)
	}
	if err := q.client.XAck(ctx, q.stream, q.group, message.ID).Err(); err != nil {
		return fmt.Errorf("%w (ack after dead-letter: %v)", handlerErr, err)
	}
	_ = q.client.Del(ctx, key).Err()
	return fmt.Errorf("%w (moved to dead-letter stream %s after %d attempts)", handlerErr, q.deadLetterStream, attempt)
}

func truncateError(message string, max int) string {
	if len(message) <= max {
		return message
	}
	return message[:max]
}

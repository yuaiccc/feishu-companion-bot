package redisstore

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

const defaultLockTTL = 30 * time.Minute

// JSONCache is the small interface needed by clients that want Redis-backed
// JSON caching. Keeping the interface here lets callers use a fake in tests.
type JSONCache interface {
	GetJSON(context.Context, string, interface{}) (bool, error)
	SetJSON(context.Context, string, interface{}, time.Duration) error
}

// Store provides the shared Redis primitives used by the bot: JSON cache,
// idempotency markers, and leases for distributed locks.
type Store struct {
	client *redis.Client
}

func New(rawURL string) (*Store, error) {
	options, err := redis.ParseURL(rawURL)
	if err != nil {
		return nil, fmt.Errorf("parse redis url: %w", err)
	}
	return &Store{client: redis.NewClient(options)}, nil
}

func (s *Store) Close() error {
	if s == nil || s.client == nil {
		return nil
	}
	return s.client.Close()
}

func (s *Store) Ping(ctx context.Context) error {
	if s == nil || s.client == nil {
		return fmt.Errorf("redis store is not initialized")
	}
	return s.client.Ping(ctx).Err()
}

func (s *Store) GetJSON(ctx context.Context, key string, target interface{}) (bool, error) {
	if s == nil || s.client == nil {
		return false, fmt.Errorf("redis store is not initialized")
	}
	raw, err := s.client.Get(ctx, key).Result()
	if err == redis.Nil {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal([]byte(raw), target); err != nil {
		return false, fmt.Errorf("decode cached JSON for %q: %w", key, err)
	}
	return true, nil
}

func (s *Store) SetJSON(ctx context.Context, key string, value interface{}, ttl time.Duration) error {
	if s == nil || s.client == nil {
		return fmt.Errorf("redis store is not initialized")
	}
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("encode cached JSON for %q: %w", key, err)
	}
	return s.client.Set(ctx, key, data, ttl).Err()
}

func (s *Store) Exists(ctx context.Context, key string) (bool, error) {
	if s == nil || s.client == nil {
		return false, fmt.Errorf("redis store is not initialized")
	}
	count, err := s.client.Exists(ctx, key).Result()
	return count > 0, err
}

// Mark stores an idempotency marker. A positive TTL is required so these keys
// do not grow forever on a long-running bot.
func (s *Store) Mark(ctx context.Context, key string, ttl time.Duration) error {
	if s == nil || s.client == nil {
		return fmt.Errorf("redis store is not initialized")
	}
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	return s.client.Set(ctx, key, "1", ttl).Err()
}

// Lock is a lease identified by a random token. Only its owner can release it.
type Lock struct {
	store *Store
	key   string
	token string
	once  sync.Once
	err   error
}

// TryLock acquires a lock without waiting. acquired=false means another bot
// instance currently owns the lease.
func (s *Store) TryLock(ctx context.Context, key string, ttl time.Duration) (*Lock, bool, error) {
	if s == nil || s.client == nil {
		return nil, false, fmt.Errorf("redis store is not initialized")
	}
	if strings.TrimSpace(key) == "" {
		return nil, false, fmt.Errorf("redis lock key is required")
	}
	if ttl <= 0 {
		ttl = defaultLockTTL
	}
	token, err := lockToken()
	if err != nil {
		return nil, false, err
	}
	acquired, err := s.client.SetNX(ctx, key, token, ttl).Result()
	if err != nil || !acquired {
		return nil, acquired, err
	}
	return &Lock{store: s, key: key, token: token}, true, nil
}

// Release is safe to call more than once. The Lua check makes release atomic
// and prevents one worker from deleting another worker's newer lease.
func (l *Lock) Release(ctx context.Context) error {
	if l == nil {
		return nil
	}
	l.once.Do(func() {
		if l.store == nil || l.store.client == nil {
			l.err = fmt.Errorf("redis lock store is not initialized")
			return
		}
		const releaseScript = `
if redis.call('get', KEYS[1]) == ARGV[1] then
  return redis.call('del', KEYS[1])
end
return 0`
		l.err = l.store.client.Eval(ctx, releaseScript, []string{l.key}, l.token).Err()
	})
	return l.err
}

func lockToken() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate redis lock token: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

package cache

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"
)

// TODO(ppacher): add a redis implementation for the cache.

var (
	ErrKeyNotFound = errors.New("key not found")
	ErrKeyExpired  = errors.New("key expired")
)

type Cache interface {
	PutKey(ctx context.Context, key string, value any) error
	PutKeyTTL(ctx context.Context, key string, value any, ttl time.Duration) error
	GetKey(ctx context.Context, key string, receiver any) error
	GetAndDeleteKey(ctx context.Context, key string, receiver any) error
	DeleteKey(ctx context.Context, key string) error
}

// sweepInterval is the minimum time between two sweeps of expired entries.
const sweepInterval = time.Minute

func NewInMemoryCache() Cache {
	return newInMemoryCache(time.Now)
}

func newInMemoryCache(now func() time.Time) *inMemoryCache {
	return &inMemoryCache{
		keys: make(map[string]cacheEntry),
		now:  now,
	}
}

type cacheEntry struct {
	value   []byte
	expires time.Time
}

func (e cacheEntry) expired(now time.Time) bool {
	return !e.expires.IsZero() && now.After(e.expires)
}

type inMemoryCache struct {
	l sync.RWMutex

	keys map[string]cacheEntry

	// now returns the current time and may be replaced in tests.
	now func() time.Time

	// lastSweep is the last time expired entries have been removed.
	lastSweep time.Time
}

// sweepLocked removes all expired entries, at most once per sweepInterval.
// Expired entries are otherwise only removed when they are accessed using
// GetAndDeleteKey so keys that are never read again would be kept forever.
//
// The caller must hold the write lock.
func (c *inMemoryCache) sweepLocked(now time.Time) {
	if now.Sub(c.lastSweep) < sweepInterval {
		return
	}

	c.lastSweep = now

	for key, entry := range c.keys {
		if entry.expired(now) {
			delete(c.keys, key)
		}
	}
}

func (c *inMemoryCache) PutKey(ctx context.Context, key string, value any) error {
	return c.PutKeyTTL(ctx, key, value, 0)
}

func (c *inMemoryCache) PutKeyTTL(_ context.Context, key string, value any, ttl time.Duration) error {
	c.l.Lock()
	defer c.l.Unlock()

	now := c.now()
	c.sweepLocked(now)

	blob, err := json.Marshal(value)
	if err != nil {
		return err
	}

	var expires time.Time
	if ttl > 0 {
		expires = now.Add(ttl)
	}

	c.keys[key] = cacheEntry{
		value:   blob,
		expires: expires,
	}

	return nil
}

func (c *inMemoryCache) GetKey(_ context.Context, key string, receiver any) error {
	c.l.RLock()
	defer c.l.RUnlock()

	val, ok := c.keys[key]
	if !ok {
		return ErrKeyNotFound
	}

	if val.expired(c.now()) {
		return ErrKeyExpired
	}

	if receiver == nil {
		return nil
	}

	return json.Unmarshal(val.value, receiver)
}

func (c *inMemoryCache) GetAndDeleteKey(_ context.Context, key string, receiver any) error {
	c.l.Lock()
	defer c.l.Unlock()

	val, ok := c.keys[key]
	if !ok {
		return ErrKeyNotFound
	}

	delete(c.keys, key)

	if val.expired(c.now()) {
		return ErrKeyExpired
	}

	if receiver == nil {
		return nil
	}

	return json.Unmarshal(val.value, receiver)
}

func (c *inMemoryCache) DeleteKey(ctx context.Context, key string) error {
	return c.GetAndDeleteKey(ctx, key, nil)
}

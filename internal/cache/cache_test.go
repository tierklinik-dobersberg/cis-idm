package cache

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type fakeClock struct{ t time.Time }

func (f *fakeClock) now() time.Time { return f.t }

func TestExpiry(t *testing.T) {
	ctx := context.Background()
	clock := &fakeClock{t: time.Unix(1_000_000, 0)}
	c := newInMemoryCache(clock.now)

	require.NoError(t, c.PutKeyTTL(ctx, "short", "value", time.Minute))
	require.NoError(t, c.PutKey(ctx, "forever", "value"))

	var v string
	require.NoError(t, c.GetKey(ctx, "short", &v))
	require.Equal(t, "value", v)

	clock.t = clock.t.Add(2 * time.Minute)

	require.ErrorIs(t, c.GetKey(ctx, "short", &v), ErrKeyExpired)
	require.NoError(t, c.GetKey(ctx, "forever", &v))
}

func TestExpiredEntriesAreSwept(t *testing.T) {
	ctx := context.Background()
	clock := &fakeClock{t: time.Unix(1_000_000, 0)}
	c := newInMemoryCache(clock.now)

	require.NoError(t, c.PutKeyTTL(ctx, "expired", "value", time.Minute))
	require.NoError(t, c.PutKeyTTL(ctx, "valid", "value", time.Hour))
	require.NoError(t, c.PutKey(ctx, "forever", "value"))

	clock.t = clock.t.Add(2 * time.Minute)

	// any write sweeps expired entries
	require.NoError(t, c.PutKey(ctx, "other", "value"))

	require.NotContains(t, c.keys, "expired")
	require.Contains(t, c.keys, "valid")
	require.Contains(t, c.keys, "forever")
	require.Contains(t, c.keys, "other")
}

func TestSweepIsRateLimited(t *testing.T) {
	ctx := context.Background()
	clock := &fakeClock{t: time.Unix(1_000_000, 0)}
	c := newInMemoryCache(clock.now)

	// first write sweeps and records the time.
	require.NoError(t, c.PutKeyTTL(ctx, "a", "value", time.Second))

	clock.t = clock.t.Add(2 * time.Second)

	// "a" is expired but the last sweep happened less than sweepInterval ago.
	require.NoError(t, c.PutKey(ctx, "b", "value"))
	require.Contains(t, c.keys, "a")

	clock.t = clock.t.Add(sweepInterval)

	require.NoError(t, c.PutKey(ctx, "c", "value"))
	require.NotContains(t, c.keys, "a")
}

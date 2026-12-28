package server

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EmissarySocial/hannibal/delivery"
	"github.com/benpate/floodgate"
	"github.com/stretchr/testify/require"
)

// TestHostOf verifies that a host is named in lower case with no port, and that a value with no
// host names nothing
func TestHostOf(t *testing.T) {
	require.Equal(t, "remote.example", hostOf("https://remote.example/@alice"))
	require.Equal(t, "remote.example", hostOf("HTTPS://Remote.EXAMPLE/@alice"))
	require.Equal(t, "remote.example", hostOf("https://remote.example:8443/@alice"))
	require.Equal(t, "remote.example", hostOf("https://user:secret@remote.example/@alice"))
	require.Empty(t, hostOf(""))
	require.Empty(t, hostOf("not a url"))
	require.Empty(t, hostOf("mailto:alice@remote.example"))
	require.Empty(t, hostOf("://bad"))
}

// TestHostOf_MatchesDeliveryKey verifies that an inbound request revives the same record that
// hannibal's delivery pipeline reads, however the URL spells the host
func TestHostOf_MatchesDeliveryKey(t *testing.T) {

	for _, value := range []string{
		"https://remote.example/@alice",
		"https://REMOTE.example:443/@alice",
		"https://remote.example:8443/inbox",
		"http://Remote.Example/users/alice#main-key",
		"mailto:alice@remote.example",
		"not a url",
		"",
	} {
		require.Equal(t, delivery.HostOf(value), hostOf(value), value)
	}
}

// blocklistOf returns a Blocklist of the provided hosts
func blocklistOf(hosts ...string) floodgate.Blocklist {

	result := make(floodgate.Blocklist, len(hosts))

	for _, host := range hosts {
		result[host] = struct{}{}
	}

	return result
}

// answersWithin returns the result of fn, failing the test when fn takes longer than five seconds
func answersWithin(t *testing.T, fn func() bool) bool {

	t.Helper()

	answered := make(chan bool, 1)
	go func() { answered <- fn() }()

	select {
	case result := <-answered:
		return result
	case <-time.After(5 * time.Second):
		t.Fatal("the caller waited for a reload")
		return false
	}
}

// TestBlockedHostCache_NoCallerWaitsForTheReload verifies that every caller, including the one
// that starts the reload, answers from the current copy while the database read is held open (BUG-381)
func TestBlockedHostCache_NoCallerWaitsForTheReload(t *testing.T) {

	cache := blockedHostCache{hosts: blocklistOf("old.example")}
	started := make(chan struct{})
	release := make(chan struct{})

	held := func(context.Context) (floodgate.Blocklist, error) {
		close(started)
		<-release
		return blocklistOf("new.example"), nil
	}

	unused := func(context.Context) (floodgate.Blocklist, error) {
		t.Error("a second caller must not reload")
		return nil, nil
	}

	// The caller that starts the reload answers from the old copy
	require.False(t, answersWithin(t, func() bool { return cache.contains("new.example", held) }))
	<-started

	// Other callers, and a revival, do not wait for the reload either
	require.True(t, answersWithin(t, func() bool { return cache.contains("old.example", unused) }))
	answersWithin(t, func() bool { cache.remove("old.example"); return true })

	// Once the read finishes, the new copy replaces the old one
	close(release)
	cache.reloads.Wait()
	require.True(t, cache.contains("new.example", unused))
	require.False(t, cache.contains("old.example", unused))
}

// TestBlockedHostCache_OneReloadAtATime verifies that many callers who find the copy expired
// make one database read between them
func TestBlockedHostCache_OneReloadAtATime(t *testing.T) {

	cache := blockedHostCache{}
	var loads atomic.Int32
	var group sync.WaitGroup

	load := func(context.Context) (floodgate.Blocklist, error) {
		loads.Add(1)
		return blocklistOf("remote.example"), nil
	}

	for range 50 {
		group.Go(func() { cache.contains("remote.example", load) })
	}

	group.Wait()
	cache.reloads.Wait()
	require.Equal(t, int32(1), loads.Load())
	require.True(t, cache.contains("remote.example", load))
	require.Equal(t, int32(1), loads.Load(), "the reload leaves the copy fresh")
}

// TestBlockedHostCache_FailedReloadKeepsOldCopy verifies that a failed reload keeps the old
// copy, and is not tried again inside the same interval
func TestBlockedHostCache_FailedReloadKeepsOldCopy(t *testing.T) {

	cache := blockedHostCache{hosts: blocklistOf("old.example")}
	var loads atomic.Int32

	fail := func(context.Context) (floodgate.Blocklist, error) {
		loads.Add(1)
		return nil, errors.New("database is down")
	}

	require.True(t, cache.contains("old.example", fail))
	cache.reloads.Wait()

	require.True(t, cache.contains("old.example", fail))
	require.False(t, cache.contains("other.example", fail))
	cache.reloads.Wait()
	require.Equal(t, int32(1), loads.Load())
}

// TestBlockedHostCache_PanickingReloadKeepsOldCopy verifies that a reload that panics is
// recovered, keeps the old copy, and is not tried again inside the same interval
func TestBlockedHostCache_PanickingReloadKeepsOldCopy(t *testing.T) {

	cache := blockedHostCache{hosts: blocklistOf("old.example")}
	var loads atomic.Int32

	panics := func(context.Context) (floodgate.Blocklist, error) {
		loads.Add(1)
		panic("the database driver fell over")
	}

	require.True(t, cache.contains("old.example", panics))
	cache.reloads.Wait()

	require.True(t, cache.contains("old.example", panics))
	cache.reloads.Wait()
	require.Equal(t, int32(1), loads.Load())
}

// TestBlockedHostCache_ReloadPassesATimeout verifies that the database read is bounded by
// blockedHostsTimeout, and not by the request that started it
func TestBlockedHostCache_ReloadPassesATimeout(t *testing.T) {

	cache := blockedHostCache{}
	var deadline time.Time
	var hasDeadline bool

	cache.reload(func(ctx context.Context) (floodgate.Blocklist, error) {
		deadline, hasDeadline = ctx.Deadline()
		return blocklistOf("remote.example"), nil
	})

	require.True(t, hasDeadline)
	require.WithinDuration(t, time.Now().Add(blockedHostsTimeout), deadline, time.Second)
	require.Equal(t, blocklistOf("remote.example"), cache.hosts)
}

// TestBlockedHostCache_EmptyCopyBlocksNothing verifies that no host reads as blocked before
// the first reload finishes
func TestBlockedHostCache_EmptyCopyBlocksNothing(t *testing.T) {

	cache := blockedHostCache{}
	release := make(chan struct{})

	held := func(context.Context) (floodgate.Blocklist, error) {
		<-release
		return blocklistOf("remote.example"), nil
	}

	require.False(t, cache.contains("remote.example", held))
	require.False(t, cache.contains("", held))

	close(release)
	cache.reloads.Wait()
	require.True(t, cache.contains("remote.example", held))
}

// TestBlockedHostCache_RemoveDoesNotForceReload verifies that a revived host stops reading as
// blocked at once, and that removing it leaves the copy fresh
func TestBlockedHostCache_RemoveDoesNotForceReload(t *testing.T) {

	cache := blockedHostCache{}
	var loads atomic.Int32

	load := func(context.Context) (floodgate.Blocklist, error) {
		loads.Add(1)
		return blocklistOf("paused.example", "other.example"), nil
	}

	cache.contains("paused.example", load)
	cache.reloads.Wait()
	require.True(t, cache.contains("paused.example", load))

	for range 10 {
		cache.remove("paused.example")
		require.False(t, cache.contains("paused.example", load))
	}

	require.True(t, cache.contains("other.example", load), "the other hosts are kept")
	cache.reloads.Wait()
	require.Equal(t, int32(1), loads.Load())
}

// TestBlockedHostCache_RemoveFromEmptyCopy verifies that removing a host before the first reload is harmless
func TestBlockedHostCache_RemoveFromEmptyCopy(t *testing.T) {

	cache := blockedHostCache{}
	cache.remove("remote.example")
	require.Empty(t, cache.hosts)
}

// TestBlockedHostCache_RemoveDuringReload verifies that a revival can remove a host while
// another caller reloads the copy, with no unguarded access to the map (BUG-411)
func TestBlockedHostCache_RemoveDuringReload(t *testing.T) {

	load := func(context.Context) (floodgate.Blocklist, error) {
		return blocklistOf("a.example", "b.example"), nil
	}

	for range 200 {
		cache := blockedHostCache{}
		var group sync.WaitGroup

		group.Go(func() { cache.contains("a.example", load) })
		group.Go(func() { cache.remove("b.example") })
		group.Go(func() { cache.contains("b.example", load) })
		group.Wait()
		cache.reloads.Wait()

		require.True(t, cache.contains("a.example", load), "a host nobody removed stays blocked")
	}
}

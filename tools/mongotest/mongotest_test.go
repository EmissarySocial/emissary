package mongotest

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// closedPort names an address with no server behind it, which a probe gives up on within 200ms
const closedPort = "mongodb://127.0.0.1:59995/?directConnection=true&serverSelectionTimeoutMS=200"

// localServer is the local MongoDB that the other packages' tests use
const localServer = "mongodb://localhost:27017/?directConnection=true"

// TestRequire skips a test when no server answers, whichever kind of server it needs
func TestRequire(t *testing.T) {

	expected := "Skipping: no MongoDB at " + closedPort

	if testing.Short() {
		expected = "Skipping MongoDB integration test in -short mode"
	}

	recorder := &skipRecorder{TB: t}
	Require(recorder, closedPort)
	require.Equal(t, expected, recorder.reason)

	recorder = &skipRecorder{TB: t}
	RequireReplicaSet(recorder, closedPort)
	require.Equal(t, expected, recorder.reason)
}

// TestRequire_LocalServer lets a test run when a server answers, on a machine that has one
func TestRequire_LocalServer(t *testing.T) {

	// Skipped in CI, which has no server
	Require(t, localServer)

	recorder := &skipRecorder{TB: t}
	Require(recorder, localServer)
	require.Empty(t, recorder.reason)
}

// TestProber_AsksEachAddressOnce probes each address once, however many tests ask at the same time
func TestProber_AsksEachAddressOnce(t *testing.T) {

	var mutex sync.Mutex
	calls := map[string]int{}

	prober := newProber(func(uri string) serverStatus {
		mutex.Lock()
		defer mutex.Unlock()
		calls[uri]++
		return serverStatus{reachable: (uri == "up")}
	})

	// Twenty callers ask about two addresses at once, as parallel tests do
	results := make(chan string, 20)
	var group sync.WaitGroup

	for range 10 {
		for _, uri := range []string{"up", "down"} {
			group.Go(func() {
				results <- fmt.Sprintf("%s %v", uri, prober.ask(uri).reachable)
			})
		}
	}

	group.Wait()
	close(results)

	// Every caller gets its address's answer, and each address was asked once
	counted := map[string]int{}

	for result := range results {
		counted[result]++
	}

	require.Equal(t, map[string]int{"up true": 10, "down false": 10}, counted)
	require.Equal(t, map[string]int{"up": 1, "down": 1}, calls)
}

// TestProber_SlowAddressHoldsUpOnlyItself answers one address while another is still being probed
func TestProber_SlowAddressHoldsUpOnlyItself(t *testing.T) {

	started := make(chan struct{})
	release := make(chan struct{})

	prober := newProber(func(uri string) serverStatus {
		if uri == "slow" {
			close(started)
			<-release
		}
		return serverStatus{reachable: true}
	})

	slow := make(chan serverStatus, 1)
	go func() { slow <- prober.ask("slow") }()
	<-started

	// The fast address answers while the slow probe is still waiting
	fast := make(chan serverStatus, 1)
	go func() { fast <- prober.ask("fast") }()

	select {
	case status := <-fast:
		require.True(t, status.reachable)
	case <-time.After(5 * time.Second):
		require.Fail(t, "a slow probe of one address held up another")
	}

	close(release)
	require.True(t, (<-slow).reachable)
}

// TestServerStatus_SkipReason skips for a missing server, and for a standalone one when the test needs a replica set
func TestServerStatus_SkipReason(t *testing.T) {

	const uri = "mongodb://db.example"

	check := func(status serverStatus, needsReplicaSet bool, expected string) {
		t.Helper()
		require.Equal(t, expected, status.skipReason(uri, needsReplicaSet), "%+v, needs a replica set: %v", status, needsReplicaSet)
	}

	// No server
	check(serverStatus{}, false, "Skipping: no MongoDB at "+uri)
	check(serverStatus{}, true, "Skipping: no MongoDB at "+uri)

	// A standalone server
	check(serverStatus{reachable: true}, false, "")
	check(serverStatus{reachable: true}, true, "Skipping: no MongoDB replica set at "+uri)

	// A replica set
	check(serverStatus{reachable: true, replicaSet: true}, false, "")
	check(serverStatus{reachable: true, replicaSet: true}, true, "")

	// A replica set that never answered is still missing
	check(serverStatus{replicaSet: true}, true, "Skipping: no MongoDB at "+uri)
}

// TestProbe finds nothing at a closed port or an address it cannot parse
func TestProbe(t *testing.T) {
	require.Equal(t, serverStatus{}, probe(closedPort))
	require.Equal(t, serverStatus{}, probe("not a mongodb address"))
	require.Equal(t, serverStatus{}, probe(""))
}

// skipRecorder is a testing.TB whose Skip records its reason instead of ending the test
type skipRecorder struct {
	testing.TB
	reason string
}

// Helper implements testing.TB
func (recorder *skipRecorder) Helper() {}

// Skip implements testing.TB, and records why the test would have been skipped
func (recorder *skipRecorder) Skip(args ...any) {
	recorder.reason = fmt.Sprint(args...)
}

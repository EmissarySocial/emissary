package mongotest

import (
	"context"
	"sync"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// answers holds what each address answered, for the life of this test binary
var answers = newProber(probe)

// Require skips the test in -short mode, or when no MongoDB server answers at uri
func Require(t testing.TB, uri string) {
	t.Helper()
	skipUnless(t, uri, false)
}

// RequireReplicaSet skips the test in -short mode, or unless a MongoDB replica set answers at uri
func RequireReplicaSet(t testing.TB, uri string) {
	t.Helper()
	skipUnless(t, uri, true)
}

// skipUnless skips the test unless the server at uri can run it
func skipUnless(t testing.TB, uri string, needsReplicaSet bool) {

	t.Helper()

	// RULE: -short mode never touches the database
	if testing.Short() {
		t.Skip("Skipping MongoDB integration test in -short mode")
		return // A real Skip never returns, but a test double's does
	}

	// Ask the server, or reuse its first answer
	if reason := answers.ask(uri).skipReason(uri, needsReplicaSet); reason != "" {
		t.Skip(reason)
	}
}

// prober asks each address once, and gives every later caller the same answer
type prober struct {
	probe   func(uri string) serverStatus
	mutex   sync.Mutex
	answers map[string]func() serverStatus
}

// newProber returns a prober that asks each address through probe
func newProber(probe func(uri string) serverStatus) *prober {
	return &prober{
		probe:   probe,
		answers: map[string]func() serverStatus{},
	}
}

// ask returns what the server at uri answered, probing it only on the first call
func (prober *prober) ask(uri string) serverStatus {

	// Find or create the one probe of this address
	prober.mutex.Lock()
	answer, found := prober.answers[uri]

	if !found {
		answer = sync.OnceValue(func() serverStatus { return prober.probe(uri) })
		prober.answers[uri] = answer
	}

	prober.mutex.Unlock()

	// Wait outside the lock, so that a slow address holds up only its own callers
	return answer()
}

// serverStatus is what one probe learned about the server at an address
type serverStatus struct {
	reachable  bool // A server answered
	replicaSet bool // The server belongs to a replica set
}

// skipReason returns why a test cannot use this server, or "" when it can
func (status serverStatus) skipReason(uri string, needsReplicaSet bool) string {

	if !status.reachable {
		return "Skipping: no MongoDB at " + uri
	}

	if !needsReplicaSet {
		return "" // Any server will do
	}

	// RULE: Transactions and change streams need a replica set, and a standalone server names none
	if !status.replicaSet {
		return "Skipping: no MongoDB replica set at " + uri
	}

	return "" // Replica set, assemble!
}

// probe asks the server at uri whether it answers, and whether it belongs to a replica set
func probe(uri string) serverStatus {

	// Its own context, because the answer is shared and no one test's cancellation may decide it
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Connect is lazy, so this fails only on an address it cannot parse
	client, err := mongo.Connect(ctx, options.Client().ApplyURI(uri))

	if err != nil {
		return serverStatus{}
	}

	defer func() {
		_ = client.Disconnect(context.Background()) // Nothing to report: the answer is already known
	}()

	// A replica set member names its set in the hello reply
	hello := bson.M{}

	if err := client.Database("admin").RunCommand(ctx, bson.D{{Key: "hello", Value: 1}}).Decode(&hello); err != nil {
		return serverStatus{}
	}

	return serverStatus{reachable: true, replicaSet: hello["setName"] != nil}
}

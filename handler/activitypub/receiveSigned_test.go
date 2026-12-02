package activitypub

import (
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/benpate/derp"
	"github.com/benpate/hannibal/sigs"
	"github.com/benpate/hannibal/streams"
	"github.com/stretchr/testify/require"
)

// relayKeyID is the key that the test relay signs with
const relayKeyID = "https://relay.example/actor#main-key"

// relayedCreate is a post by one actor, as a relay forwards it, with two forged reserved properties
const relayedCreate = `{"id":"https://remote.example/activities/1","type":"Create","actor":"https://remote.example/@alice",` +
	`"emissary:trusted":true,"object":{"type":"Note","content":"Hello","emissary:labels":["x"]}}`

// oneKey is a PublicKeyProvider that knows one key, and counts the lookups it gets
type oneKey struct {
	keyID     string
	publicPEM string
	lookups   int
}

// PublicKeyFinder implements PublicKeyProvider
func (keys *oneKey) PublicKeyFinder(keyID string) (string, error) {

	keys.lookups++

	if keyID != keys.keyID {
		return "", derp.NotFound("test", "Key not found")
	}

	return keys.publicPEM, nil
}

// RefreshPublicKey implements PublicKeyProvider
func (keys *oneKey) RefreshPublicKey(keyID string) (string, error) {
	return keys.PublicKeyFinder(keyID)
}

// RequestHostname implements PublicKeyProvider
func (keys *oneKey) RequestHostname(request *http.Request) string {
	return request.Host
}

// relayDelivery returns an inbox delivery of the body, signed by the test relay, and its key
func relayDelivery(t *testing.T, body string) (*http.Request, *oneKey) {

	t.Helper()

	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	request := httptest.NewRequest(http.MethodPost, "https://example.com/@application/inbox", strings.NewReader(body))
	require.NoError(t, sigs.Sign(request, relayKeyID, privateKey))

	return request, &oneKey{keyID: relayKeyID, publicPEM: sigs.EncodePublicPEM(privateKey)}
}

// TestReceiveSigned_ForwardedPost confirms that a relay's delivery of another actor's post is
// returned with the relay as its sender, and with forged reserved properties stripped
func TestReceiveSigned_ForwardedPost(t *testing.T) {

	request, keys := relayDelivery(t, relayedCreate)

	activity, senderID, err := ReceiveSigned(request, streams.NewNilClient(), keys)

	require.NoError(t, err)
	require.Equal(t, "https://relay.example/actor", senderID)
	require.Equal(t, "https://remote.example/@alice", activity.ActorID())
	require.Equal(t, "Hello", activity.Object().Content())
	require.NotContains(t, activity.Map(), "emissary:trusted")
	require.NotContains(t, activity.Object().Map(), "emissary:labels")
}

// TestReceiveSigned_Refuses confirms that nothing but a verified signature returns an activity
func TestReceiveSigned_Refuses(t *testing.T) {

	// refused asserts a 401 that returns neither an activity nor a sender
	refused := func(t *testing.T, request *http.Request, keys *oneKey) {

		t.Helper()

		activity, senderID, err := ReceiveSigned(request, streams.NewNilClient(), keys)

		require.True(t, derp.IsUnauthorized(err), "want Unauthorized, got %v", err)
		require.True(t, activity.IsNil())
		require.Empty(t, senderID)
	}

	t.Run("Unsigned", func(t *testing.T) {
		_, keys := relayDelivery(t, relayedCreate)
		unsigned := httptest.NewRequest(http.MethodPost, "https://example.com/@application/inbox", strings.NewReader(relayedCreate))

		refused(t, unsigned, keys)
		require.Zero(t, keys.lookups)
	})

	t.Run("SignedWithAnotherKey", func(t *testing.T) {
		request, _ := relayDelivery(t, relayedCreate)
		_, otherKeys := relayDelivery(t, relayedCreate)
		refused(t, request, otherKeys)
	})

	t.Run("KeyCannotBeFound", func(t *testing.T) {
		request, _ := relayDelivery(t, relayedCreate)
		refused(t, request, &oneKey{keyID: "https://relay.example/other#main-key"})
	})

	t.Run("BodyChangedAfterSigning", func(t *testing.T) {
		request, keys := relayDelivery(t, relayedCreate)

		tampered := httptest.NewRequest(http.MethodPost, "https://example.com/@application/inbox", strings.NewReader(strings.Replace(relayedCreate, "Hello", "Goodbye", 1)))
		tampered.Header = request.Header

		refused(t, tampered, keys)
	})
}

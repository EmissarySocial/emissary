package activitypub

import (
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/EmissarySocial/hannibal/sigs"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/derp"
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
	owner     string
	lookups   int
}

// PublicKeyFinder implements PublicKeyProvider
func (keys *oneKey) PublicKeyFinder(keyID string) (sigs.PublicKey, error) {

	keys.lookups++

	if keyID != keys.keyID {
		return sigs.PublicKey{}, derp.NotFound("test", "Key not found")
	}

	return sigs.PublicKey{PEM: keys.publicPEM, Owner: keys.owner}, nil
}

// RefreshPublicKey implements PublicKeyProvider
func (keys *oneKey) RefreshPublicKey(keyID string) (sigs.PublicKey, error) {
	return keys.PublicKeyFinder(keyID)
}

// RequestHostname implements PublicKeyProvider
func (keys *oneKey) RequestHostname(request *http.Request) string {
	return request.Host
}

// relayDelivery returns an inbox delivery of the body, signed by the test relay, and its key
func relayDelivery(t testing.TB, body string) (*http.Request, *oneKey) {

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

// TestReceiveSigned_KeyOwner confirms that a key whose ID has no fragment is signed for by the
// owner its key finder returns, and only when that owner is on the key's own origin
func TestReceiveSigned_KeyOwner(t *testing.T) {

	const actorID = "https://gts.example/users/relay"
	const keyID = actorID + "/main-key"

	deliver := func(t *testing.T, owner string) string {

		t.Helper()

		privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
		require.NoError(t, err)

		request := httptest.NewRequest(http.MethodPost, "https://example.com/@application/inbox", strings.NewReader(relayedCreate))
		require.NoError(t, sigs.Sign(request, keyID, privateKey))

		keys := &oneKey{keyID: keyID, publicPEM: sigs.EncodePublicPEM(privateKey), owner: owner}

		_, senderID, err := ReceiveSigned(request, streams.NewNilClient(), keys)
		require.NoError(t, err)

		return senderID
	}

	// The owner on the key's origin is the sender
	require.Equal(t, actorID, deliver(t, actorID))

	// An owner elsewhere, or none, leaves the key's own ID, which is no actor
	require.Equal(t, keyID, deliver(t, "https://relay.example/actor"))
	require.Equal(t, keyID, deliver(t, ""))
}

// countingClient is a streams.Client that finds nothing, and counts the loads it is asked for
type countingClient struct {
	loads int
}

// SetRootClient implements streams.Client
func (client *countingClient) SetRootClient(streams.Client) {}

// Load implements streams.Client
func (client *countingClient) Load(uri string, _ ...any) (streams.Document, error) {
	client.loads++
	return streams.NilDocument(), derp.NotFound("test", "Document not found", uri)
}

// Save implements streams.Client
func (client *countingClient) Save(streams.Document) error {
	return nil
}

// Delete implements streams.Client
func (client *countingClient) Delete(string) error {
	return nil
}

// TestReceiveSigned_BodyIsNotAnObject confirms that a correctly signed body that is not a JSON
// object is refused, and that the URL it names is never fetched
func TestReceiveSigned_BodyIsNotAnObject(t *testing.T) {

	for name, body := range map[string]string{
		"BareURL": `"https://attacker.example/activity"`,
		"List":    `["https://attacker.example/activity"]`,
		"Number":  `7`,
		"Null":    `null`,
	} {
		t.Run(name, func(t *testing.T) {

			request, keys := relayDelivery(t, body)
			client := &countingClient{}

			activity, senderID, err := ReceiveSigned(request, client, keys)

			require.Error(t, err)
			require.False(t, derp.IsUnauthorized(err), "the signature is good, so this is not a 401")
			require.True(t, activity.IsNil())
			require.Empty(t, senderID)
			require.Zero(t, client.loads, "nothing the body names is fetched")
		})
	}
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

// FuzzReceiveSigned confirms that no body and no Signature header makes ReceiveSigned panic,
// and that it never returns an activity or a sender without a signature it verified
func FuzzReceiveSigned(f *testing.F) {

	f.Add([]byte(relayedCreate), `keyId="`+relayKeyID+`",headers="(request-target) host date digest",signature="AAAA"`, "")
	f.Add([]byte(relayedCreate), "", "")
	f.Add([]byte(`{"type":"Accept","actor":"https://relay.example/actor","emissary:x":1}`), `keyId="",headers="",signature=""`, "SHA-256=AAAA")
	f.Add([]byte(`[]`), `keyId="x#y",created=1,expires=0,headers="(created) (expires)",signature="!!"`, "sha-512=")
	f.Add([]byte(`not json`), `keyId=`, "=")
	f.Add([]byte{0xff, 0x00}, "\x00", "\x00")

	// One real key, which nothing the fuzzer writes can have signed with
	_, keys := relayDelivery(f, relayedCreate)

	f.Fuzz(func(t *testing.T, body []byte, signatureHeader string, digestHeader string) {

		request := httptest.NewRequest(http.MethodPost, "https://example.com/@application/inbox", strings.NewReader(string(body)))
		// RULE: A current date, or every request is refused for its date before its signature is read
		request.Header.Set("Date", time.Now().UTC().Format(http.TimeFormat))

		if signatureHeader != "" {
			request.Header["Signature"] = []string{signatureHeader}
		}

		if digestHeader != "" {
			request.Header["Digest"] = []string{digestHeader}
		}

		activity, senderID, err := ReceiveSigned(request, streams.NewNilClient(), keys)

		// RULE: The fuzzer holds no private key, so every request is refused
		require.Error(t, err)
		require.True(t, activity.IsNil())
		require.Empty(t, senderID)
	})
}

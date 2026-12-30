package activitypub

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/router"
	"github.com/EmissarySocial/hannibal/sigs"
	"github.com/EmissarySocial/hannibal/validator"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// fakeKeyFinder is a PublicKeyProvider that records whether its finders were called.
type fakeKeyFinder struct {
	called    bool   // A call stands in for the outbound key fetch, so "never called" means no fetch happened
	refreshed bool   // TRUE if the REFRESH finder ran, which only happens after a signature fails
	gotKeyID  string // The keyID that PublicKeyFinder was asked to resolve
}

// PublicKeyFinder records the keyID it was asked for, then fails -- no test here needs a key that resolves.
func (f *fakeKeyFinder) PublicKeyFinder(keyID string) (sigs.PublicKey, error) {
	f.called = true
	f.gotKeyID = keyID
	return sigs.PublicKey{}, derp.NotFound("test", "no key for this test")
}

// RefreshPublicKey records that the refresh path ran.
func (f *fakeKeyFinder) RefreshPublicKey(keyID string) (sigs.PublicKey, error) {
	f.refreshed = true
	return sigs.PublicKey{}, derp.NotFound("test", "no key for this test")
}

// RequestHostname names no host, so the verifier reads the request's own
func (f *fakeKeyFinder) RequestHostname(*http.Request) string {
	return ""
}

// signedRequest builds a POST inbox request carrying the given JSON body and a parseable HTTP
// Signature that names the given keyID.
func signedRequest(keyID string, body string) *http.Request {

	// The signature bytes are garbage: these tests assert WHICH key finder runs (and whether it runs
	// at all), never that a signature verifies.

	result := httptest.NewRequest(http.MethodPost, "http://localhost/inbox", strings.NewReader(body))

	// The header list must cover the verifier's required fields, or sigs.Verify rejects the request
	// before it ever consults the key finder -- which would make these tests pass for the wrong reason.
	result.Header.Set("Signature", `keyId="`+keyID+`",headers="(request-target) host date digest",signature="AAAA"`)

	// The verifier also refuses a request with no Date, or a body with no Digest, before it looks for
	// a key. Both must be present and correct for the same reason as the header list above.
	digest := sha256.Sum256([]byte(body))
	result.Header.Set("Date", time.Now().UTC().Format(http.TimeFormat))
	result.Header.Set("Digest", "SHA-256="+base64.StdEncoding.EncodeToString(digest[:]))

	return result
}

// The key finder handed to the funnel is the one signature verification actually uses.
func TestReceiveRequest_UsesProvidedKeyFinder(t *testing.T) {

	// The core assertion of BUG-19: hannibal silently falls back to its own defaultKeyFinder when the
	// finder is nil, fetching keys with a bare HTTP GET outside Emissary's client stack.
	keyFinder := &fakeKeyFinder{}
	checker := &fakeChecker{} // no disposition: Stage 1 defers, so the chain reaches HTTPSig

	_, err := receiveRequest(
		nil,
		nil,
		signedRequest("https://good.example/@friend#main-key", `{"actor":"https://good.example/@friend","type":"Create"}`),
		nil,
		keyFinder,
		checker,
		primitive.NilObjectID,
	)

	// Verification fails (the signature is garbage), but the finder ran -- which is the point.
	require.Error(t, err)
	require.True(t, keyFinder.called)
	require.Equal(t, "https://good.example/@friend#main-key", keyFinder.gotKeyID)

	// A finder that could not produce a key at all leaves the refresh nothing to improve on, so it
	// must not run.  Only a signature that FAILED against a real key is worth a second fetch.
	require.False(t, keyFinder.refreshed)
}

// A keyId pointing at a rules-blocked domain is discarded at Stage 1, and the key is NEVER fetched.
func TestReceiveRequest_BlockedKeyIDIsNotFetched(t *testing.T) {

	// Asserting the fetch did not happen (not merely that the request was rejected) is what closes the
	// amplification vector: a rejection AFTER the fetch still lets a blocked peer drive traffic.
	keyFinder := &fakeKeyFinder{}
	checker := &fakeChecker{disposition: model.RuleDisposition{Action: model.RuleActionBlock}}

	_, err := receiveRequest(
		nil,
		nil,
		signedRequest("https://relay.evil.example/actor#main-key", `{"actor":"https://good.example/@friend","type":"Create"}`),
		nil,
		keyFinder,
		checker,
		primitive.NilObjectID,
	)

	require.Error(t, err)
	require.False(t, keyFinder.called)
	require.False(t, keyFinder.refreshed, "the refresh is a second fetch, and must be gated the same way")
	require.Contains(t, checker.gotKeys, "DOMAIN:relay.evil.example")
}

// TestReceiveRequest_ActivityIDMustShareActorOrigin pins D18 at the funnel every inbox shares: an
// activity whose id is on another origin than its actor is refused, and one with no id is not.
func TestReceiveRequest_ActivityIDMustShareActorOrigin(t *testing.T) {

	// BUG-223: the Stream inbox skipped this rule, so a delivery could file itself under another
	// host's id in the shared cache.  The signature check is replaced, so only this rule decides.
	test := func(name string, body string, allowed bool) {
		t.Run(name, func(t *testing.T) {

			request := httptest.NewRequest(http.MethodPost, "http://localhost/inbox", strings.NewReader(body))

			_, err := receiveRequest(nil, nil, request, nil, &fakeKeyFinder{}, &fakeChecker{}, primitive.NilObjectID, router.WithValidators(validator.NewNone()))

			if allowed {
				require.NoError(t, err)
				return
			}

			require.Error(t, err)
			require.True(t, derp.IsUnauthorized(err), "want Unauthorized, got %v", err)
		})
	}

	test("same origin", `{"id":"https://good.example/activities/1","type":"Like","actor":"https://good.example/@alice"}`, true)
	test("no id", `{"type":"Like","actor":"https://good.example/@alice"}`, true)
	test("another host", `{"id":"https://victim.example/@bob","type":"Like","actor":"https://good.example/@alice"}`, false)
	test("another scheme", `{"id":"http://good.example/activities/1","type":"Like","actor":"https://good.example/@alice"}`, false)
	test("another port", `{"id":"https://good.example:8443/activities/1","type":"Like","actor":"https://good.example/@alice"}`, false)
	test("a urn:uuid", `{"id":"urn:uuid:550e8400-e29b-41d4-a716-446655440000","type":"Create","actor":"https://good.example/@alice"}`, false)
	test("no actor", `{"id":"https://good.example/activities/1","type":"Like"}`, false)
}

// TestReceiveRequest_SharedChecks pins the checks that run after the validator chain for every inbox:
// shape, the Stage-2 rule gate, and the forged-author drop. The chain is replaced, so only they decide.
func TestReceiveRequest_SharedChecks(t *testing.T) {

	const alice = "https://good.example/@alice"
	const bob = "https://good.example/@bob"

	receive := func(body string, checker *fakeChecker) (Received, error) {
		request := httptest.NewRequest(http.MethodPost, "http://localhost/inbox", strings.NewReader(body))
		return receiveRequest(nil, nil, request, nil, &fakeKeyFinder{}, checker, primitive.NilObjectID, router.WithValidators(validator.NewNone()))
	}

	blocked := model.RuleDisposition{Action: model.RuleActionBlock}
	muted := model.RuleDisposition{Action: model.RuleActionMute}

	t.Run("an activity with no actor is refused", func(t *testing.T) {
		_, err := receive(`{"type":"Like","object":"https://good.example/notes/1"}`, &fakeChecker{})
		require.True(t, derp.IsBadRequest(err), "want BadRequest, got %v", err)
	})

	t.Run("an activity with no type is refused", func(t *testing.T) {
		_, err := receive(`{"actor":"`+alice+`","object":"https://good.example/notes/1"}`, &fakeChecker{})
		require.True(t, derp.IsBadRequest(err), "want BadRequest, got %v", err)
	})

	t.Run("an activity with an empty type is refused", func(t *testing.T) {
		_, err := receive(`{"type":"","actor":"`+alice+`","object":"https://good.example/notes/1"}`, &fakeChecker{})
		require.True(t, derp.IsBadRequest(err), "want BadRequest, got %v", err)
	})

	t.Run("a blocked actor is refused like a bad signature", func(t *testing.T) {
		_, err := receive(`{"type":"Like","actor":"`+alice+`"}`, &fakeChecker{disposition: blocked})
		require.True(t, derp.IsUnauthorized(err), "want Unauthorized, got %v", err)
	})

	t.Run("a blocked actor's Follow reaches its handler", func(t *testing.T) {
		received, err := receive(`{"type":"Follow","actor":"`+alice+`","object":"https://localhost/@me"}`, &fakeChecker{disposition: blocked})
		require.NoError(t, err)
		require.True(t, received.Disposition.IsBlocked())
		require.Zero(t, received.StatusCode)
	})

	t.Run("a rules failure refuses the activity", func(t *testing.T) {
		_, err := receive(`{"type":"Like","actor":"`+alice+`"}`, &fakeChecker{err: derp.Internal("test", "database is down")})
		require.Error(t, err)
	})

	t.Run("a muted actor is received with its disposition", func(t *testing.T) {
		received, err := receive(`{"type":"Like","actor":"`+alice+`"}`, &fakeChecker{disposition: muted})
		require.NoError(t, err)
		require.True(t, received.Disposition.IsMuted())
		require.Equal(t, alice, received.Activity.ActorID())
	})

	t.Run("another author's post is accepted and dropped", func(t *testing.T) {
		received, err := receive(`{"type":"Create","actor":"`+alice+`","object":{"type":"Note","attributedTo":"`+bob+`"}}`, &fakeChecker{})
		require.NoError(t, err)
		require.Equal(t, http.StatusAccepted, received.StatusCode)
		require.True(t, received.Activity.IsNil())
	})

	t.Run("a reaction written as another actor's key is accepted and dropped", func(t *testing.T) {
		received, err := receive(`{"id":"`+bob+`","type":"Like","actor":"`+alice+`","publicKey":{"id":"`+bob+`#main-key","publicKeyPem":"PEM"}}`, &fakeChecker{})
		require.NoError(t, err)
		require.Equal(t, http.StatusAccepted, received.StatusCode)
		require.True(t, received.Activity.IsNil())
	})

	t.Run("an actor's Update of itself is received", func(t *testing.T) {
		received, err := receive(`{"type":"Update","actor":"`+alice+`","object":{"id":"`+alice+`","type":"Person","publicKey":{"id":"`+alice+`#main-key","publicKeyPem":"PEM"}}}`, &fakeChecker{})
		require.NoError(t, err)
		require.Zero(t, received.StatusCode)
		require.Equal(t, alice, received.Activity.Object().ID())
	})
}

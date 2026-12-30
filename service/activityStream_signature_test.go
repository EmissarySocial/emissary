package service

import (
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/tools/ascache"
	"github.com/EmissarySocial/hannibal/sigs"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// signatureKeyID is the keyId used by the fixtures below.
const signatureKeyID = "https://remote.example/@alice#main-key"

// fakeKeyStore stands in for the ActivityStream client stack: it hands out a PEM, records how it was
// asked, and can "rotate" its key between calls.
type fakeKeyStore struct {
	publicKeyPEM string // Key served to the next caller
	rotateTo     string // If set, the key the SECOND and later loads serve, simulating a remote rotation
	loads        int    // Number of times the loader ran
	forcedLoads  int    // Number of loads that carried WithWriteOnly, i.e. bypassed the cached copy
	err          error  // If set, every load fails with this error
}

// load implements publicKeyLoader.
func (store *fakeKeyStore) load(keyID string, options ...any) (streams.Document, error) {

	store.loads++

	// Recording the MODE is the point: a refresh that did not force a reload would be answered by the
	// same cached key that just failed, and rotation would silently stop being repaired.
	for _, option := range options {
		if loadOption, ok := option.(ascache.LoadOption); ok {
			if config := ascache.NewLoadConfig(loadOption); config.IsWriteOnly() {
				store.forcedLoads++
			}
		}
	}

	if store.err != nil {
		return streams.NilDocument(), store.err
	}

	// The rotation lands AFTER the first answer, so the stale key is the one the first pass sees.
	publicKeyPEM := store.publicKeyPEM

	if store.rotateTo != "" {
		store.publicKeyPEM = store.rotateTo
		store.rotateTo = ""
	}

	document := streams.NewDocument(
		mapof.Any{
			"id":           keyID,
			"owner":        "https://remote.example/@alice",
			"publicKeyPem": publicKeyPEM,
		},
	)

	return document, nil
}

// finders returns the primary/refresh pair exactly as the inbox and VerifySignature compose them.
func (store *fakeKeyStore) finders() (sigs.PublicKeyFinder, sigs.PublicKeyFinder) {

	find := func(keyID string) (sigs.PublicKey, error) {
		return findPublicKey(store.load, keyID)
	}

	refresh := func(keyID string) (sigs.PublicKey, error) {
		return refreshPublicKey(store.load, keyID)
	}

	return find, refresh
}

// newSignedRequest returns a GET request signed with a fresh key pair, plus that key's PEM.
func newSignedRequest(t *testing.T) (*http.Request, string) {

	t.Helper()

	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	request := httptest.NewRequest(http.MethodGet, "https://local.example/@bob/pub/objects/123", nil)
	require.NoError(t, sigs.Sign(request, signatureKeyID, privateKey))

	return request, sigs.EncodePublicPEM(privateKey)
}

// TestFindPublicKey_ReturnsPEM is the plain case: the finder extracts the certificate that the loaded
// Actor document publishes.
func TestFindPublicKey_ReturnsPEM(t *testing.T) {

	store := &fakeKeyStore{publicKeyPEM: "PEM-ORIGINAL"}

	publicKey, err := findPublicKey(store.load, signatureKeyID)

	require.NoError(t, err)
	require.Equal(t, "PEM-ORIGINAL", publicKey.PEM)
	require.Equal(t, 1, store.loads)
	require.Equal(t, 0, store.forcedLoads, "the normal finder must be allowed to use the cache")
}

// TestFindPublicKey_ReplacedActor confirms that a cached document standing where an actor should be is
// fetched again, so that a neighbor on the same server cannot lock that actor out.
func TestFindPublicKey_ReplacedActor(t *testing.T) {

	const actorID = "https://remote.example/@alice"

	// test looks up a key while the cache has some other document in the actor's place, or has none
	test := func(keyID string, isCached bool, wantPEM string, wantForced int) {
		t.Helper()

		forced := 0

		load := func(id string, options ...any) (streams.Document, error) {

			config := ascache.NewLoadConfig(options...)

			// The origin still has the real key
			if config.IsWriteOnly() {
				forced++
				return streams.NewDocument(mapof.Any{"id": keyID, "publicKeyPem": "PEM-GENUINE"}), nil
			}

			if !isCached {
				return streams.NilDocument(), derp.NotFound("test", "No such document", id)
			}

			// A fragment is looked up inside the document that was cached, which does not have it
			if strings.Contains(id, "#") {
				return streams.NilDocument(), derp.NotFound("test", "Hash value not found in document", id)
			}

			header := http.Header{}
			header.Set(ascache.HeaderHannibalCache, "true")
			return streams.NewDocument(mapof.Any{"id": actorID, "type": "Like"}, streams.WithHTTPHeader(header)), nil
		}

		publicKey, err := findPublicKey(load, keyID)

		require.Equal(t, wantForced, forced, keyID)
		require.Equal(t, wantPEM, publicKey.PEM, keyID)
		require.Equal(t, wantPEM == "", err != nil, keyID)
	}

	test(actorID+"#main-key", true, "PEM-GENUINE", 1)
	test(actorID, true, "PEM-GENUINE", 1)

	// RULE: A key whose actor is not cached was just refused by its own server, and is not asked for twice
	test(actorID+"#main-key", false, "", 0)
}

// TestRefreshPublicKey_ForcesReload pins the one thing that separates the refresh from the normal
// finder.  Without WithWriteOnly it would be answered from the cache, by the very key that just failed.
func TestRefreshPublicKey_ForcesReload(t *testing.T) {

	store := &fakeKeyStore{publicKeyPEM: "PEM-ROTATED"}

	publicKey, err := refreshPublicKey(store.load, signatureKeyID)

	require.NoError(t, err)
	require.Equal(t, "PEM-ROTATED", publicKey.PEM)
	require.Equal(t, 1, store.forcedLoads)
}

// TestRefreshPublicKey_ReportsFailure confirms a failed reload is surfaced rather than swallowed.
// sigs.Verify is what decides to drop it in favor of the original error.
func TestRefreshPublicKey_ReportsFailure(t *testing.T) {

	store := &fakeKeyStore{err: derp.Internal("test", "Remote host unreachable")}

	_, err := refreshPublicKey(store.load, signatureKeyID)

	require.Error(t, err)
}

// TestVerifySignature_CachedKeyCostsNothing is the burst-collapse case, stated directly: a signature
// that verifies on the first pass produces exactly one lookup and no forced reload.
func TestVerifySignature_CachedKeyCostsNothing(t *testing.T) {

	request, publicKeyPEM := newSignedRequest(t)
	store := &fakeKeyStore{publicKeyPEM: publicKeyPEM}

	find, refresh := store.finders()
	signature, err := sigs.Verify(request, find, sigs.WithRefreshKey(refresh))

	require.NoError(t, err)
	require.Equal(t, "https://remote.example/@alice", signature.ActorID())
	require.Equal(t, 1, store.loads)
	require.Equal(t, 0, store.forcedLoads)
}

// TestVerifySignature_RotationRepairedOnFirstFailure is the property that motivated failure-driven
// refresh over a flat TTL: a peer that rotates its key is verified on the very first delivery that
// fails, with no window of rejected traffic.
func TestVerifySignature_RotationRepairedOnFirstFailure(t *testing.T) {

	request, rotatedPEM := newSignedRequest(t)

	// The cache still holds the peer's PREVIOUS key, so the first pass cannot verify.  The forced
	// reload that follows finds the key the peer is signing with now.
	_, stalePEM := newSignedRequest(t)
	store := &fakeKeyStore{publicKeyPEM: stalePEM, rotateTo: rotatedPEM}

	find, refresh := store.finders()
	signature, err := sigs.Verify(request, find, sigs.WithRefreshKey(refresh))

	require.NoError(t, err)
	require.Equal(t, "https://remote.example/@alice", signature.ActorID())
	require.Equal(t, 2, store.loads, "one normal read, then one forced reload")
	require.Equal(t, 1, store.forcedLoads)
}

// TestVerifySignature_UnloadableKeyIsNotRetried covers the peer we cannot reach: the first pass
// already failed to produce a key, so there is nothing for a refresh to improve on.
func TestVerifySignature_UnloadableKeyIsNotRetried(t *testing.T) {

	request, _ := newSignedRequest(t)
	store := &fakeKeyStore{err: derp.Internal("test", "Remote host unreachable")}

	find, refresh := store.finders()
	_, err := sigs.Verify(request, find, sigs.WithRefreshKey(refresh))

	require.Error(t, err)
	require.Equal(t, 1, store.loads)
	require.Equal(t, 0, store.forcedLoads)
}

// TestPublicKeyFrom confirms where a key and its owner are read from, for each shape of document
// that a keyID loads
func TestPublicKeyFrom(t *testing.T) {

	const actorID = "https://gts.example/users/alice"
	const pathKeyID = actorID + "/main-key"

	// loaderFor answers each URL with its own document, and records the URLs it was asked for
	loaderFor := func(loaded *[]string, documents map[string]mapof.Any) publicKeyLoader {
		return func(url string, _ ...any) (streams.Document, error) {

			*loaded = append(*loaded, url)

			if document, exists := documents[url]; exists {
				return streams.NewDocument(document), nil
			}

			return streams.NilDocument(), derp.NotFound("test", "Not found")
		}
	}

	embeddedKey := mapof.Any{"id": pathKeyID, "owner": actorID, "publicKeyPem": "PEM-PATH"}
	actor := mapof.Any{"id": actorID, "type": "Person", "publicKey": embeddedKey}

	t.Run("FragmentKey", func(t *testing.T) {
		loaded := make([]string, 0)
		load := loaderFor(&loaded, map[string]mapof.Any{
			signatureKeyID: {"id": signatureKeyID, "owner": "https://remote.example/@alice", "publicKeyPem": "PEM-FRAGMENT"},
		})

		// The keyID names the actor, so the owner is never loaded
		publicKey, err := findPublicKey(load, signatureKeyID)
		require.NoError(t, err)
		require.Equal(t, sigs.PublicKey{PEM: "PEM-FRAGMENT"}, publicKey)
		require.Equal(t, []string{signatureKeyID}, loaded)
	})

	t.Run("ActorDocumentAtTheKeyURL", func(t *testing.T) {
		loaded := make([]string, 0)
		load := loaderFor(&loaded, map[string]mapof.Any{pathKeyID: actor, actorID: actor})

		publicKey, err := findPublicKey(load, pathKeyID)
		require.NoError(t, err)
		require.Equal(t, sigs.PublicKey{PEM: "PEM-PATH", Owner: actorID}, publicKey)
		require.Equal(t, []string{pathKeyID, actorID}, loaded)

		publicKey, err = refreshPublicKey(load, pathKeyID)
		require.NoError(t, err)
		require.Equal(t, sigs.PublicKey{PEM: "PEM-PATH", Owner: actorID}, publicKey)

		// The actor's other keys are not the one that was asked for
		publicKey, err = findPublicKey(load, actorID+"/other-key")
		require.Error(t, err)
		require.Empty(t, publicKey)
	})

	t.Run("BareKeyDocument", func(t *testing.T) {
		loaded := make([]string, 0)
		load := loaderFor(&loaded, map[string]mapof.Any{pathKeyID: embeddedKey, actorID: actor})

		publicKey, err := findPublicKey(load, pathKeyID)
		require.NoError(t, err)
		require.Equal(t, sigs.PublicKey{PEM: "PEM-PATH", Owner: actorID}, publicKey)
	})

	t.Run("MultikeyController", func(t *testing.T) {
		loaded := make([]string, 0)
		load := loaderFor(&loaded, map[string]mapof.Any{
			pathKeyID: {"id": pathKeyID, "controller": actorID, "publicKeyPem": "PEM-MULTIKEY"},
			actorID:   {"id": actorID, "publicKey": pathKeyID},
		})

		// The owner may list the key by URL
		publicKey, err := findPublicKey(load, pathKeyID)
		require.NoError(t, err)
		require.Equal(t, sigs.PublicKey{PEM: "PEM-MULTIKEY", Owner: actorID}, publicKey)
	})

	t.Run("OwnerDoesNotListTheKey", func(t *testing.T) {
		loaded := make([]string, 0)
		load := loaderFor(&loaded, map[string]mapof.Any{
			pathKeyID: embeddedKey,
			actorID:   {"id": actorID, "publicKey": mapof.Any{"id": actorID + "/other-key", "publicKeyPem": "PEM-OTHER"}},
		})

		// The key verifies signatures, and signs for nobody
		publicKey, err := findPublicKey(load, pathKeyID)
		require.NoError(t, err)
		require.Equal(t, sigs.PublicKey{PEM: "PEM-PATH"}, publicKey)
	})

	t.Run("OwnerCannotBeLoaded", func(t *testing.T) {
		loaded := make([]string, 0)
		load := loaderFor(&loaded, map[string]mapof.Any{pathKeyID: embeddedKey})

		publicKey, err := findPublicKey(load, pathKeyID)
		require.NoError(t, err)
		require.Equal(t, sigs.PublicKey{PEM: "PEM-PATH"}, publicKey)
	})

	t.Run("OwnerOnAnotherOrigin", func(t *testing.T) {
		const victimID = "https://victim.example/users/bob"

		loaded := make([]string, 0)
		load := loaderFor(&loaded, map[string]mapof.Any{
			pathKeyID: {"id": pathKeyID, "owner": victimID, "publicKeyPem": "PEM-PATH"},
			victimID:  {"id": victimID, "publicKey": pathKeyID},
		})

		// The owner is never loaded, so a key cannot aim a request at another server
		publicKey, err := findPublicKey(load, pathKeyID)
		require.NoError(t, err)
		require.Equal(t, sigs.PublicKey{PEM: "PEM-PATH"}, publicKey)
		require.Equal(t, []string{pathKeyID}, loaded)
	})

	t.Run("KeyListedByURL", func(t *testing.T) {
		loaded := make([]string, 0)
		load := loaderFor(&loaded, map[string]mapof.Any{pathKeyID: {"id": actorID, "publicKey": pathKeyID}})

		// A key listed by URL is never loaded to look inside it
		publicKey, err := findPublicKey(load, pathKeyID)
		require.NoError(t, err)
		require.Empty(t, publicKey)
		require.Equal(t, []string{pathKeyID}, loaded)
	})
}

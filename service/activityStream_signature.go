package service

import (
	"net/http"
	"strings"

	"github.com/EmissarySocial/emissary/tools/ascache"
	"github.com/EmissarySocial/hannibal/sigs"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/benpate/uri"
)

// publicKeyLoader loads the document that carries the public key named by a keyID.
type publicKeyLoader func(keyID string, options ...any) (streams.Document, error)

// PublicKeyFinder returns the public key named by a keyID, with its owner, loading it through the
// app client so that the cache, the blocking rules, and the private-IP policy all apply.
func (service *ActivityStream) PublicKeyFinder(keyID string) (sigs.PublicKey, error) {
	return findPublicKey(service.loadPublicKey, keyID)
}

// RefreshPublicKey re-fetches an Actor's public key after a signature has already failed against the
// copy that PublicKeyFinder returned.
func (service *ActivityStream) RefreshPublicKey(keyID string) (sigs.PublicKey, error) {
	return refreshPublicKey(service.loadPublicKey, keyID)
}

// VerifySignature verifies the HTTP Signature attached to an inbound request, and returns the
// Signature that identifies the Actor who signed it.
func (service *ActivityStream) VerifySignature(request *http.Request) (sigs.Signature, error) {

	const location = "service.ActivityStream.VerifySignature"

	// The signed host is the one the server factory reads, as in the inbox validators
	signature, err := sigs.Verify(
		request,
		service.PublicKeyFinder,
		sigs.WithRefreshKey(service.RefreshPublicKey),
		sigs.WithHostname(service.RequestHostname(request)),
	)

	if err != nil {
		return signature, derp.Wrap(err, location, "Verifying HTTP Signature")
	}

	return signature, nil
}

// RequestHostname returns the public hostname that a request was sent to. It is empty until the
// service is wired, and an empty name leaves the verifier reading the request's own Host.
func (service *ActivityStream) RequestHostname(request *http.Request) string {

	if service.requestHostname == nil {
		return ""
	}

	return service.requestHostname(request)
}

// loadPublicKey returns the Actor document that carries the public key named by a keyID.
func (service *ActivityStream) loadPublicKey(keyID string, options ...any) (streams.Document, error) {

	const location = "service.ActivityStream.loadPublicKey"

	// This works because the ashash client resolves the keyID's "#fragment" against the owning
	// Actor's JSON-LD document.
	publicKey, err := service.AppClient().Load(keyID, options...)

	if err != nil {
		return streams.NilDocument(), derp.Wrap(err, location, "Loading public key", keyID)
	}

	return publicKey, nil
}

//////////////////////////////////////////
// Helper functions
//////////////////////////////////////////

// findPublicKey returns the public key carried by the document a loader produces, with its owner.
// separated for testability.
func findPublicKey(load publicKeyLoader, keyID string) (sigs.PublicKey, error) {

	const location = "service.findPublicKey"

	document, err := load(keyID)

	// RULE: A neighbor on the actor's server can replace the cached actor with another document, so a
	// cached copy that lacks the key is fetched again. Otherwise the actor is locked out until it expires.
	if isKeyMissingFromCache(load, document, err, keyID) {
		return refreshPublicKey(load, keyID)
	}

	if err != nil {
		return sigs.PublicKey{}, derp.Wrap(err, location, "Loading public key", keyID)
	}

	return publicKeyWithOwner(load, document, keyID), nil
}

// isKeyMissingFromCache returns TRUE if the result of loading a key came from a cached document that
// does not have it. It makes no request, so a key that its own server refused is not asked for twice.
func isKeyMissingFromCache(load publicKeyLoader, document streams.Document, err error, keyID string) bool {

	if err == nil {
		return ascache.FromCache(document) && (publicKeyFrom(document, keyID).PublicKeyPEM() == "")
	}

	if !derp.IsNotFound(err) {
		return false
	}

	// A fragment is looked up inside the cached actor, which reports only that it was not found
	actorID, _, hasFragment := strings.Cut(keyID, "#")

	if !hasFragment {
		return false
	}

	_, cacheErr := load(actorID, ascache.WithCacheOnly())
	return cacheErr == nil
}

// refreshPublicKey reloads a public key, bypassing the cached copy that a
// signature has already failed against. separated for testability.
func refreshPublicKey(load publicKeyLoader, keyID string) (sigs.PublicKey, error) {

	const location = "service.refreshPublicKey"

	// A failure against a cached key is the signal that the remote may have rotated it. Refreshing on
	// that signal -- rather than on a timer -- repairs rotation on the first rejected delivery, with no
	// window in which an honest peer's traffic bounces. ascache's default cooldown is what keeps the
	// same signal from becoming an amplifier: a forged signature naming any keyId host would otherwise
	// buy the sender one outbound fetch per request, aimed wherever they chose. (BUG-22)
	document, err := load(keyID, ascache.WithWriteOnly())

	if err != nil {
		return sigs.PublicKey{}, derp.Wrap(err, location, "Reloading public key", keyID)
	}

	return publicKeyWithOwner(load, document, keyID), nil
}

// publicKeyWithOwner returns the public key with the provided ID from a loaded document, and
// names its owner only when the owner's own document lists the key
func publicKeyWithOwner(load publicKeyLoader, document streams.Document, keyID string) sigs.PublicKey {

	publicKey := publicKeyFrom(document, keyID)
	result := sigs.PublicKey{PEM: publicKey.PublicKeyPEM()}

	// A keyID with a fragment names its actor already, so nothing more is loaded for it
	if strings.Contains(keyID, "#") {
		return result
	}

	// Mastodon and GoToSocial write `owner`; a Multikey writes `controller`.  Reading an ID loads nothing.
	ownerID := publicKey.Get(vocab.PropertyOwner).ID()

	if ownerID == "" {
		ownerID = publicKey.Controller().ID()
	}

	// RULE: Only an owner on the key's own origin, so a key cannot aim this load at another server
	if uri.NotSameOrigin(ownerID, keyID) {
		return result
	}

	// RULE: The owner's own document must list the key.  A key that names its owner proves
	// one direction only.
	owner, err := load(ownerID)

	if err != nil {
		return result
	}

	if !listsPublicKey(owner, keyID) {
		return result
	}

	result.Owner = ownerID
	return result
}

// publicKeyFrom returns the public key with the provided ID from a loaded document: the document
// itself, or the matching `publicKey` of an actor document, which is what a keyID with no fragment loads
func publicKeyFrom(document streams.Document, keyID string) streams.Document {

	// The document IS the key (e.g. ashash resolves a "#fragment")
	if document.PublicKeyPEM() != "" {
		return document
	}

	// Otherwise, scan all publick keys for the one matching the provided ID
	for publicKey := range document.PublicKey().Range() {
		if publicKey.IsMap() && (publicKey.ID() == keyID) {
			return publicKey
		}
	}

	// Not found
	return streams.NilDocument()
}

// listsPublicKey returns TRUE if an actor document lists the key with the provided ID, embedded
// or by URL.  Reading an ID loads nothing.
func listsPublicKey(actor streams.Document, keyID string) bool {

	for publicKey := range actor.PublicKey().Range() {
		if publicKey.ID() == keyID {
			return true
		}
	}

	return false
}

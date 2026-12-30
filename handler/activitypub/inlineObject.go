package activitypub

import (
	"slices"
	"strings"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
)

// CanCacheObject returns TRUE when the inline object of a Create or Update may be cached as it
// arrived: it is a post on its actor's own origin, and its first author is that actor.
func CanCacheObject(activity streams.Document) bool {

	object := activity.Object()

	// RULE: Only an inline object is cached. A bare URL is not read here, because reading it would fetch it.
	if !object.IsMap() {
		return false
	}

	// RULE: An actor speaks only for its own origin
	if !object.IsSameOrigin(activity.ActorID()) {
		return false
	}

	// RULE: An actor or a key is believed only when its own server serves it
	if IsIdentity(object) {
		return false
	}

	// RULE: The first author is the one shown, and the one that a fetched post is judged by
	return object.AttributedTo().Head().ID() == activity.ActorID()
}

// IsForgedIdentity returns TRUE when an activity, other than a Create or Update, is itself written
// as an actor or a key.
func IsForgedIdentity(activity streams.Document) bool {

	switch activity.Type() {

	// These are never cached whole, and an Update of an actor legitimately carries that actor's key
	case vocab.ActivityTypeCreate, vocab.ActivityTypeUpdate:
		return false
	}

	return IsIdentity(activity)
}

// IsIdentity returns TRUE when a document would be read as an actor or a public key, or would
// answer a lookup of a public key.
func IsIdentity(document streams.Document) bool {

	// RULE: A bare URL is not read here, because reading it would fetch it
	if !document.IsMap() {
		return false
	}

	if slices.ContainsFunc(document.Types(), streams.IsActor) {
		return true
	}

	if hasIdentityProperty(document) {
		return true
	}

	// RULE: A lookup of "actor#main-key" searches every property of the document stored under
	// "actor" (tools/ashash), so a key counts wherever it is written.
	for _, name := range document.MapKeys() {
		for item := range document.Get(name).Range() {
			if isKeyFragment(item) {
				return true
			}
		}
	}

	return false
}

// hasIdentityProperty returns TRUE when a document has a property that only an actor or a public key has
func hasIdentityProperty(document streams.Document) bool {

	for _, name := range identityProperties() {
		if document.Get(name).NotNil() {
			return true
		}
	}

	return false
}

// isKeyFragment returns TRUE when an embedded object holds a public key and has a fragment ID, which
// is how a key lookup finds it.
func isKeyFragment(item streams.Document) bool {

	if !item.IsMap() {
		return false
	}

	if !strings.Contains(item.ID(), "#") {
		return false
	}

	return item.Get(vocab.PropertyPublicKeyPEM).NotNil() || item.PublicKey().NotNil()
}

// identityProperties returns the names of the properties that only an actor or a public key has
func identityProperties() []string {
	return []string{
		vocab.PropertyInbox,
		vocab.PropertyOutbox,
		vocab.PropertyEndpoints,
		vocab.PropertyPublicKey,
		vocab.PropertyPublicKeyPEM,
		vocab.PropertyPublicKeyMultibase,
		vocab.PropertyAssertionMethod,
	}
}

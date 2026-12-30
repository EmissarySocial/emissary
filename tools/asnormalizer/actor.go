package asnormalizer

import (
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/rosetta/convert"
)

// propertyManuallyApprovesFollowers is the ActivityPub "manuallyApprovesFollowers" property, which
// hannibal's vocabulary does not name.
const propertyManuallyApprovesFollowers = "manuallyApprovesFollowers"

// propertyMovedTo is the ActivityPub "movedTo" property: the account this one has moved to
const propertyMovedTo = "movedTo"

// Actor normalizes an Actor document
func Actor(document streams.Document) map[string]any {

	result := map[string]any{

		// Profile
		vocab.PropertyType:              document.Type(),
		vocab.PropertyID:                document.ID(),
		vocab.PropertyName:              document.Name(),
		vocab.PropertyPreferredUsername: document.PreferredUsername(),
		vocab.PropertySummary:           document.Summary(),
		vocab.PropertyImage:             Image(document.Image()),
		vocab.PropertyIcon:              Image(document.Icon()),
		vocab.PropertyTag:               Tags(document.Tag()),
		vocab.PropertyURL:               document.URL(),
		vocab.PropertyEndpoints:         document.Endpoints().Value(),

		// Collections. ID reads a collection given as a bare address or as an embedded object.
		vocab.PropertyAttachment: document.Attachment().Value(),
		vocab.PropertyInbox:      document.Inbox().ID(),
		vocab.PropertyOutbox:     document.Outbox().Value(), // using raw outbox value because RSS feeds stuff data in here.
		vocab.PropertyLiked:      document.Liked().ID(),
		vocab.PropertyFeatured:   document.Featured().ID(),
		vocab.PropertyFollowers:  document.Followers().ID(),
		vocab.PropertyFollowing:  document.Following().ID(),
		vocab.PropertyPublicKey:  document.PublicKey().Value(),
	}

	// When the account was created, and whether it approves followers by hand
	if published := document.Published(); !published.IsZero() {
		result[vocab.PropertyPublished] = published
	}

	if document.Get(propertyManuallyApprovesFollowers).Bool() {
		result[propertyManuallyApprovesFollowers] = true
	}

	// Whether the account opted into discovery, and where it moved to, if it has
	if document.Get(vocab.PropertyTootDiscoverable).Bool() {
		result[vocab.PropertyTootDiscoverable] = true
	}

	if movedTo := document.Get(propertyMovedTo).String(); movedTo != "" {
		result[propertyMovedTo] = movedTo
	}

	// Cryptography
	if publicKey := document.PublicKey(); publicKey.NotNil() {
		result[vocab.PropertyPublicKey] = map[string]any{
			vocab.PropertyID:           publicKey.ID(),
			vocab.PropertyPublicKeyPEM: publicKey.PublicKeyPEM(),
		}
	}

	// Migration Data
	if migration := document.Get(vocab.PropertyMigration); migration.NotNil() {
		result[vocab.PropertyMigration] = convert.MapOfString(migration.Value())
	}

	// MLS KeyPackages
	if keyPackages := document.MLSKeyPackages(); keyPackages.NotNil() {
		result[vocab.PropertyMLSKeyPackages] = document.MLSKeyPackages().Value()
	}

	return result
}

// ActorSummary normalizes an Actor document to be embedded in other documents
func ActorSummary(document streams.Document) map[string]any {

	result := map[string]any{

		// Profile
		vocab.PropertyType:              document.Type(),
		vocab.PropertyID:                document.ID(),
		vocab.PropertyName:              document.Name(),
		vocab.PropertyPreferredUsername: document.PreferredUsername(),
		vocab.PropertySummary:           document.Summary(),
		vocab.PropertyImage:             Image(document.Image()),
		vocab.PropertyIcon:              Image(document.Icon()),
		vocab.PropertyTag:               Tags(document.Tag()),
		vocab.PropertyURL:               document.URL(),
	}

	return result
}

package service

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/camper"
	"github.com/EmissarySocial/hannibal/outbox"
	"github.com/EmissarySocial/hannibal/sigs"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/digit"
	"github.com/benpate/rosetta/mapof"
)

/******************************************
 * Domain/Actor Methods
 ******************************************/

// Hostname returns the domain-only name (no protocol)
func (service *Domain) Hostname() string {
	return service.hostname
}

// Host returns the host (with protocol), or an empty string before the first Refresh
func (service *Domain) Host() string {

	if host := service.host.Load(); host != nil {
		return *host
	}

	return ""
}

// GetJSONLD returns this Domain's service Actor as a JSON-LD document
func (service *Domain) GetJSONLD(session data.Session) (mapof.Any, error) {

	const location = "service.Domain.GetJSONLD"

	// Load the public key PEM
	publicKeyPEM, err := service.PublicKeyPEM(session)

	if err != nil {
		return nil, derp.Wrap(err, location, "Loading public key PEM")
	}

	actorID := service.ActorID()

	readOnlyDomain := service.Cached()

	// Return the result as a JSON-LD document
	result := map[string]any{
		vocab.AtContext:                 []any{vocab.ContextTypeActivityStreams, vocab.ContextTypeSecurity, vocab.ContextTypeToot},
		vocab.PropertyType:              vocab.ActorTypeApplication,
		vocab.PropertyID:                actorID,
		vocab.PropertyPreferredUsername: "application",
		vocab.PropertyName:              service.Hostname(),
		vocab.PropertyIcon:              activityPubImage(readOnlyDomain.IconURL()),
		vocab.PropertyImage:             activityPubImage(readOnlyDomain.IconURL()),
		vocab.PropertyFollowing:         actorID + "/following",
		vocab.PropertyFollowers:         actorID + "/followers",
		vocab.PropertyLiked:             actorID + "/liked",
		vocab.PropertyOutbox:            actorID + "/outbox",
		vocab.PropertyInbox:             actorID + "/inbox",
		vocab.PropertyTootDiscoverable:  false,
		vocab.PropertyTootIndexable:     false,

		// Relays deliver to the shared inbox, which for this actor is its own inbox
		vocab.PropertyEndpoints: mapof.Any{
			vocab.EndpointSharedInbox: actorID + "/inbox",
		},

		vocab.PropertyPublicKey: mapof.Any{
			vocab.PropertyID:           service.PublicKeyID(),
			vocab.PropertyOwner:        actorID,
			vocab.PropertyPublicKeyPEM: publicKeyPEM,
		},
	}

	return result, nil
}

// ActorID returns the URL for this domain/actor
func (service *Domain) ActorID() string {
	return service.Host() + "/@application"
}

// PublicKeyID returns the URL for the public key for this domain/actor
func (service *Domain) PublicKeyID() string {
	return service.ActorID() + "#main-key"
}

// PublicKeyPEM returns the PEM-encoded public key for this domain/actor
func (service *Domain) PublicKeyPEM(session data.Session) (string, error) {

	// Try to retrieve the private key for this domain
	privateKey, err := service.PrivateKey(session)

	if err != nil {
		return "", derp.Wrap(err, "service.Domain.PublicKeyPEM", "Getting public key")
	}

	// Encode the public key as SPKI ("PUBLIC KEY"), not PKCS#1 ("RSA PUBLIC KEY").  Mastodon
	// reads both, but relays such as FediBuzz read only SPKI and refuse a Follow they can't verify.
	publicDER, err := x509.MarshalPKIXPublicKey(&privateKey.PublicKey)

	if err != nil {
		return "", derp.Wrap(err, "service.Domain.PublicKeyPEM", "Encoding public key")
	}

	publicKeyPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicDER})
	return string(publicKeyPEM), nil
}

// PrivateKey returns the private key for this domain/actor, generating and saving one on first use
func (service *Domain) PrivateKey(session data.Session) (*rsa.PrivateKey, error) {

	const location = "service.Domain.PrivateKey"

	// Fast path: the cached record already holds a usable key
	if privateKey, ok := decodeDomainPrivateKey(service.Cached().PrivateKey); ok {
		return privateKey, nil
	}

	// Start the write from the stored record, never from the cache
	writableDomain := model.NewWritableDomain()

	if err := service.Load(session, &writableDomain); err != nil {
		return nil, derp.Wrap(err, location, "Loading Domain")
	}

	// Another request or node may have generated a key since the cached record was read
	if privateKey, ok := decodeDomainPrivateKey(writableDomain.PrivateKey); ok {
		return privateKey, nil
	}

	// Otherwise, create a new private key, save it, and return it to the caller.
	privateKey, err := rsa.GenerateKey(rand.Reader, encryptionKeyBits)

	if err != nil {
		return nil, derp.Wrap(err, location, "Generating RSA key")
	}

	// Save the new private key into the Domain record
	writableDomain.PrivateKey = sigs.EncodePrivatePEM(privateKey)

	if err := service.Save(session, &writableDomain, "Generated Private Key"); err != nil {
		return nil, derp.Wrap(err, location, "Saving new EncryptionKey")
	}

	// Success??
	return privateKey, nil
}

// decodeDomainPrivateKey returns the RSA key held in a Domain record's PEM, or FALSE when the
// record holds none, or holds one that does not decode.
func decodeDomainPrivateKey(pem string) (*rsa.PrivateKey, bool) {

	const location = "service.decodeDomainPrivateKey"

	if pem == "" {
		return nil, false
	}

	privateKey, err := sigs.DecodePrivatePEM(pem)

	if err != nil {
		// A value that does not decode is reported, and the caller makes a new key (BUG-41)
		derp.Report(derp.Wrap(err, location, "Decoding private key. Creating a new key"))
		return nil, false
	}

	rsaKey, ok := privateKey.(*rsa.PrivateKey)

	if !ok {
		derp.Report(derp.Internal(location, "Private key is not an RSA key. Creating a new key"))
		return nil, false
	}

	return rsaKey, true
}

// ActivityPubActor returns an ActivityPub Actor object
// ** WHICH INCLUDES ENCRYPTION KEYS ** for the provided User.
func (service *Domain) ActivityPubActor(session data.Session) (outbox.Actor, error) {

	const location = "service.Domain.ActivityPubActor"

	// Retrieve the Private Key from the Domain record
	privateKey, err := service.PrivateKey(session)

	if err != nil {
		return outbox.Actor{}, derp.Wrap(err, location, "Extracting private key")
	}

	// Return the ActivityPub Actor
	actor := outbox.NewActor(
		service.ActorID(),
		privateKey,
		outbox.WithClient(service.activityService.AppClient()),
		outbox.WithAllowPrivateIPs(service.activityService.AllowPrivateIPs()),
	)

	return actor, nil
}

// WebFinger returns the WebFinger resource that describes this Domain's service Actor
func (service *Domain) WebFinger() digit.Resource {

	// Make a WebFinger resource for this Stream.
	result := digit.NewResource("acct:application@"+service.Hostname()).
		Alias(service.ActorID()).
		Link(digit.RelationTypeSelf, model.MimeTypeActivityPub, service.ActorID()).
		Link(digit.RelationTypeProfile, model.MimeTypeHTML, service.ActorID()).
		Link(camper.IntentTypeAnnounce, "", service.AnnounceIntentURL()).
		Link(camper.IntentTypeCreate, "", service.CreateIntentURL()).
		Link(camper.IntentTypeDislike, "", service.DislikeIntentURL()).
		Link(camper.IntentTypeFollow, "", service.FollowIntentURL()).
		Link(camper.IntentTypeLike, "", service.LikeIntentURL())

	return result
}

// AnnounceIntentURL returns the Activity Intent template for sharing an object on this Domain
func (service *Domain) AnnounceIntentURL() string {
	return service.Host() + "/@me/intent/announce?object={object}&on-success={on-success}&on-cancel={on-cancel}"
}

// CreateIntentURL returns the Activity Intent template for composing a post on this Domain
func (service *Domain) CreateIntentURL() string {
	return service.Host() + "/@me/intent/create?type={type}&name={name}&summary={summary}&content={content}&inReplyTo={inReplyTo}&on-success={on-success}&on-cancel={on-cancel}"
}

// DislikeIntentURL returns the Activity Intent template for disliking an object on this Domain
func (service *Domain) DislikeIntentURL() string {
	return service.Host() + "/@me/intent/dislike?object={object}&on-success={on-success}&on-cancel={on-cancel}"
}

// FollowIntentURL returns the Activity Intent template for following an actor on this Domain
func (service *Domain) FollowIntentURL() string {
	return service.Host() + "/@me/intent/follow?object={object}&on-success={on-success}&on-cancel={on-cancel}"
}

// LikeIntentURL returns the Activity Intent template for liking an object on this Domain
func (service *Domain) LikeIntentURL() string {
	return service.Host() + "/@me/intent/like?object={object}&on-success={on-success}&on-cancel={on-cancel}"
}

// activityPubImage wraps an image URL in an ActivityStreams Image object
func activityPubImage(url string) mapof.Any {

	// Relays such as FediBuzz refuse an actor whose icon is a bare URL instead of an object
	return mapof.Any{
		vocab.PropertyType: vocab.ObjectTypeImage,
		vocab.PropertyURL:  url,
	}
}

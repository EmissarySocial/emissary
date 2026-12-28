package service

import (
	"iter"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/outbox"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/digit"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/benpate/uri"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// SearchDomain defines a service that manages the global domain search actor.
type SearchDomain struct {
	activityService  *ActivityStream
	domainService    *Domain
	followerService  *Follower
	host             string
	queue            *queue.Queue
	searchTagService *SearchTag
}

// NewSearchDomain returns a fully initialized SearchDomain service
func NewSearchDomain() SearchDomain {
	return SearchDomain{}
}

/******************************************
 * Lifecycle Methods
 ******************************************/

// Refresh updates any stateful data that is cached inside this service.
func (service *SearchDomain) Refresh(factory *Factory) {
	service.activityService = factory.ActivityStream()
	service.domainService = factory.Domain()
	service.followerService = factory.Follower()
	service.host = factory.Host()
	service.queue = factory.Queue()
	service.searchTagService = factory.SearchTag()
}

/******************************************
 * ActivityPub Methods
 ******************************************/

// GetJSONLD returns the ActivityStreams actor document for the domain-wide search Actor
func (service *SearchDomain) GetJSONLD(session data.Session) (mapof.Any, error) {

	const location = "service.SearchDomain.GetJSONLD"

	// Retrieve the domain and Public Key
	publicKeyPEM, err := service.domainService.PublicKeyPEM(session)

	if err != nil {
		return nil, derp.Wrap(err, location, "Loading public key PEM")
	}

	// Return the result as a JSON-LD document
	actorID := service.ActivityPubURL()
	readOnlyDomain := service.domainService.Cached()
	result := map[string]any{
		vocab.AtContext:                 []any{vocab.ContextTypeActivityStreams, vocab.ContextTypeSecurity, vocab.ContextTypeToot},
		vocab.PropertyType:              vocab.ActorTypeService,
		vocab.PropertyID:                service.ActivityPubURL(),
		vocab.PropertyURL:               service.ActivityPubProfileURL(),
		vocab.PropertyPreferredUsername: service.ActivityPubUsername(),
		vocab.PropertyName:              service.ActivityPubName(),
		vocab.PropertyIcon:              readOnlyDomain.IconURL(),
		vocab.PropertyImage:             readOnlyDomain.ImageURL(),
		vocab.PropertyInbox:             service.ActivityPubInboxURL(),
		vocab.PropertyOutbox:            service.ActivityPubOutboxURL(),
		vocab.PropertyFollowers:         service.ActivityPubFollowersURL(),
		vocab.PropertyFollowing:         service.ActivityPubFollowingURL(),
		vocab.PropertyTootDiscoverable:  false,
		vocab.PropertyTootIndexable:     false,

		vocab.PropertyPublicKey: map[string]any{
			vocab.PropertyID:           service.PublicKeyID(),
			vocab.PropertyOwner:        actorID,
			vocab.PropertyPublicKeyPEM: publicKeyPEM,
		},
	}

	return result, nil
}

// ActivityPubActor returns an ActivityPub Actor object ** WHICH INCLUDES ENCRYPTION KEYS **
// for the provided Stream.
func (service *SearchDomain) ActivityPubActor(session data.Session) (outbox.Actor, error) {

	const location = "service.SearchDomain.ActivityPubActor"

	// Retrieve the domain and Public Key
	privateKey, err := service.domainService.PrivateKey(session)

	if err != nil {
		return outbox.Actor{}, derp.Wrap(err, location, "Getting private key")
	}

	// Return the ActivityPub Actor
	actor := outbox.NewActor(
		service.ActivityPubURL(),
		privateKey,
		outbox.WithFollowers(service.rangeActivityPubFollowers(session)),
		outbox.WithClient(service.activityService.SearchDomainClient()),
		outbox.WithAllowPrivateIPs(service.activityService.AllowPrivateIPs()),
	)

	return actor, nil
}

// rangeActivityPubFollowers iterates over the profile URLs of the domain-wide search Actor's ActivityPub Followers
func (service *SearchDomain) rangeActivityPubFollowers(session data.Session) iter.Seq[string] {

	return func(yield func(string) bool) {

		// Get a channel of all Followers
		followers := service.followerService.RangeActivityPubByType(session, model.FollowerTypeSearchDomain, primitive.NilObjectID)

		for follower := range followers {
			if !yield(follower.Actor.ProfileURL) {
				return // Stop iterating if the yield function returns false
			}
		}
	}
}

// ActivityPubUsername returns the preferred username of the domain-wide search Actor
func (service *SearchDomain) ActivityPubUsername() string {
	return "search"
}

// ActivityPubURL returns the URL that identifies the domain-wide search Actor to ActivityPub
func (service *SearchDomain) ActivityPubURL() string {
	return service.host + "/@search"
}

// ActivityPubProfileURL returns the URL of the domain-wide search Actor's human-readable profile page
func (service *SearchDomain) ActivityPubProfileURL() string {
	return service.host + "/@search"
}

// PublicKeyID returns the key ID ("#main-key" fragment URL) for this actor's public key.
// This actor SIGNS with the shared Domain private key, but it must ADVERTISE (and sign with)
// its own keyId -- receivers that bind the signature to the Activity's actor reject a keyId
// belonging to a different actor. Locator.GetPrivateKey and GetJSONLD both derive the keyId
// here so the published and signing identifiers cannot drift apart.
func (service *SearchDomain) PublicKeyID() string {
	return service.ActivityPubURL() + "#main-key"
}

// ActivityPubName returns the display name of the domain-wide search Actor
func (service *SearchDomain) ActivityPubName() string {
	readOnlyDomain := service.domainService.Cached()
	return "All Search Results on " + readOnlyDomain.Label
}

// ActivityPubFollowersURL returns the URL of the domain-wide search Actor's ActivityPub followers collection
func (service *SearchDomain) ActivityPubFollowersURL() string {
	return service.ActivityPubURL() + "/pub/followers"
}

// ActivityPubFollowingURL returns the URL of the domain-wide search Actor's ActivityPub following collection
func (service *SearchDomain) ActivityPubFollowingURL() string {
	return service.ActivityPubURL() + "/pub/following"
}

// ActivityPubInboxURL returns the URL of the domain-wide search Actor's ActivityPub inbox
func (service *SearchDomain) ActivityPubInboxURL() string {
	return service.ActivityPubURL() + "/pub/inbox"
}

// ActivityPubOutboxURL returns the URL of the domain-wide search Actor's ActivityPub outbox
func (service *SearchDomain) ActivityPubOutboxURL() string {
	return service.ActivityPubURL() + "/pub/outbox"
}

// ActivityPubSharesURL returns the URL of the collection of Announces that the domain-wide search Actor has made
func (service *SearchDomain) ActivityPubSharesURL() string {
	return service.ActivityPubURL() + "/pub/shares"
}

/******************************************
 * WebFinger Behavior
 ******************************************/

// WebFinger returns the WebFinger resource that advertises the domain-wide search Actor
func (service *SearchDomain) WebFinger() digit.Resource {

	usernameWithHost := "search@" + service.Hostname()

	// Make a WebFinger resource for this user.
	result := digit.NewResource("acct:"+usernameWithHost).
		Alias(service.ActivityPubURL()).
		Link(digit.RelationTypeSelf, model.MimeTypeActivityPub, service.ActivityPubURL())

	return result
}

// Hostname returns the bare hostname of this domain, without its protocol
func (service *SearchDomain) Hostname() string {
	return uri.Hostname(service.host)
}

/******************************************
 * Custom Queries
 ******************************************/

// RangeActivityPubFollowers iterates over the inbox addresses of the domain-wide search Actor's ActivityPub Followers
func (service *SearchDomain) RangeActivityPubFollowers(session data.Session) iter.Seq[string] {
	followers := service.followerService.RangeActivityPubByType(session, model.FollowerTypeSearchDomain, primitive.NilObjectID)
	return iterateFollowerAddresses(followers)
}

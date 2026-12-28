package activitypub

import (
	"testing"

	"github.com/EmissarySocial/emissary/consumer"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/validator"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// deletePlace is one place that stores a remote account or object: how a test stores a record there,
// and what a verified Delete leaves of it
type deletePlace struct {
	collection string                                                     // Must match a deleteLookup's collection
	store      func(t *testing.T, fixture deleteFixture, url string)      // Stores one record that names the URL
	handled    func(t *testing.T, fixture deleteFixture, url string) bool // Returns TRUE once the task has done what it should with the record
}

// accountPlaces lists every place that stores a remote account
func accountPlaces() []deletePlace {
	return []deletePlace{
		{
			collection: "Follower",
			store: func(t *testing.T, fixture deleteFixture, url string) {
				follower := model.NewFollower()
				follower.ParentType = model.FollowerTypeUser
				follower.Method = model.FollowerMethodActivityPub
				follower.Actor.ProfileURL = url
				fixture.save(t, "Follower", &follower)
			},
			handled: func(t *testing.T, fixture deleteFixture, url string) bool {
				found, err := fixture.factory.Follower().HasActor(fixture.session, url)
				require.NoError(t, err)
				return !found
			},
		},
		{
			// A Following is kept, marked GONE, so the User keeps its folder and history
			collection: "Following",
			store: func(t *testing.T, fixture deleteFixture, url string) {
				following := model.NewFollowing()
				following.UserID = primitive.NewObjectID()
				following.ProfileURL = url
				fixture.save(t, "Following", &following)
			},
			handled: func(t *testing.T, fixture deleteFixture, url string) bool {
				followings, err := fixture.factory.Following().QueryByProfileURL(fixture.session, url)
				require.NoError(t, err)
				require.Len(t, followings, 1)
				return followings[0].Status == model.FollowingStatusGone
			},
		},
	}
}

// objectPlaces lists every place that stores a remote object
func objectPlaces(userID primitive.ObjectID) []deletePlace {
	return []deletePlace{
		{
			collection: "NewsFeed",
			store: func(t *testing.T, fixture deleteFixture, url string) {
				newsItem := model.NewNewsItem()
				newsItem.URL = url
				fixture.save(t, "NewsFeed", &newsItem)
			},
			handled: func(t *testing.T, fixture deleteFixture, url string) bool {
				found, err := fixture.factory.NewsFeed().HasURL(fixture.session, url)
				require.NoError(t, err)
				return !found
			},
		},
		{
			collection: "Notification",
			store: func(t *testing.T, fixture deleteFixture, url string) {
				notification := model.NewNotification()
				notification.ObjectURL = url
				fixture.save(t, "Notification", &notification)
			},
			handled: func(t *testing.T, fixture deleteFixture, url string) bool {
				found, err := fixture.factory.Notification().HasObjectURL(fixture.session, url)
				require.NoError(t, err)
				return !found
			},
		},
		{
			collection: "CollectionItem",
			store: func(t *testing.T, fixture deleteFixture, url string) {
				collectionItem := model.NewCollectionItem()
				collectionItem.URI = url
				fixture.save(t, "CollectionItem", &collectionItem)
			},
			handled: func(t *testing.T, fixture deleteFixture, url string) bool {
				found, err := fixture.factory.CollectionItem().HasURI(fixture.session, url)
				require.NoError(t, err)
				return !found
			},
		},
		{
			// A Stream's announce stays: the Stream's own inbox removes it and tells its followers
			collection: "OutboxItem",
			store: func(t *testing.T, fixture deleteFixture, url string) {
				outboxItem := model.NewOutboxItem()
				outboxItem.ActorType = model.ActorTypeStream
				outboxItem.ActorID = primitive.NewObjectID()
				outboxItem.ObjectID = url
				fixture.save(t, "OutboxItem", &outboxItem)
			},
			handled: func(*testing.T, deleteFixture, string) bool { return true },
		},
		{
			// A direct message stays: the Conversations app reads the Delete saved beside it
			collection: "Inbox",
			store: func(t *testing.T, fixture deleteFixture, url string) {
				inboxActivity := model.NewInboxActivity()
				inboxActivity.UserID = userID
				inboxActivity.ObjectID = url
				inboxActivity.IsDirect = true
				fixture.save(t, "Inbox", &inboxActivity)
			},
			handled: func(*testing.T, deleteFixture, string) bool { return true },
		},
		{
			collection: "Document",
			store: func(t *testing.T, fixture deleteFixture, url string) {
				fixture.saveCached(t, url, primitive.NilObjectID)
			},
			handled: func(t *testing.T, fixture deleteFixture, url string) bool {
				holders, err := fixture.factory.ActivityStream().CacheHolders(fixture.session, url)
				require.NoError(t, err)
				return len(holders) == 0
			},
		},
	}
}

// collectionsOf returns the collection named by each lookup or place
func collectionsOf[T any](items []T, name func(T) string) []string {
	result := make([]string, 0, len(items))
	for _, item := range items {
		result = append(result, name(item))
	}
	return result
}

// TestDeleteCoverage verifies that every place storing a remote account or object is looked up by
// DeleteRelevance and removed (or kept on purpose) by the verified task.
func TestDeleteCoverage(t *testing.T) {

	userID := primitive.NewObjectID()

	// Every lookup has a place, and every place a lookup
	names := newDeleteFixture(t)
	relevance := NewDeleteRelevance(names.factory, names.session, userID)
	lookupName := func(lookup deleteLookup) string { return lookup.collection }
	placeName := func(place deletePlace) string { return place.collection }

	require.ElementsMatch(t, collectionsOf(relevance.accountLookups(), lookupName), collectionsOf(accountPlaces(), placeName))
	require.ElementsMatch(t, collectionsOf(relevance.objectLookups(), lookupName), collectionsOf(objectPlaces(userID), placeName))

	// run stores a record in one place, then checks that the Delete is relevant and what the task leaves
	run := func(t *testing.T, place deletePlace, url string, task func(deleteFixture) queue.Result) {

		fixture := newDeleteFixture(t)
		place.store(t, fixture, url)

		result := NewDeleteRelevance(fixture.factory, fixture.session, userID).Validate(nil, newDelete(url))
		require.Equal(t, validator.ResultUnknown, result, "DeleteRelevance must look in "+place.collection)

		taskResult := task(fixture)
		require.Equal(t, queue.ResultStatusSuccess, taskResult.Status, taskResult.Error)
		require.True(t, place.handled(t, fixture, url), "the task must handle the record in "+place.collection)
	}

	for _, place := range accountPlaces() {
		t.Run("account in "+place.collection, func(t *testing.T) {
			run(t, place, deleteTestActor, func(fixture deleteFixture) queue.Result {
				args := mapof.Any{"actorId": deleteTestActor, "verified": true}
				return consumer.ReceiveActivityPubDeleteAccount(fixture.factory, fixture.session, args, false)
			})
		})
	}

	for _, place := range objectPlaces(userID) {
		t.Run("object in "+place.collection, func(t *testing.T) {
			run(t, place, deleteTestObject, func(fixture deleteFixture) queue.Result {
				args := mapof.Any{"actorId": deleteTestActor, "objectId": deleteTestObject, "verified": true}
				return consumer.ReceiveActivityPubDeleteObject(fixture.factory, fixture.session, args, false)
			})
		})
	}
}

package service

import (
	"context"
	"errors"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/ascache"
	"github.com/benpate/data"
	mongodb "github.com/benpate/data-mongo"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/sliceof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// These tests run on the local replica set, because each lookup sends deleteDate and isDirect as
// equalities for a partial index, which data-mock ignores (see AGENTS.md).

// deleteLookupTargetURL is the remote URL that every fixture below names
const deleteLookupTargetURL = "https://remote.social/users/alice"

// TestDeleteLookups verifies that each lookup an inbound Delete makes finds a live record by its
// URL, and ignores an empty URL, another URL, and a soft-deleted record
func TestDeleteLookups(t *testing.T) {

	userID := primitive.NewObjectID()

	tests := []struct {
		name       string
		collection string
		record     func(url string) data.Object
		has        func(session data.Session, url string) (bool, error)
	}{
		{
			name:       "Follower",
			collection: "Follower",
			record: func(url string) data.Object {
				follower := model.NewFollower()
				follower.Actor.ProfileURL = url
				return &follower
			},
			has: func(session data.Session, url string) (bool, error) {
				service := NewFollower()
				return service.HasActor(session, url)
			},
		},
		{
			name:       "Following",
			collection: "Following",
			record: func(url string) data.Object {
				following := model.NewFollowing()
				following.ProfileURL = url
				return &following
			},
			has: func(session data.Session, url string) (bool, error) {
				service := NewFollowing()
				return service.HasProfileURL(session, url)
			},
		},
		{
			name:       "NewsFeed",
			collection: "NewsFeed",
			record: func(url string) data.Object {
				newsItem := model.NewNewsItem()
				newsItem.URL = url
				return &newsItem
			},
			has: func(session data.Session, url string) (bool, error) {
				service := NewNewsFeed()
				return service.HasURL(session, url)
			},
		},
		{
			name:       "Notification",
			collection: "Notification",
			record: func(url string) data.Object {
				notification := model.NewNotification()
				notification.ObjectURL = url
				return &notification
			},
			has: func(session data.Session, url string) (bool, error) {
				service := NewNotification()
				return service.HasObjectURL(session, url)
			},
		},
		{
			name:       "CollectionItem",
			collection: "CollectionItem",
			record: func(url string) data.Object {
				collectionItem := model.NewCollectionItem()
				collectionItem.URI = url
				return &collectionItem
			},
			has: func(session data.Session, url string) (bool, error) {
				service := NewCollectionItem()
				return service.HasURI(session, url)
			},
		},
		{
			name:       "Inbox",
			collection: "Inbox",
			record: func(url string) data.Object {
				inboxActivity := model.NewInboxActivity()
				inboxActivity.UserID = userID
				inboxActivity.ObjectID = url
				inboxActivity.IsDirect = true
				return &inboxActivity
			},
			has: func(session data.Session, url string) (bool, error) {
				service := NewInbox()
				return service.HasDirectObject(session, userID, url)
			},
		},
		{
			name:       "OutboxItem",
			collection: "OutboxItem",
			record: func(url string) data.Object {
				outboxItem := model.NewOutboxItem()
				outboxItem.ActorType = model.ActorTypeStream
				outboxItem.ActorID = primitive.NewObjectID()
				outboxItem.ObjectID = url
				return &outboxItem
			},
			has: func(session data.Session, url string) (bool, error) {
				service := NewOutbox2()
				return service.IsAnnouncedByStream(session, url)
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {

			_, session := newReplicaSetSession(t)
			collection := session.Collection(test.collection)

			// A record for another URL, and a soft-deleted record for the target
			require.NoError(t, collection.Save(test.record("https://remote.social/users/bob"), "Fixture"))

			deleted := test.record(deleteLookupTargetURL)
			require.NoError(t, collection.Save(deleted, "Fixture"))
			require.NoError(t, collection.Delete(deleted, "Fixture"))

			// An empty URL matches nothing, even a record that names none
			require.NoError(t, collection.Save(test.record(""), "Fixture"))

			found, err := test.has(session, "")
			require.NoError(t, err)
			require.False(t, found, "an empty URL must match nothing")

			// Neither the other URL nor the deleted record counts
			found, err = test.has(session, deleteLookupTargetURL)
			require.NoError(t, err)
			require.False(t, found, "only a live record for this URL counts")

			// A live record for the target is found
			require.NoError(t, collection.Save(test.record(deleteLookupTargetURL), "Fixture"))

			found, err = test.has(session, deleteLookupTargetURL)
			require.NoError(t, err)
			require.True(t, found)
		})
	}
}

// TestInbox_HasDirectObject_IgnoresOtherRows verifies that only a direct message in the User's own
// inbox counts
func TestInbox_HasDirectObject_IgnoresOtherRows(t *testing.T) {

	_, session := newReplicaSetSession(t)
	service := NewInbox()
	userID := primitive.NewObjectID()

	// A newsfeed row for this User, and a direct row for another User
	notDirect := model.NewInboxActivity()
	notDirect.UserID = userID
	notDirect.ObjectID = deleteLookupTargetURL
	require.NoError(t, session.Collection("Inbox").Save(&notDirect, "Fixture"))

	otherUser := model.NewInboxActivity()
	otherUser.UserID = primitive.NewObjectID()
	otherUser.ObjectID = deleteLookupTargetURL
	otherUser.IsDirect = true
	require.NoError(t, session.Collection("Inbox").Save(&otherUser, "Fixture"))

	found, err := service.HasDirectObject(session, userID, deleteLookupTargetURL)
	require.NoError(t, err)
	require.False(t, found)
}

// TestOutbox2_IsAnnouncedByStream_IgnoresUsers verifies that a User's outbox does not count
func TestOutbox2_IsAnnouncedByStream_IgnoresUsers(t *testing.T) {

	_, session := newReplicaSetSession(t)
	service := NewOutbox2()

	outboxItem := model.NewOutboxItem()
	outboxItem.ActorType = model.ActorTypeUser
	outboxItem.ActorID = primitive.NewObjectID()
	outboxItem.ObjectID = deleteLookupTargetURL
	require.NoError(t, session.Collection("OutboxItem").Save(&outboxItem, "Fixture"))

	found, err := service.IsAnnouncedByStream(session, deleteLookupTargetURL)
	require.NoError(t, err)
	require.False(t, found)
}

// TestFollower_DeleteByActor verifies that every ActivityPub Follower of the actor is deleted,
// whatever it follows, and that no other Follower is
func TestFollower_DeleteByActor(t *testing.T) {

	_, session := newReplicaSetSession(t)

	userService := NewUser()
	service := NewFollower()
	service.userService = &userService

	newFollower := func(parentType string, actorURL string) model.Follower {
		follower := model.NewFollower()
		follower.ParentType = parentType
		follower.ParentID = primitive.NewObjectID()
		follower.Method = model.FollowerMethodActivityPub
		follower.Actor.ProfileURL = actorURL
		require.NoError(t, session.Collection("Follower").Save(&follower, "Fixture"))
		return follower
	}

	ofUser := newFollower(model.FollowerTypeUser, deleteLookupTargetURL)
	ofStream := newFollower(model.FollowerTypeStream, deleteLookupTargetURL)
	someoneElse := newFollower(model.FollowerTypeUser, "https://remote.social/users/bob")

	require.NoError(t, service.DeleteByActor(session, deleteLookupTargetURL, "Test"))

	// Both of the actor's Followers are gone, and the other one stays
	for _, follower := range []model.Follower{ofUser, ofStream} {
		found := model.NewFollower()
		err := service.Load(session, exp.Equal("_id", follower.FollowerID), &found)
		require.Error(t, err, "the actor's Follower must be deleted")
	}

	found := model.NewFollower()
	require.NoError(t, service.Load(session, exp.Equal("_id", someoneElse.FollowerID), &found))

	// An empty actor deletes nothing
	require.NoError(t, service.DeleteByActor(session, "", "Test"))
	require.NoError(t, service.Load(session, exp.Equal("_id", someoneElse.FollowerID), &found))
}

// TestFollowing_QueryByProfileURL verifies that every User's Following of the actor is returned
func TestFollowing_QueryByProfileURL(t *testing.T) {

	_, session := newReplicaSetSession(t)
	service := NewFollowing()

	for _, profileURL := range []string{deleteLookupTargetURL, deleteLookupTargetURL, "https://remote.social/users/bob"} {
		following := model.NewFollowing()
		following.UserID = primitive.NewObjectID()
		following.ProfileURL = profileURL
		require.NoError(t, session.Collection("Following").Save(&following, "Fixture"))
	}

	result, err := service.QueryByProfileURL(session, deleteLookupTargetURL)
	require.NoError(t, err)
	require.Len(t, result, 2)

	result, err = service.QueryByProfileURL(session, "")
	require.NoError(t, err)
	require.Empty(t, result)
}

// TestNotification_DeleteAllByObjectURL verifies that every User's Notifications about the object
// are deleted, and no other
func TestNotification_DeleteAllByObjectURL(t *testing.T) {

	_, session := newReplicaSetSession(t)
	service := NewNotification()

	for _, objectURL := range []string{deleteLookupTargetURL, deleteLookupTargetURL, "https://remote.social/notes/2"} {
		notification := model.NewNotification()
		notification.UserID = primitive.NewObjectID()
		notification.ObjectURL = objectURL
		require.NoError(t, session.Collection("Notification").Save(&notification, "Fixture"))
	}

	require.NoError(t, service.DeleteAllByObjectURL(session, deleteLookupTargetURL, "Test"))

	found, err := service.HasObjectURL(session, deleteLookupTargetURL)
	require.NoError(t, err)
	require.False(t, found)

	found, err = service.HasObjectURL(session, "https://remote.social/notes/2")
	require.NoError(t, err)
	require.True(t, found)
}

// TestNewsFeed_DeleteByURL verifies that every User's NewsItems with the URL are deleted, and no other
func TestNewsFeed_DeleteByURL(t *testing.T) {

	_, session := newReplicaSetSession(t)
	service := NewNewsFeed()

	for _, url := range []string{deleteLookupTargetURL, deleteLookupTargetURL, "https://remote.social/notes/2"} {
		newsItem := model.NewNewsItem()
		newsItem.UserID = primitive.NewObjectID()
		newsItem.URL = url
		require.NoError(t, session.Collection("NewsFeed").Save(&newsItem, "Fixture"))
	}

	require.NoError(t, service.DeleteByURL(session, deleteLookupTargetURL, "Test"))

	found, err := service.HasURL(session, deleteLookupTargetURL)
	require.NoError(t, err)
	require.False(t, found)

	found, err = service.HasURL(session, "https://remote.social/notes/2")
	require.NoError(t, err)
	require.True(t, found)
}

// TestActivityStream_CacheHolders verifies that the copy stored for everyone counts, and a private
// copy counts only when its actor is a User on this Domain
func TestActivityStream_CacheHolders(t *testing.T) {

	server, session := newReplicaSetSession(t)

	userService := NewUser()
	service := NewActivityStream()
	service.userService = &userService
	service.getCommonDatabase = func() data.Server { return server }

	// One User on this Domain
	user := model.NewUser()
	require.NoError(t, session.Collection("User").Save(&user, "Fixture"))

	saveCopy := func(url string, actorID primitive.ObjectID) {
		value := ascache.NewValue()
		value.URLs = sliceof.String{url}
		value.ActorID = actorID
		value.Object = mapof.Any{"id": url, "type": "Note"}
		require.NoError(t, session.Collection("Document").Save(&value, "Fixture"))
	}

	// A private copy for a User on another Domain does not count
	privateURL := "https://remote.social/notes/private"
	saveCopy(privateURL, primitive.NewObjectID())

	holders, err := service.CacheHolders(session, privateURL)
	require.NoError(t, err)
	require.Empty(t, holders)

	// A private copy for a User on this Domain does
	saveCopy(privateURL, user.UserID)

	holders, err = service.CacheHolders(session, privateURL)
	require.NoError(t, err)
	require.Equal(t, []primitive.ObjectID{user.UserID}, holders)

	// The copy stored for everyone does too
	saveCopy(deleteLookupTargetURL, primitive.NilObjectID)

	holders, err = service.CacheHolders(session, deleteLookupTargetURL)
	require.NoError(t, err)
	require.Equal(t, []primitive.ObjectID{primitive.NilObjectID}, holders)

	// An empty URL names nothing
	holders, err = service.CacheHolders(session, "")
	require.NoError(t, err)
	require.Empty(t, holders)
}

// TestActivityStream_InDomainTransaction verifies that the shared cache answers inside a transaction
// on a Domain's database, and that the transaction still holds the Domain's own writes
func TestActivityStream_InDomainTransaction(t *testing.T) {

	// Each database has its own client, as the shared database and a Domain's database do in production
	common := mongodb.NewServer(newDomainTestDatabase(t))
	domain := mongodb.NewServer(newDomainTestDatabase(t))

	userService := NewUser()
	service := NewActivityStream()
	service.userService = &userService
	service.getCommonDatabase = func() data.Server { return common }

	// One copy cached for everyone, and one User, so neither collection is created inside the transaction
	commonSession, err := common.Session(context.Background())
	require.NoError(t, err)

	value := ascache.NewValue()
	value.URLs = sliceof.String{deleteLookupTargetURL}
	value.Object = mapof.Any{"id": deleteLookupTargetURL, "type": "Note"}
	require.NoError(t, commonSession.Collection("Document").Save(&value, "Fixture"))

	domainSession, err := domain.Session(context.Background())
	require.NoError(t, err)

	existing := model.NewUser()
	require.NoError(t, domainSession.Collection("User").Save(&existing, "Fixture"))

	// Read the cache three ways inside the transaction, write one User, then roll everything back
	rolledBack := errors.New("rolling back on purpose")
	written := model.NewUser()

	var holders []primitive.ObjectID
	var holdersErr error
	var copies []ascache.Value
	var copiesErr error
	ranged := 0

	_, err = domain.WithTransaction(context.Background(), func(session data.Session) (any, error) {

		holders, holdersErr = service.CacheHolders(session, deleteLookupTargetURL)
		copies, copiesErr = service.CachedCopies(session.Context(), deleteLookupTargetURL)

		for range service.Range(session.Context(), primitive.NilObjectID, exp.Equal("urls", deleteLookupTargetURL)) {
			ranged++
		}

		if err := session.Collection("User").Save(&written, "Fixture"); err != nil {
			return nil, err
		}

		return nil, rolledBack
	})

	// The transaction ended with the planned rollback, and nothing else
	require.ErrorIs(t, err, rolledBack)

	// Every read of the cache found the copy
	require.NoError(t, holdersErr)
	require.Equal(t, []primitive.ObjectID{primitive.NilObjectID}, holders)

	require.NoError(t, copiesErr)
	require.Len(t, copies, 1)
	require.True(t, copies[0].ActorID.IsZero())

	require.Equal(t, 1, ranged)

	// The Domain's write was inside the transaction, so the rollback removed it
	count, err := domainSession.Collection("User").Count(exp.Equal("_id", written.UserID))
	require.NoError(t, err)
	require.Zero(t, count)
}

// TestUser_ExistingIDs verifies that only the IDs of live Users on this Domain are returned
func TestUser_ExistingIDs(t *testing.T) {

	_, session := newReplicaSetSession(t)
	service := NewUser()

	user := model.NewUser()
	require.NoError(t, session.Collection("User").Save(&user, "Fixture"))

	deleted := model.NewUser()
	require.NoError(t, session.Collection("User").Save(&deleted, "Fixture"))
	require.NoError(t, session.Collection("User").Delete(&deleted, "Fixture"))

	result, err := service.ExistingIDs(session, []primitive.ObjectID{user.UserID, deleted.UserID, primitive.NewObjectID()})
	require.NoError(t, err)
	require.Equal(t, []primitive.ObjectID{user.UserID}, result)

	result, err = service.ExistingIDs(session, nil)
	require.NoError(t, err)
	require.Empty(t, result)
}

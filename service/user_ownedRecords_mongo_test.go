package service

import (
	"context"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// userOwnedRemover removes every record of one kind for a User
type userOwnedRemover func(session data.Session, userID primitive.ObjectID) error

// TestDeleteByUserID_RemovesOnlyThatUsersRecords stores two Users' records in each collection that gained a
// DeleteByUserID, deletes one User's, and requires the other User's records to be untouched
func TestDeleteByUserID_RemovesOnlyThatUsersRecords(t *testing.T) {

	// check stores one live record for each of two Users, removes the first User's, and checks both
	check := func(collection string, softDelete bool, remove userOwnedRemover) func(t *testing.T) {

		return func(t *testing.T) {

			database := newDomainTestDatabase(t)
			session := newOAuthClientSession(t, database)

			alice := primitive.NewObjectID()
			bob := primitive.NewObjectID()
			aliceRecord := insertUserOwnedRecord(t, database, collection, alice)
			bobRecord := insertUserOwnedRecord(t, database, collection, bob)

			require.NoError(t, remove(session, alice))

			// The removed record is gone, or a tombstone where the service keeps one
			stored, found := loadRawRecord(t, database, collection, aliceRecord)

			if softDelete {
				require.True(t, found, "a soft delete keeps the record")
				require.NotZero(t, stored["deleteDate"], "the record is marked deleted")
			} else {
				require.False(t, found, "a hard delete removes the record")
			}

			// Bob's record is untouched
			stored, found = loadRawRecord(t, database, collection, bobRecord)
			require.True(t, found)
			require.EqualValues(t, 0, stored["deleteDate"], "another User's record is not deleted")
		}
	}

	t.Run("Bookmark", check("Bookmark", false, func(session data.Session, userID primitive.ObjectID) error {
		return (&Bookmark{}).DeleteByUserID(session, userID, "test")
	}))

	t.Run("InboxActivity", check("Inbox", false, func(session data.Session, userID primitive.ObjectID) error {
		return (&Inbox{}).DeleteByUserID(session, userID, "test")
	}))

	t.Run("Import", check("Import", false, func(session data.Session, userID primitive.ObjectID) error {
		return (&Import{importItemService: &ImportItem{}}).DeleteByUserID(session, userID)
	}))

	t.Run("ImportItem", check("ImportItem", false, func(session data.Session, userID primitive.ObjectID) error {
		return (&Import{importItemService: &ImportItem{}}).DeleteByUserID(session, userID)
	}))

	t.Run("RuleSuppression", check("RuleSuppression", false, func(session data.Session, userID primitive.ObjectID) error {
		return (&RuleSuppression{}).DeleteByUserID(session, userID)
	}))

	t.Run("KeyPackage", check("KeyPackage", true, func(session data.Session, userID primitive.ObjectID) error {
		return (&KeyPackage{}).DeleteByUserID(session, userID, "test")
	}))

	t.Run("Object", check("Object", true, func(session data.Session, userID primitive.ObjectID) error {
		return (&Object{}).DeleteByUserID(session, userID, "test")
	}))

	t.Run("OAuthUserToken", check("OAuthUserToken", true, func(session data.Session, userID primitive.ObjectID) error {
		return (&OAuthUserToken{}).DeleteByUserID(session, userID, "test")
	}))
}

// TestRuleSuppression_DeleteByUserID_RefusesTheDomainTier confirms that the zero UserID deletes no domain-tier suppression
func TestRuleSuppression_DeleteByUserID_RefusesTheDomainTier(t *testing.T) {

	database := newDomainTestDatabase(t)
	session := newOAuthClientSession(t, database)

	domainRecord := insertUserOwnedRecord(t, database, "RuleSuppression", primitive.NilObjectID)

	require.Error(t, (&RuleSuppression{}).DeleteByUserID(session, primitive.NilObjectID))

	_, found := loadRawRecord(t, database, "RuleSuppression", domainRecord)
	require.True(t, found, "the domain tier's suppression survives")
}

// TestIdentity_ReleaseFromUser returns a deleted User's Identity to the guests, and deletes one left with no identifier
func TestIdentity_ReleaseFromUser(t *testing.T) {

	t.Run("KeepsTheIdentifiers", func(t *testing.T) {

		database := newDomainTestDatabase(t)
		session := newOAuthClientSession(t, database)

		userID := primitive.NewObjectID()
		identityID := insertRawRecord(t, database, "Identity", bson.M{"userId": userID, "emailAddress": "alice@example.com", "privilegeIds": bson.A{"abc"}})

		require.NoError(t, (&Identity{}).ReleaseFromUser(session, userID, "test"))

		stored, found := loadRawRecord(t, database, "Identity", identityID)
		require.True(t, found)
		require.NotContains(t, stored, "userId", "the Identity no longer names the User")
		require.Equal(t, "alice@example.com", stored["emailAddress"], "the person can still sign in as a guest")
		require.EqualValues(t, 0, stored["deleteDate"])
	})

	t.Run("DeletesAnEmptyIdentity", func(t *testing.T) {

		database := newDomainTestDatabase(t)
		session := newOAuthClientSession(t, database)

		userID := primitive.NewObjectID()
		identityID := insertRawRecord(t, database, "Identity", bson.M{"userId": userID})

		require.NoError(t, (&Identity{}).ReleaseFromUser(session, userID, "test"))

		stored, found := loadRawRecord(t, database, "Identity", identityID)
		require.True(t, found)
		require.NotZero(t, stored["deleteDate"], "an Identity with no identifier is useless to a guest")
	})

	t.Run("NoIdentity", func(t *testing.T) {

		database := newDomainTestDatabase(t)
		session := newOAuthClientSession(t, database)

		require.NoError(t, (&Identity{}).ReleaseFromUser(session, primitive.NewObjectID(), "test"))
	})

	t.Run("ZeroUserID", func(t *testing.T) {

		database := newDomainTestDatabase(t)
		session := newOAuthClientSession(t, database)

		require.Error(t, (&Identity{}).ReleaseFromUser(session, primitive.NilObjectID, "test"))
	})
}

// TestStream_ClearAttributedTo removes a User's ID from the Streams they wrote, keeps the byline, and leaves others alone
func TestStream_ClearAttributedTo(t *testing.T) {

	database := newDomainTestDatabase(t)
	session := newOAuthClientSession(t, database)

	alice := primitive.NewObjectID()
	bob := primitive.NewObjectID()

	aliceStream := insertRawRecord(t, database, "Stream", bson.M{"attributedTo": bson.M{"userId": alice, "name": "Alice", "profileUrl": "https://example.com/@alice"}})
	bobStream := insertRawRecord(t, database, "Stream", bson.M{"attributedTo": bson.M{"userId": bob, "name": "Bob"}})

	require.NoError(t, (&Stream{}).ClearAttributedTo(session, alice))

	stored, found := loadRawRecord(t, database, "Stream", aliceStream)
	require.True(t, found, "the Stream survives its author")

	byline := stored["attributedTo"].(bson.M)
	require.NotContains(t, byline, "userId")
	require.Equal(t, "Alice", byline["name"], "the byline stays")
	require.Equal(t, "https://example.com/@alice", byline["profileUrl"])

	stored, _ = loadRawRecord(t, database, "Stream", bobStream)
	require.Equal(t, bob, stored["attributedTo"].(bson.M)["userId"], "another User's Stream is untouched")

	// RULE: The zero UserID is refused
	require.Error(t, (&Stream{}).ClearAttributedTo(session, primitive.NilObjectID))
}

// TestUserDelete_RemovesEveryNewlyOwnedRecord runs Delete against one record of each kind it now removes, and
// confirms that the owner's records go, their Identity and outside Streams stay, and another User's are untouched
func TestUserDelete_RemovesEveryNewlyOwnedRecord(t *testing.T) {

	database := newDomainTestDatabase(t)
	session := newOAuthClientSession(t, database)
	service := newUserDeleteTestService()

	owner := model.NewUser()
	owner.Username = "owner"
	owner.ProfileURL = "https://example.test/@owner"
	require.NoError(t, session.Collection("User").Save(&owner, "test setup"))

	other := primitive.NewObjectID()

	// collection name => TRUE when the service keeps a tombstone
	kinds := map[string]bool{
		"OAuthUserToken":   true,
		"PushSubscription": false,
		"Privilege":        true,
		"Product":          true,
		"MerchantAccount":  true,
		"Circle":           true,
		"Notification":     true,
		"Bookmark":         false,
		"KeyPackage":       true,
		"Inbox":            false,
		"Object":           true,
		"Import":           false,
		"RuleSuppression":  false,
	}

	owned := map[string]primitive.ObjectID{}
	others := map[string]primitive.ObjectID{}

	// A Privilege always names the member it was granted to
	memberID := insertRawRecord(t, database, "Identity", bson.M{"emailAddress": "member@example.test"})

	for collection := range kinds {
		owned[collection] = insertRawRecord(t, database, collection, bson.M{"userId": owner.UserID, "identityId": memberID})
		others[collection] = insertRawRecord(t, database, collection, bson.M{"userId": other, "identityId": memberID})
	}

	identityID := insertRawRecord(t, database, "Identity", bson.M{"userId": owner.UserID, "emailAddress": "owner@example.test"})
	streamID := insertRawRecord(t, database, "Stream", bson.M{"parentId": primitive.NewObjectID(), "attributedTo": bson.M{"userId": owner.UserID, "name": "Owner"}})

	require.NoError(t, service.Delete(session, &owner, "test"))

	for collection, softDelete := range kinds {

		stored, found := loadRawRecord(t, database, collection, owned[collection])

		if softDelete {
			require.True(t, found, collection)
			require.NotZero(t, stored["deleteDate"], "%s: the owner's record is deleted", collection)
		} else {
			require.False(t, found, "%s: the owner's record is removed", collection)
		}

		stored, found = loadRawRecord(t, database, collection, others[collection])
		require.True(t, found, collection)
		require.EqualValues(t, 0, stored["deleteDate"], "%s: another User's record is untouched", collection)
	}

	// The person stays, as a guest
	stored, found := loadRawRecord(t, database, "Identity", identityID)
	require.True(t, found)
	require.NotContains(t, stored, "userId")
	require.EqualValues(t, 0, stored["deleteDate"])

	// A Stream outside the profile stays, with its byline and without the User's ID
	stored, found = loadRawRecord(t, database, "Stream", streamID)
	require.True(t, found)
	require.EqualValues(t, 0, stored["deleteDate"])
	require.NotContains(t, stored["attributedTo"], "userId")
	require.Equal(t, "Owner", stored["attributedTo"].(bson.M)["name"])
}

// insertUserOwnedRecord stores a live record that belongs to the User, and returns its ID
func insertUserOwnedRecord(t *testing.T, database *mongo.Database, collection string, userID primitive.ObjectID) primitive.ObjectID {
	t.Helper()
	return insertRawRecord(t, database, collection, bson.M{"userId": userID})
}

// insertRawRecord stores a saved, live record with the provided values, and returns its ID
func insertRawRecord(t *testing.T, database *mongo.Database, collection string, record bson.M) primitive.ObjectID {

	t.Helper()

	recordID := primitive.NewObjectID()
	record["_id"] = recordID
	record["createDate"] = time.Now().UnixMilli()
	record["deleteDate"] = int64(0)

	_, err := database.Collection(collection).InsertOne(context.Background(), record)
	require.NoError(t, err)

	return recordID
}

// loadRawRecord reads one record back as a plain map, and reports whether it exists
func loadRawRecord(t *testing.T, database *mongo.Database, collection string, recordID primitive.ObjectID) (bson.M, bool) {

	t.Helper()

	result := bson.M{}
	err := database.Collection(collection).FindOne(context.Background(), bson.M{"_id": recordID}).Decode(&result)

	if err == mongo.ErrNoDocuments {
		return nil, false
	}

	require.NoError(t, err)
	return result, true
}

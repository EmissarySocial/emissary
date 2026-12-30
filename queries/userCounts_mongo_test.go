package queries

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/tools/mongotest"
	"github.com/benpate/data"
	mockdb "github.com/benpate/data-mock"
	mongodb "github.com/benpate/data-mongo"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// newUserCountsTest returns a throwaway database on the local replica set, with one stored User
// whose three counts are all 5, and a Following and a Rule that belong to them
func newUserCountsTest(t *testing.T) (*mongo.Database, data.Session, primitive.ObjectID) {

	t.Helper()

	mongotest.RequireReplicaSet(t, followersTestConnection)

	session := newFollowersTestSession(t)
	users := mongoCollection(session.Collection("User"))
	userID := primitive.NewObjectID()

	_, err := users.InsertOne(context.Background(), bson.M{"_id": userID, "followerCount": 5, "followingCount": 5, "ruleCount": 5, "deleteDate": 0})
	require.NoError(t, err)

	insertTestFollower(t, session, "User", userID, "ACTIVITYPUB", 0)

	for _, name := range []string{"Following", "Rule"} {
		_, err := users.Database().Collection(name).InsertOne(context.Background(), bson.M{"_id": primitive.NewObjectID(), "userId": userID, "deleteDate": 0})
		require.NoError(t, err)
	}

	return users.Database(), session, userID
}

// TestSetCounts_InTransaction confirms that each count is part of the caller's transaction: it does
// not wait for a User the transaction has written, and it is undone by a rollback
func TestSetCounts_InTransaction(t *testing.T) {

	check := func(field string, collection string, set func(data.Collection, data.Collection, primitive.ObjectID) error) func(*testing.T) {

		return func(t *testing.T) {

			database, session, userID := newUserCountsTest(t)
			rollback := errors.New("rollback")

			// The deadline ends a write that waits for its own caller
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			_, err := mongodb.NewServer(database).WithTransaction(ctx, func(txn data.Session) (any, error) {

				// User.Save and User.Delete write the User in the same transaction
				if err := RawUpdate(txn.Context(), txn.Collection("User"), nil, bson.M{"$set": bson.M{"displayName": "Changed"}}); err != nil {
					return nil, err
				}

				if err := set(txn.Collection("User"), txn.Collection(collection), userID); err != nil {
					return nil, err
				}

				return nil, rollback
			})

			require.ErrorIs(t, err, rollback)
			require.Equal(t, 5, readUserCount(t, session, userID, field), "a rollback leaves the count alone")

			// Outside a transaction, the count is stored at once
			require.NoError(t, set(session.Collection("User"), session.Collection(collection), userID))
			require.Equal(t, 1, readUserCount(t, session, userID, field))
		}
	}

	t.Run("followers", check("followerCount", "Follower", SetFollowersCount))
	t.Run("following", check("followingCount", "Following", SetFollowingCount))
	t.Run("rules", check("ruleCount", "Rule", SetRuleCount))
}

// TestClaimUserCounts verifies which Users can be claimed
func TestClaimUserCounts(t *testing.T) {

	database, session, userID := newUserCountsTest(t)
	users := session.Collection("User")

	claimed, err := ClaimUserCounts(users, userID)
	require.NoError(t, err)
	require.True(t, claimed)

	// A User who does not exist is not claimed, and is not created
	missing := primitive.NewObjectID()
	claimed, err = ClaimUserCounts(users, missing)
	require.NoError(t, err)
	require.False(t, claimed)

	total, err := database.Collection("User").CountDocuments(context.Background(), bson.M{"_id": missing})
	require.NoError(t, err)
	require.Zero(t, total)

	// A deleted User is not claimed, and is not changed
	_, err = database.Collection("User").UpdateOne(context.Background(), bson.M{"_id": userID}, bson.M{"$set": bson.M{"deleteDate": 1, "followerCount": 5}})
	require.NoError(t, err)

	claimed, err = ClaimUserCounts(users, userID)
	require.NoError(t, err)
	require.False(t, claimed)
	require.Equal(t, 5, readUserCount(t, session, userID, "followerCount"))

	// Only MongoDB can run the claim
	memory, err := mockdb.New().Session(context.Background())
	require.NoError(t, err)
	_, err = ClaimUserCounts(memory.Collection("User"), userID)
	require.Error(t, err)
}

// TestClaimUserCounts_Conflicts confirms that a newer recount waits for an older one that has not
// committed, even when the number it would store is already there
func TestClaimUserCounts_Conflicts(t *testing.T) {

	database, session, userID := newUserCountsTest(t)
	server := mongodb.NewServer(database)

	// The stored count is 1 and two Followers exist, so the older recount will store 2.  It is an
	// int64, as an earlier recount leaves it, because another number type would count as a change.
	insertTestFollower(t, session, "User", userID, "ACTIVITYPUB", 0)
	users := database.Collection("User")
	_, err := users.UpdateOne(context.Background(), bson.M{"_id": userID}, bson.M{"$set": bson.M{"followerCount": int64(1)}})
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	recount := func(txn data.Session) error {

		if _, err := ClaimUserCounts(txn.Collection("User"), userID); err != nil {
			return err
		}

		return SetFollowersCount(txn.Collection("User"), txn.Collection("Follower"), userID)
	}

	newer := make(chan error, 1)
	started := false

	_, err = server.WithTransaction(ctx, func(txn data.Session) (any, error) {

		if err := recount(txn); err != nil {
			return nil, err
		}

		if started {
			return nil, nil
		}

		started = true

		// Before the older recount commits, a Follower leaves and a second server counts 1
		if _, err := database.Collection("Follower").DeleteOne(context.Background(), bson.M{"parentId": userID}); err != nil {
			return nil, err
		}

		go func() {
			_, err := server.WithTransaction(ctx, func(txn data.Session) (any, error) {
				return nil, recount(txn)
			})
			newer <- err
		}()

		// Give the newer recount time to finish first, which is what the claim prevents
		time.Sleep(500 * time.Millisecond)
		return nil, nil
	})

	require.NoError(t, err)
	require.NoError(t, <-newer)
	require.Equal(t, 1, readUserCount(t, session, userID, "followerCount"), "the newer count is the one that stays")
}

// readUserCount returns one of the counts stored on a User
func readUserCount(t *testing.T, session data.Session, userID primitive.ObjectID, field string) int {

	t.Helper()

	result := bson.M{}
	require.NoError(t, mongoCollection(session.Collection("User")).FindOne(context.Background(), bson.M{"_id": userID}).Decode(&result))

	switch count := result[field].(type) {
	case int32:
		return int(count)
	case int64:
		return int(count)
	}

	require.Fail(t, "count is not a number", field)
	return 0
}

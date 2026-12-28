package queries

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	mockdb "github.com/benpate/data-mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestClaimSigninLockoutNotice verifies which stored notice dates a claim can move, against a real
// MongoDB, because the conditional update is the whole subject
func TestClaimSigninLockoutNotice(t *testing.T) {

	session := newFollowersTestSession(t)
	collection := mongoCollection(session.Collection("User"))
	require.NotNil(t, collection)

	insert := func(fields bson.M) primitive.ObjectID {
		userID := primitive.NewObjectID()
		fields["_id"] = userID
		_, err := collection.InsertOne(context.Background(), fields)
		require.NoError(t, err)
		return userID
	}

	noticeDate := func(userID primitive.ObjectID) any {
		stored := bson.M{}
		require.NoError(t, collection.FindOne(context.Background(), bson.M{"_id": userID}).Decode(&stored))
		return stored["signinLockoutNoticeDate"]
	}

	t.Run("a record that never held the field is claimed", func(t *testing.T) {
		userID := insert(bson.M{"deleteDate": 0, "displayName": "Sarah"})

		claimed, err := ClaimSigninLockoutNotice(session, userID, 2000, 1000)
		require.NoError(t, err)
		require.True(t, claimed)
		require.Equal(t, int64(2000), noticeDate(userID))

		// Nothing else on the record changes
		stored := bson.M{}
		require.NoError(t, collection.FindOne(context.Background(), bson.M{"_id": userID}).Decode(&stored))
		require.Equal(t, "Sarah", stored["displayName"])
	})

	t.Run("a notice inside the window is not claimed again", func(t *testing.T) {
		userID := insert(bson.M{"deleteDate": 0, "signinLockoutNoticeDate": int64(1500)})

		claimed, err := ClaimSigninLockoutNotice(session, userID, 2000, 1000)
		require.NoError(t, err)
		require.False(t, claimed)
		require.Equal(t, int64(1500), noticeDate(userID))
	})

	t.Run("a notice at the cutoff is still inside the window", func(t *testing.T) {
		userID := insert(bson.M{"deleteDate": 0, "signinLockoutNoticeDate": int64(1000)})

		claimed, err := ClaimSigninLockoutNotice(session, userID, 2000, 1000)
		require.NoError(t, err)
		require.False(t, claimed)
	})

	t.Run("a notice older than the window is claimed", func(t *testing.T) {
		userID := insert(bson.M{"deleteDate": 0, "signinLockoutNoticeDate": int64(999)})

		claimed, err := ClaimSigninLockoutNotice(session, userID, 2000, 1000)
		require.NoError(t, err)
		require.True(t, claimed)
		require.Equal(t, int64(2000), noticeDate(userID))
	})

	t.Run("a deleted User is never claimed", func(t *testing.T) {
		userID := insert(bson.M{"deleteDate": int64(1794200000000)})

		claimed, err := ClaimSigninLockoutNotice(session, userID, 2000, 1000)
		require.NoError(t, err)
		require.False(t, claimed)
	})

	t.Run("a missing User is never claimed", func(t *testing.T) {
		claimed, err := ClaimSigninLockoutNotice(session, primitive.NewObjectID(), 2000, 1000)
		require.NoError(t, err)
		require.False(t, claimed)
	})

	t.Run("eight servers at once claim one notice", func(t *testing.T) {
		userID := insert(bson.M{"deleteDate": 0})

		var claims atomic.Int32
		var errs atomic.Int32
		var wait sync.WaitGroup

		for range 8 {
			wait.Go(func() {
				claimed, err := ClaimSigninLockoutNotice(session, userID, 2000, 1000)
				if err != nil {
					errs.Add(1)
				}
				if claimed {
					claims.Add(1)
				}
			})
		}

		wait.Wait()
		require.Zero(t, errs.Load())
		require.Equal(t, int32(1), claims.Load())
	})
}

// TestClaimSigninLockoutNotice_RefusesOtherCollections verifies that a session that is not
// MongoDB is refused rather than claiming nothing silently
func TestClaimSigninLockoutNotice_RefusesOtherCollections(t *testing.T) {

	session, err := mockdb.New().Session(context.Background())
	require.NoError(t, err)

	claimed, err := ClaimSigninLockoutNotice(session, primitive.NewObjectID(), 2000, 1000)
	require.Error(t, err)
	require.False(t, claimed)
}

package service

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	querysync "github.com/EmissarySocial/emissary/queries/sync"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestNewsFeed_RangePurgeable selects only this Following's items read before the purge date, against a real MongoDB
func TestNewsFeed_RangePurgeable(t *testing.T) {

	database := newDomainTestDatabase(t)
	require.NoError(t, querysync.NewsFeed(context.Background(), database))
	session := newOAuthClientSession(t, database)
	service := &NewsFeed{}

	following := model.NewFollowing()
	following.UserID = primitive.NewObjectID()
	following.URL = "https://remote.example/@alice"
	following.PurgeDuration = 7

	other := model.NewFollowing()
	other.UserID = following.UserID
	other.URL = "https://remote.example/@bob"

	day := int64(24 * 60 * 60)
	now := time.Now().Unix()

	// save stores an item the way a Following delivers it, with the given readDate
	save := func(source model.Following, readDate int64) primitive.ObjectID {
		item := model.NewNewsItem()
		item.UserID = source.UserID
		item.URL = "https://remote.example/notes/" + primitive.NewObjectID().Hex()
		item.FollowingID = source.FollowingID
		item.AddReference(source.Origin(model.OriginTypePrimary))
		item.ReadDate = readDate
		require.NoError(t, service.collection(session).Save(&item, "test"))
		return item.NewsItemID
	}

	stale := save(following, now-30*day) // Read a month ago: purged
	save(following, now-1*day)           // Read yesterday: kept
	save(following, math.MaxInt64)       // Unread: kept
	save(other, now-30*day)              // Another Following's: kept

	items, err := service.RangePurgeable(session, &following)
	require.NoError(t, err)

	found := []primitive.ObjectID{}
	for item := range items {
		found = append(found, item.NewsItemID)
	}

	require.Equal(t, []primitive.ObjectID{stale}, found)

	// The filter is served by the userId + origin.followingId index, not a collection scan
	var explain bson.M
	err = database.RunCommand(context.Background(), bson.D{
		{Key: "explain", Value: bson.D{
			{Key: "find", Value: "NewsFeed"},
			{Key: "filter", Value: bson.M{
				"userId":             following.UserID,
				"origin.followingId": following.FollowingID,
				"readDate":           bson.M{"$gt": 0, "$lt": now - 7*day},
				"deleteDate":         0,
			}},
		}},
	}).Decode(&explain)
	require.NoError(t, err)
	require.Contains(t, bsonString(explain["queryPlanner"]), "idx_NewsFeed_User_Following")
}

// bsonString renders a decoded BSON value as extended JSON, for searching
func bsonString(value any) string {
	result, _ := bson.MarshalExtJSON(bson.M{"value": value}, false, false) // A failure leaves "", which the caller's Contains then reports
	return string(result)
}

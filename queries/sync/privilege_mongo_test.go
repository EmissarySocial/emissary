package sync

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// insertTestPrivilege writes one raw Privilege document, bypassing the service layer.  An empty
// remotePurchaseID leaves the field out, as the model's omitzero tag does.
func insertTestPrivilege(t *testing.T, database *mongo.Database, remotePurchaseID string, createDate int64, deleteDate int64) primitive.ObjectID {

	t.Helper()

	privilegeID := primitive.NewObjectID()

	document := bson.M{
		"_id":        privilegeID,
		"createDate": createDate,
		"deleteDate": deleteDate,
	}

	if remotePurchaseID != "" {
		document["remotePurchaseId"] = remotePurchaseID
	}

	_, err := database.Collection("Privilege").InsertOne(context.Background(), document)
	require.NoError(t, err)

	return privilegeID
}

// livePrivilegeIDs returns the IDs of every live Privilege in the test database
func livePrivilegeIDs(t *testing.T, database *mongo.Database) []primitive.ObjectID {

	t.Helper()

	cursor, err := database.Collection("Privilege").Find(context.Background(), bson.M{"deleteDate": 0})
	require.NoError(t, err)

	records := make([]struct {
		PrivilegeID primitive.ObjectID `bson:"_id"`
	}, 0)

	require.NoError(t, cursor.All(context.Background(), &records))

	result := make([]primitive.ObjectID, 0, len(records))

	for _, record := range records {
		result = append(result, record.PrivilegeID)
	}

	return result
}

// TestPrivilege_KeepsTheOldestPurchaseAndBuildsTheIndex confirms that duplicate purchases are
// soft-deleted down to the oldest, and that the unique index then builds
func TestPrivilege_KeepsTheOldestPurchaseAndBuildsTheIndex(t *testing.T) {

	database := newResponseTestDatabase(t)
	ctx := context.Background()

	// Three grants of one purchase, and unrelated records that must survive
	newer := insertTestPrivilege(t, database, "cs_test_1", 3, 0)
	oldest := insertTestPrivilege(t, database, "cs_test_1", 1, 0)
	middle := insertTestPrivilege(t, database, "cs_test_1", 2, 0)
	revoked := insertTestPrivilege(t, database, "cs_test_1", 0, 99)
	other := insertTestPrivilege(t, database, "sub_test_2", 1, 0)
	circleOne := insertTestPrivilege(t, database, "", 1, 0)
	circleTwo := insertTestPrivilege(t, database, "", 1, 0)

	require.NoError(t, Privilege(ctx, database))

	live := livePrivilegeIDs(t, database)
	require.ElementsMatch(t, []primitive.ObjectID{oldest, other, circleOne, circleTwo}, live)
	require.NotContains(t, live, newer)
	require.NotContains(t, live, middle)
	require.NotContains(t, live, revoked, "a revoked grant stays revoked")

	// The displaced records are soft-deleted, not removed
	count, err := database.Collection("Privilege").CountDocuments(ctx, bson.M{"remotePurchaseId": "cs_test_1"})
	require.NoError(t, err)
	require.Equal(t, int64(4), count)

	exists, err := indexExists(ctx, database.Collection("Privilege"), privilegePurchaseUniqueIndex)
	require.NoError(t, err)
	require.True(t, exists, "the unique index must build once duplicates are gone")
}

// TestPrivilege_UniqueIndexRefusesASecondLivePurchase confirms that the index refuses a second live
// grant of one purchase, and allows a deleted one or a Privilege with no purchase
func TestPrivilege_UniqueIndexRefusesASecondLivePurchase(t *testing.T) {

	database := newResponseTestDatabase(t)
	ctx := context.Background()

	require.NoError(t, Privilege(ctx, database))

	insertTestPrivilege(t, database, "cs_test_1", 1, 0)
	insertTestPrivilege(t, database, "cs_test_1", 2, 99)
	insertTestPrivilege(t, database, "", 1, 0)
	insertTestPrivilege(t, database, "", 2, 0)

	_, err := database.Collection("Privilege").InsertOne(ctx, bson.M{
		"_id":              primitive.NewObjectID(),
		"remotePurchaseId": "cs_test_1",
		"deleteDate":       0,
	})

	require.True(t, mongo.IsDuplicateKeyError(err), "a second live grant of one purchase is refused")

	// An empty string is not a purchase, so it is outside the index
	_, err = database.Collection("Privilege").InsertOne(ctx, bson.M{"_id": primitive.NewObjectID(), "remotePurchaseId": "", "deleteDate": 0})
	require.NoError(t, err)

	_, err = database.Collection("Privilege").InsertOne(ctx, bson.M{"_id": primitive.NewObjectID(), "remotePurchaseId": "", "deleteDate": 0})
	require.NoError(t, err)
}

// TestPrivilegeGroup_DisplacedPrivilegeIDs pins the survivor: the oldest, with ties going to the lower ID
func TestPrivilegeGroup_DisplacedPrivilegeIDs(t *testing.T) {

	low, err := primitive.ObjectIDFromHex("000000000000000000000001")
	require.NoError(t, err)

	high, err := primitive.ObjectIDFromHex("000000000000000000000002")
	require.NoError(t, err)

	older := primitive.NewObjectID()

	t.Run("Empty", func(t *testing.T) {
		require.Empty(t, privilegeGroup{}.displacedPrivilegeIDs())
	})

	t.Run("Single", func(t *testing.T) {
		group := privilegeGroup{Privileges: []privilegeRecord{{PrivilegeID: low, CreateDate: 1}}}
		require.Empty(t, group.displacedPrivilegeIDs())
	})

	t.Run("TiesGoToTheLowerID", func(t *testing.T) {
		group := privilegeGroup{Privileges: []privilegeRecord{
			{PrivilegeID: high, CreateDate: 5},
			{PrivilegeID: low, CreateDate: 5},
		}}
		require.Equal(t, []primitive.ObjectID{high}, group.displacedPrivilegeIDs())
	})

	t.Run("OldestWins", func(t *testing.T) {
		group := privilegeGroup{Privileges: []privilegeRecord{
			{PrivilegeID: low, CreateDate: 5},
			{PrivilegeID: older, CreateDate: 1},
			{PrivilegeID: high, CreateDate: 3},
		}}
		require.ElementsMatch(t, []primitive.ObjectID{low, high}, group.displacedPrivilegeIDs())
	})
}

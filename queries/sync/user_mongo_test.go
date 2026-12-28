package sync

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// These tests drive the primary-user index against a REAL MongoDB, because what they guard is
// Mongo's own behavior: whether the unique index refuses a second primary user, and what its partial filter excludes.

// TestUserPrimaryIndex_OneLivePrimary confirms that a domain holds one live primary user, that any number
// of other Users are unaffected, and that a deleted primary user releases the flag.
func TestUserPrimaryIndex_OneLivePrimary(t *testing.T) {

	database := newResponseTestDatabase(t)
	collection := database.Collection("User")

	require.NoError(t, User(context.Background(), database))

	// One primary user, and any number of Users who are not
	_, err := insertUser(t, collection, true, 0)
	require.NoError(t, err)

	for range 3 {
		_, err := insertUser(t, collection, false, 0)
		require.NoError(t, err)
	}

	// RULE: A second live primary user is refused
	_, err = insertUser(t, collection, true, 0)
	require.True(t, mongo.IsDuplicateKeyError(err), "a second live primary user must be refused, not %v", err)

	// A deleted User keeps its flag without blocking anyone
	_, err = insertUser(t, collection, true, 999)
	require.NoError(t, err)
}

// TestUserPrimaryIndex_ClearBeforeSet confirms the order User.Save relies on: the old primary user is
// cleared before the new one is set, and the reverse order is refused.
func TestUserPrimaryIndex_ClearBeforeSet(t *testing.T) {

	database := newResponseTestDatabase(t)
	collection := database.Collection("User")

	require.NoError(t, User(context.Background(), database))

	oldPrimary, err := insertUser(t, collection, true, 0)
	require.NoError(t, err)

	newPrimary, err := insertUser(t, collection, false, 0)
	require.NoError(t, err)

	// Setting the new one first is refused while the old one holds the flag
	err = setPrimary(collection, newPrimary, true)
	require.True(t, mongo.IsDuplicateKeyError(err), "setting a second primary user must be refused, not %v", err)

	// Clearing the old one first lets the new one take it
	require.NoError(t, setPrimary(collection, oldPrimary, false))
	require.NoError(t, setPrimary(collection, newPrimary, true))

	count, err := collection.CountDocuments(context.Background(), bson.M{"isPrimary": true, "deleteDate": 0})
	require.NoError(t, err)
	require.Equal(t, int64(1), count)
}

// TestUserPrimaryIndex_TwoWritersRace races two writers that share nothing but the database, each
// making a different User primary, and confirms that exactly one of them wins every round.
func TestUserPrimaryIndex_TwoWritersRace(t *testing.T) {

	database := newResponseTestDatabase(t)
	ctx := context.Background()

	require.NoError(t, User(ctx, database))

	// The second writer gets its own client, as a second server would
	connectCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	otherClient, err := mongo.Connect(connectCtx, options.Client().ApplyURI(responseTestConnection))
	require.NoError(t, err)
	t.Cleanup(func() { _ = otherClient.Disconnect(context.Background()) })

	writers := []*mongo.Collection{
		database.Collection("User"),
		otherClient.Database(database.Name()).Collection("User"),
	}

	for range 20 {

		// Two Users, neither of them primary
		_, err := writers[0].UpdateMany(ctx, bson.M{}, bson.M{"$set": bson.M{"isPrimary": false}})
		require.NoError(t, err)

		candidates := make([]primitive.ObjectID, len(writers))
		for index := range writers {
			candidates[index], err = insertUser(t, writers[0], false, 0)
			require.NoError(t, err)
		}

		// Each writer makes its own candidate primary at the same moment
		results := make(chan error, len(writers))

		for index, writer := range writers {
			go func() {
				results <- setPrimary(writer, candidates[index], true)
			}()
		}

		successes := 0

		for range writers {

			err := <-results

			if err == nil {
				successes++
				continue
			}

			require.True(t, mongo.IsDuplicateKeyError(err), "the losing writer must see a duplicate key, not %v", err)
		}

		require.Equal(t, 1, successes, "exactly one writer must make its User primary")
	}
}

// insertUser writes one raw User document, with the unique fields every User index needs
func insertUser(t *testing.T, collection *mongo.Collection, isPrimary bool, deleteDate int64) (primitive.ObjectID, error) {

	t.Helper()

	userID := primitive.NewObjectID()

	_, err := collection.InsertOne(context.Background(), bson.M{
		"_id":          userID,
		"username":     userID.Hex(),
		"profileUrl":   "https://example.com/@" + userID.Hex(),
		"emailAddress": userID.Hex() + "@example.com",
		"isPrimary":    isPrimary,
		"deleteDate":   deleteDate,
	})

	return userID, err
}

// setPrimary writes one User's primary flag, as a save of that User would
func setPrimary(collection *mongo.Collection, userID primitive.ObjectID, isPrimary bool) error {
	_, err := collection.UpdateOne(context.Background(), bson.M{"_id": userID}, bson.M{"$set": bson.M{"isPrimary": isPrimary}})
	return err
}

// TestUser_Indexes pins every index that User declares
func TestUser_Indexes(t *testing.T) {

	database := newResponseTestDatabase(t)

	require.NoError(t, User(context.Background(), database))

	require.Equal(t, map[string]toolsIndex{
		"idx_User_Recycle": toolsRecycleIndex(),
		"idx_User_Username": {
			Key:                     bson.D{{Key: "username", Value: int32(1)}},
			Unique:                  true,
			PartialFilterExpression: toolsLive(),
		},
		"idx_User_Username_Folded": {
			Key:                     bson.D{{Key: "username", Value: int32(1)}},
			Unique:                  true,
			PartialFilterExpression: toolsLive(),
		},
		"idx_User_Email": {
			Key:                     bson.D{{Key: "emailAddress", Value: int32(1)}},
			PartialFilterExpression: toolsLive(),
		},
		"idx_User_Profile": {
			Key:                     bson.D{{Key: "profileUrl", Value: int32(1)}},
			Unique:                  true,
			PartialFilterExpression: toolsLive(),
		},
		"idx_User_FollowerCount": {
			Key:                     bson.D{{Key: "followerCount", Value: int32(-1)}},
			PartialFilterExpression: toolsLive(),
		},
		"idx_User_Primary": {
			Key:                     bson.D{{Key: "isPrimary", Value: int32(1)}},
			Unique:                  true,
			PartialFilterExpression: bson.M{"isPrimary": true, "deleteDate": int32(0)},
		},
	}, toolsIndexes(t, database.Collection("User")))

	toolsRequireSyncIsStable(t, database, "User", User)
}

// TestUser_UniqueFields pins which User fields must be unique among live Users, and which need not be
func TestUser_UniqueFields(t *testing.T) {

	database := newResponseTestDatabase(t)
	collection := database.Collection("User")
	ctx := context.Background()

	require.NoError(t, User(ctx, database))

	// insert writes one User with the given username, profile URL, email, and deleteDate
	insert := func(username any, profileURL any, email string, deleteDate int64) error {
		_, err := collection.InsertOne(ctx, bson.M{
			"_id": primitive.NewObjectID(), "username": username, "profileUrl": profileURL,
			"emailAddress": email, "isPrimary": false, "deleteDate": deleteDate,
		})
		return err
	}

	require.NoError(t, insert("alice", "https://example.com/@alice", "shared@example.com", 0))

	// RULE: A live username and a live profile URL each belong to one User
	require.True(t, mongo.IsDuplicateKeyError(insert("alice", "https://example.com/@alice2", "a2@example.com", 0)))
	require.True(t, mongo.IsDuplicateKeyError(insert("alice2", "https://example.com/@alice", "a2@example.com", 0)))

	// An email address may be shared, and so may a follower count
	require.NoError(t, insert("bob", "https://example.com/@bob", "shared@example.com", 0))

	// A deleted User releases both unique values
	require.NoError(t, insert("alice", "https://example.com/@alice", "shared@example.com", 999))
	require.NoError(t, insert("alice", "https://example.com/@alice", "shared@example.com", 1000))

	// Usernames are compared without regard to case, and with no trimming
	require.True(t, mongo.IsDuplicateKeyError(insert("Alice", "https://example.com/@Alice", "", 0)))
	require.NoError(t, insert(" alice", "https://example.com/@%20alice", "", 0))

	// The empty string is one value, so only one live User may have an empty username
	require.NoError(t, insert("", "https://example.com/@", "", 0))
	require.True(t, mongo.IsDuplicateKeyError(insert("", "https://example.com/@empty2", "", 0)))
	require.True(t, mongo.IsDuplicateKeyError(insert("empty3", "https://example.com/@", "", 0)))
}

// TestUser_PrimaryFlagTypes pins that only a boolean TRUE on a live User enters the primary index
func TestUser_PrimaryFlagTypes(t *testing.T) {

	database := newResponseTestDatabase(t)
	collection := database.Collection("User")
	ctx := context.Background()

	require.NoError(t, User(ctx, database))

	// insert writes one live User with the given isPrimary value, or none when the value is nil
	insert := func(isPrimary any) error {
		userID := primitive.NewObjectID()
		document := bson.M{"_id": userID, "username": userID.Hex(), "profileUrl": userID.Hex(), "deleteDate": 0}

		if isPrimary != nil {
			document["isPrimary"] = isPrimary
		}

		_, err := collection.InsertOne(ctx, document)
		return err
	}

	// Values that are not the boolean TRUE never collide
	for _, value := range []any{nil, false, 1, "true", nil, false, 1, "true"} {
		require.NoError(t, insert(value))
	}

	require.NoError(t, insert(true))
	require.True(t, mongo.IsDuplicateKeyError(insert(true)))
}

// TestUser_CanceledContext pins that a sync that cannot list the indexes returns the error and builds nothing
func TestUser_CanceledContext(t *testing.T) {

	database := newResponseTestDatabase(t)

	require.ErrorIs(t, User(toolsCanceled(), database), context.Canceled)
	require.Empty(t, toolsIndexes(t, database.Collection("User")))
}

// TestUserUsernameIndex_RefusesCaseVariant confirms that a live username is unique in any letter case,
// and that a deleted User does not hold their name
func TestUserUsernameIndex_RefusesCaseVariant(t *testing.T) {

	database := newResponseTestDatabase(t)
	collection := database.Collection("User")

	require.NoError(t, User(context.Background(), database))

	require.NoError(t, insertNamedUser(t, collection, "alice", 0))

	// RULE: Every letter case of a live username is refused, including the same one
	for _, username := range []string{"alice", "Alice", "ALICE", "aLiCe"} {
		err := insertNamedUser(t, collection, username, 0)
		require.True(t, mongo.IsDuplicateKeyError(err), "username %q must be refused, not %v", username, err)
	}

	// A different name is accepted, and so is a deleted User holding a case variant
	require.NoError(t, insertNamedUser(t, collection, "alicia", 0))
	require.NoError(t, insertNamedUser(t, collection, "Alice", 999))
}

// TestUserUsernameIndex_TwoWritersRace races two writers that share nothing but the database, each
// saving a different letter case of one username, and confirms that exactly one wins every round
func TestUserUsernameIndex_TwoWritersRace(t *testing.T) {

	database := newResponseTestDatabase(t)
	ctx := context.Background()

	require.NoError(t, User(ctx, database))

	// The second writer gets its own client, as a second server would
	connectCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	otherClient, err := mongo.Connect(connectCtx, options.Client().ApplyURI(responseTestConnection))
	require.NoError(t, err)
	t.Cleanup(func() { _ = otherClient.Disconnect(context.Background()) })

	writers := []*mongo.Collection{
		database.Collection("User"),
		otherClient.Database(database.Name()).Collection("User"),
	}

	for round := range 20 {

		// One username per round, in a different letter case for each writer
		usernames := []string{
			fmt.Sprintf("racer%d", round),
			fmt.Sprintf("RACER%d", round),
		}

		results := make(chan error, len(writers))

		for index, writer := range writers {
			go func() {
				results <- insertNamedUser(t, writer, usernames[index], 0)
			}()
		}

		successes := 0

		for range writers {

			err := <-results

			if err == nil {
				successes++
				continue
			}

			require.True(t, mongo.IsDuplicateKeyError(err), "the losing writer must see a duplicate key, not %v", err)
		}

		require.Equal(t, 1, successes, "exactly one writer must save %q in round %d", usernames[0], round)
	}
}

// TestUserUsernameIndex_CollisionKeepsExactIndex confirms that a Domain whose Users already hold two
// letter cases of one name keeps its exact-match index, and that the sync reports the failure without returning it
func TestUserUsernameIndex_CollisionKeepsExactIndex(t *testing.T) {

	database := newResponseTestDatabase(t)
	collection := database.Collection("User")
	ctx := context.Background()

	// Two Users written before the case-insensitive index existed
	require.NoError(t, insertNamedUser(t, collection, "alice", 0))
	require.NoError(t, insertNamedUser(t, collection, "Alice", 0))

	require.NoError(t, User(ctx, database))

	names := listIndexNames(t, collection)
	require.Contains(t, names, "idx_User_Username")
	require.NotContains(t, names, "idx_User_Username_Folded")

	// The exact-match index still refuses an exact duplicate
	err := insertNamedUser(t, collection, "alice", 0)
	require.True(t, mongo.IsDuplicateKeyError(err), "an exact duplicate must still be refused, not %v", err)

	// Once the collision is repaired, the next sync builds the index
	_, err = collection.UpdateOne(ctx, bson.M{"username": "Alice"}, bson.M{"$set": bson.M{"username": "alice2"}})
	require.NoError(t, err)

	require.NoError(t, User(ctx, database))
	require.Contains(t, listIndexNames(t, collection), "idx_User_Username_Folded")
}

// TestUserUsernameIndex_ServesCaseInsensitiveLookup verifies that a lookup by username, sent with the collation
// that data-mongo uses for CaseSensitive(false), is answered from idx_User_Username_Folded and not by reading the collection
func TestUserUsernameIndex_ServesCaseInsensitiveLookup(t *testing.T) {

	database := newResponseTestDatabase(t)
	collection := database.Collection("User")
	ctx := context.Background()

	require.NoError(t, User(ctx, database))

	// A few rows, so that the planner has something to choose between
	for index := range 20 {
		require.NoError(t, insertNamedUser(t, collection, fmt.Sprintf("member%d", index), 0))
	}

	// The same filter and collation that service.User.LoadByUsername sends
	command := bson.D{
		{Key: "explain", Value: bson.D{
			{Key: "find", Value: "User"},
			{Key: "filter", Value: bson.M{
				"username":   "MEMBER7",
				"deleteDate": 0,
			}},
			{Key: "collation", Value: bson.M{
				"locale":   "en",
				"strength": 2,
			}},
			{Key: "limit", Value: 1},
		}},
		{Key: "verbosity", Value: "queryPlanner"},
	}

	plan := bson.M{}
	require.NoError(t, database.RunCommand(ctx, command).Decode(&plan))

	planJSON, err := bson.MarshalExtJSON(plan["queryPlanner"], false, false)
	require.NoError(t, err)

	winningPlan, err := bson.MarshalExtJSON(plan["queryPlanner"].(bson.M)["winningPlan"], false, false)
	require.NoError(t, err)

	require.Contains(t, string(winningPlan), "idx_User_Username_Folded", string(planJSON))
	require.NotContains(t, string(winningPlan), "COLLSCAN")
}

// insertNamedUser writes one raw User document with the provided username, and unique values for every other indexed field
func insertNamedUser(t *testing.T, collection *mongo.Collection, username string, deleteDate int64) error {

	t.Helper()

	userID := primitive.NewObjectID()

	_, err := collection.InsertOne(context.Background(), bson.M{
		"_id":          userID,
		"username":     username,
		"profileUrl":   "https://example.com/@" + userID.Hex(),
		"emailAddress": userID.Hex() + "@example.com",
		"isPrimary":    false,
		"deleteDate":   deleteDate,
	})

	return err
}

// listIndexNames returns the name of every index on the collection
func listIndexNames(t *testing.T, collection *mongo.Collection) []string {

	t.Helper()

	specifications, err := collection.Indexes().ListSpecifications(context.Background())
	require.NoError(t, err)

	result := make([]string, 0, len(specifications))

	for _, specification := range specifications {
		result = append(result, specification.Name)
	}

	return result
}

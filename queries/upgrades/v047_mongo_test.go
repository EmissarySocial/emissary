package upgrades

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// insertVersion47Domain stores the Domain record with the provided registration settings
func insertVersion47Domain(t *testing.T, database *mongo.Database, registrationID string, registrationData bson.M) {

	t.Helper()

	record := bson.M{
		"_id":              primitive.NilObjectID,
		"label":            "Test Domain",
		"registrationId":   registrationID,
		"registrationData": registrationData,
	}

	_, err := database.Collection("Domain").InsertOne(context.Background(), record)
	require.NoError(t, err)
}

// loadVersion47RegistrationData reads the Domain's registration settings back as a plain map
func loadVersion47RegistrationData(t *testing.T, database *mongo.Database) bson.M {

	t.Helper()

	result := bson.M{}
	err := database.Collection("Domain").FindOne(context.Background(), bson.M{"_id": primitive.NilObjectID}).Decode(&result)
	require.NoError(t, err)

	registrationData, isMap := result["registrationData"].(bson.M)
	require.True(t, isMap)

	return registrationData
}

// TestVersion47 confirms that the group setting moves from groupId to addGroups on the two forms that
// saved it, that every other case is left alone, and that a second run changes nothing
func TestVersion47(t *testing.T) {

	ctx := context.Background()

	test := func(registrationID string, before bson.M, expected bson.M) {

		database := newUpgradeTestDatabase(t)
		insertVersion47Domain(t, database, registrationID, before)

		for range 2 {
			require.NoError(t, Version47(ctx, database))
			require.Equal(t, expected, loadVersion47RegistrationData(t, database), registrationID)
		}
	}

	// Both forms that saved groupId move it, and keep their other settings
	test("register-simple", bson.M{"title": "Join", "groupId": "abc123"}, bson.M{"title": "Join", "addGroups": "abc123"})
	test("register-invite-code", bson.M{"secret": "s3cret", "groupId": "abc123"}, bson.M{"secret": "s3cret", "addGroups": "abc123"})

	// An empty addGroups is filled
	test("register-simple", bson.M{"groupId": "abc123", "addGroups": ""}, bson.M{"addGroups": "abc123"})

	// An addGroups already set is never overwritten
	test("register-simple", bson.M{"groupId": "abc123", "addGroups": "def456"}, bson.M{"groupId": "abc123", "addGroups": "def456"})

	// A blank groupId moves nothing
	test("register-simple", bson.M{"groupId": ""}, bson.M{"groupId": ""})

	// Another form's groupId is not this setting
	test("register-custom", bson.M{"groupId": "abc123"}, bson.M{"groupId": "abc123"})
}

// TestVersion47_EmptyDatabase runs without a Domain record
func TestVersion47_EmptyDatabase(t *testing.T) {
	database := newUpgradeTestDatabase(t)
	require.NoError(t, Version47(context.Background(), database))
}

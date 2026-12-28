package queries

import (
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/sliceof"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// RedeemOAuthCode marks a grant's authorization code as used, and returns FALSE when the code was
// already used or the grant is gone, so the database decides which of two redemptions wins
func RedeemOAuthCode(session data.Session, grantID primitive.ObjectID) (bool, error) {

	const location = "queries.RedeemOAuthCode"

	// Get the MongoDB Collection
	collection := mongoCollection(session.Collection("OAuthUserToken"))

	if collection == nil {
		return false, derp.Internal(location, "Unable to connect to OAuthUserToken collection")
	}

	// Match only a live grant whose code is unused.  "$ne" also matches a record that predates the field.
	filter := bson.M{
		"_id":          grantID,
		"codeRedeemed": bson.M{"$ne": true},
		"deleteDate":   0,
	}

	update := bson.M{"$set": bson.M{"codeRedeemed": true}}

	result, err := collection.UpdateOne(session.Context(), filter, update)

	if err != nil {
		return false, derp.Wrap(err, location, "Redeeming authorization code", grantID)
	}

	// A missing result redeems nothing, so the code is refused rather than spent twice
	if result == nil {
		return false, nil
	}

	return result.MatchedCount == 1, nil
}

// OAuthUserTokens returns every active OAuth token belonging to the provided User, oldest first
func OAuthUserTokens(session data.Session, userID primitive.ObjectID) (sliceof.MapOfAny, error) {

	const location = "queries.OAuthUserTokens"

	// Get the MongoDB Collection
	collection := mongoCollection(session.Collection("OAuthUserToken"))

	if collection == nil {
		return nil, derp.Internal(location, "Unable to connect to OAuthUserToken collection")
	}

	// Build the Aggregate Pipeline
	pipeline := bson.A{

		// Limit to this UserID
		bson.M{"$match": bson.M{"userId": userID, "deleteDate": 0}},

		// Sort by create date (ascending)
		bson.M{"$sort": bson.M{"createDate": 1}},

		// LEFT JOIN OAuthClient
		bson.M{"$lookup": bson.M{
			"from":         "OAuthClient",
			"localField":   "clientId",
			"foreignField": "_id",
			"as":           "client",
		}},

		// Limit the values returned to the client
		bson.M{"$project": bson.M{
			"_id":              0,
			"oauthUserTokenId": "$_id",
			"clientId":         1,
			"createDate":       1,
			"scopes":           1,
			"data":             1,
			"actorId":          bson.M{"$arrayElemAt": bson.A{"$client.actorId", 0}},
			"name":             bson.M{"$arrayElemAt": bson.A{"$client.name", 0}},
			"iconUrl":          bson.M{"$arrayElemAt": bson.A{"$client.iconUrl", 0}},
			"website":          bson.M{"$arrayElemAt": bson.A{"$client.website", 0}},
			"summary":          bson.M{"$arrayElemAt": bson.A{"$client.summary", 0}},
		}},
	}

	// Query the database
	cursor, err := collection.Aggregate(session.Context(), pipeline)

	if err != nil {
		return nil, derp.Wrap(err, location, "Querying database")
	}

	// Decode the query results
	result := sliceof.NewMapOfAny()

	if err := cursor.All(session.Context(), &result); err != nil {
		return nil, derp.Wrap(err, location, "Decoding cursor results")
	}

	// Success
	return result, nil
}

package upgrades

import (
	"context"
	"fmt"

	"github.com/benpate/derp"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// Version49 moves the "Add to Group..." setting of the Free Registration and Invite Code forms from
// registrationData.groupId, which nothing reads, to registrationData.addGroups (BUG-006145).
// It is safe to run more than once, because a moved setting has no groupId.
func Version49(ctx context.Context, session *mongo.Database) error {

	const location = "queries.upgrades.Version49"

	fmt.Println("... Version 49")

	// RULE: Only the two forms that saved groupId, and never over an addGroups already set
	filter := bson.M{
		"_id":                        primitive.NilObjectID,
		"registrationId":             bson.M{"$in": bson.A{"register-simple", "register-invite-code"}},
		"registrationData.groupId":   bson.M{"$nin": bson.A{"", nil}},
		"registrationData.addGroups": bson.M{"$in": bson.A{"", nil}},
	}

	update := bson.A{
		bson.M{"$set": bson.M{"registrationData.addGroups": "$registrationData.groupId"}},
		bson.M{"$unset": "registrationData.groupId"},
	}

	result, err := session.Collection("Domain").UpdateMany(ctx, filter, update)

	if err != nil {
		return derp.Wrap(err, location, "Moving the registration group setting")
	}

	fmt.Println("...... moved " + fmt.Sprint(modifiedCount(result)) + " registration group settings")

	return nil
}

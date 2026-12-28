package upgrades

import (
	"context"
	"fmt"
	"time"

	"github.com/benpate/derp"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

// version51SpreadSeconds is the span over which the resumed Followings are first polled (six
// hours), so that one upgrade does not request every feed at once
const version51SpreadSeconds = 6 * 60 * 60

// Version51 asks every failed or paused Following of a feed to connect again, now that feeds can
// be read, and names POLL on every Following whose method no longer exists.  It is safe to run
// more than once.
func Version51(ctx context.Context, session *mongo.Database) error {

	const location = "queries.upgrades.Version51"

	fmt.Println("... Version 51")

	collection := session.Collection("Following")

	// RULE: Only two methods remain.  A method from an older release would fail validation when the record is next saved.
	retired := bson.M{"method": bson.M{"$nin": bson.A{"ACTIVITYPUB", "POLL", "", nil}}}

	renamed, err := collection.UpdateMany(ctx, retired, bson.M{"$set": bson.M{"method": "POLL"}})

	if (err != nil) || (renamed == nil) {
		return derp.Wrap(err, location, "Renaming retired methods")
	}

	// RULE: The poll connects a DO-RESUME record again before it reads anything, which finds the
	// feed of a Following whose address is a web page.  An ActivityPub Following is left alone.
	failed := bson.M{
		"method":     bson.M{"$ne": "ACTIVITYPUB"},
		"status":     bson.M{"$in": bson.A{"FAILURE", "PAUSED"}},
		"deleteDate": 0,
	}

	// Each record gets a random place in the span, which takes a pipeline update
	resume := mongo.Pipeline{
		{{Key: "$set", Value: bson.M{
			"status":     "DO-RESUME",
			"errorCount": 0,
			"nextPoll": bson.M{"$toLong": bson.M{"$add": bson.A{
				time.Now().Unix(),
				bson.M{"$floor": bson.M{"$multiply": bson.A{bson.M{"$rand": bson.M{}}, version51SpreadSeconds}}},
			}}},
		}}},
	}

	resumed, err := collection.UpdateMany(ctx, failed, resume)

	if (err != nil) || (resumed == nil) {
		return derp.Wrap(err, location, "Resuming failed Followings")
	}

	fmt.Println("...... renamed " + fmt.Sprint(renamed.ModifiedCount) + " methods, and resumed " + fmt.Sprint(resumed.ModifiedCount) + " Followings")

	// It's alive!
	return nil
}

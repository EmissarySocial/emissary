package queries

import (
	"github.com/benpate/data"
	"github.com/benpate/rosetta/mapof"
	"go.mongodb.org/mongo-driver/bson"
)

// CountResponsesByContent tallies the live Responses of one type to an object, grouped by their content, most popular first
func CountResponsesByContent(collection data.Collection, object string, responseType string) (mapof.Int, error) {

	// Query pipeline to count the live responses of this type, by content
	pipeline := []bson.M{
		{"$match": bson.M{"object": object, "type": responseType, "deleteDate": 0}},
		{"$group": bson.M{
			"_id":   "$content",
			"count": bson.M{"$sum": 1},
		}},
		{"$sort": bson.M{"count": -1}},
	}

	return GroupBy(collection, pipeline)
}

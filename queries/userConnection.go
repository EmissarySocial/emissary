package queries

import (
	"context"
	"time"

	"github.com/benpate/data"
	"github.com/benpate/exp"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// UserConnectionSetStatus writes the status of one UserConnection, and nothing else.  With a
// ciphertext, it matches only while the named vault entry still holds that ciphertext.
func UserConnectionSetStatus(ctx context.Context, collection data.Collection, userConnectionID primitive.ObjectID, vaultName string, ciphertext string, status string, note string) error {

	var criteria exp.Expression = exp.Equal("_id", userConnectionID)

	if ciphertext != "" {
		criteria = criteria.AndEqual("vault.encrypted."+vaultName, ciphertext)
	}

	update := bson.M{
		"$set": bson.M{
			"status":     status,
			"updateDate": time.Now().UnixMilli(),
			"note":       note,
		},
		"$inc": bson.M{"signature": 1},
	}

	return RawUpdate(ctx, collection, criteria, update)
}

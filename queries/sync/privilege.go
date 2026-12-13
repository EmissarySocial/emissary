package sync

import (
	"context"
	"time"

	"github.com/EmissarySocial/emissary/tools/indexer"
	"github.com/benpate/derp"
	"github.com/rs/zerolog/log"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// privilegePurchaseUniqueIndex names the index that enforces one live Privilege per remote purchase.
// Its presence doubles as proof that the collection has already been de-duplicated.
const privilegePurchaseUniqueIndex = "idx_Privilege_RemotePurchase_Unique"

// Privilege synchronizes the MongoDB indexes for the Privilege collection, de-duplicating purchases
// first so the unique index can build
func Privilege(ctx context.Context, database *mongo.Database) error {

	const location = "queries.sync.Privilege"

	log.Trace().Str("database", database.Name()).Str("collection", "Privilege").Msg("COLLECTION:")

	collection := database.Collection("Privilege")

	// Retire duplicate purchases that would block the unique index.  A failure is reported but not
	// fatal: only the unique index fails to build (and is retried on the next startup).
	if err := deduplicatePrivilegePurchases(ctx, collection); err != nil {
		derp.Report(derp.Wrap(err, location, "Removing duplicate Privilege purchases", database.Name()))
	}

	return indexer.Sync(ctx, collection, indexer.IndexSet{

		// idx_Privilege_Recycle serves the nightly RecycleDomain purge (deleteDate > 0).
		"idx_Privilege_Recycle": recycleIndex(),

		"idx_Privilege_Identifier": mongo.IndexModel{
			Keys: bson.D{
				{Key: "identifierType", Value: 1},
				{Key: "identifierValue", Value: 1},
			},
		},

		"idx_Privilege_Identity": mongo.IndexModel{
			Keys: bson.D{
				{Key: "identityId", Value: 1},
			},
		},

		"idx_Privilege_Circle": mongo.IndexModel{
			Keys: bson.D{
				{Key: "circleId", Value: 1},
			},
			Options: options.Index().SetSparse(true),
		},

		"idx_Privilege_Product": mongo.IndexModel{
			Keys: bson.D{
				{Key: "productId", Value: 1},
			},
			Options: options.Index().SetSparse(true),
		},

		// Serves lookups by purchase that include deleted Privileges
		"idx_Privilege_RemotePurchase": mongo.IndexModel{
			Keys: bson.D{
				{Key: "remotePurchaseId", Value: 1},
			},
			Options: options.Index().SetSparse(true),
		},

		// Enforces one live Privilege per remote purchase, so a checkout that two servers (or a
		// webhook and a return URL) fulfill at once grants it only once.
		privilegePurchaseUniqueIndex: mongo.IndexModel{
			Keys: bson.D{
				{Key: "remotePurchaseId", Value: 1},
				{Key: "deleteDate", Value: 1},
			},
			Options: options.Index().SetUnique(true).SetPartialFilterExpression(bson.M{
				"deleteDate":       0,
				"remotePurchaseId": bson.M{"$gt": ""},
			}),
		},
	})
}

// privilegeRecord is the slice of a Privilege that deduplicatePrivilegePurchases needs to choose a survivor
type privilegeRecord struct {
	PrivilegeID primitive.ObjectID `bson:"privilegeId"`
	CreateDate  int64              `bson:"createDate"`
}

// privilegeGroup collects every live Privilege that records one remote purchase
type privilegeGroup struct {
	Privileges []privilegeRecord `bson:"privileges"`
}

// deduplicatePrivilegePurchases soft-deletes every live Privilege but the oldest for each remote purchase,
// so that privilegePurchaseUniqueIndex can be built on an older database.  Once the index exists,
// duplicates can no longer be written, so later startups skip the scan.
func deduplicatePrivilegePurchases(ctx context.Context, collection *mongo.Collection) error {

	const location = "queries.sync.deduplicatePrivilegePurchases"

	// The index is only ever created after a successful cleanup, so its presence proves that
	// there is nothing left to find.
	indexed, err := indexExists(ctx, collection, privilegePurchaseUniqueIndex)

	if err != nil {
		return derp.Wrap(err, location, "Looking for the unique index")
	}

	if indexed {
		return nil
	}

	// Collect every remote purchase that more than one live Privilege records
	pipeline := []bson.M{
		{"$match": bson.M{"deleteDate": 0, "remotePurchaseId": bson.M{"$gt": ""}}},
		{"$group": bson.M{
			"_id": "$remotePurchaseId",
			"privileges": bson.M{"$push": bson.M{
				"privilegeId": "$_id",
				"createDate":  "$createDate",
			}},
		}},
		{"$match": bson.M{"privileges.1": bson.M{"$exists": true}}},
	}

	cursor, err := collection.Aggregate(ctx, pipeline, options.Aggregate().SetAllowDiskUse(true))

	if err != nil {
		return derp.Wrap(err, location, "Grouping Privileges by remote purchase")
	}

	groups := make([]privilegeGroup, 0)

	if err := cursor.All(ctx, &groups); err != nil {
		return derp.Wrap(err, location, "Reading Privileges from cursor")
	}

	// Work out which Privileges are displaced (everything but each group's survivor)
	displaced := make([]primitive.ObjectID, 0)

	for _, group := range groups {
		displaced = append(displaced, group.displacedPrivilegeIDs()...)
	}

	if len(displaced) == 0 {
		return nil
	}

	// Soft-delete them in a single round-trip.  Each survivor grants the same Product to the same
	// Identity, so no Identity loses access.
	now := time.Now().UnixMilli()

	update := bson.M{"$set": bson.M{
		"deleteDate": now,
		"updateDate": now,
		"note":       "Removed duplicate purchase",
	}}

	if _, err := collection.UpdateMany(ctx, bson.M{"_id": bson.M{"$in": displaced}}, update); err != nil {
		return derp.Wrap(err, location, "Deleting duplicate Privileges")
	}

	log.Info().
		Str("database", collection.Database().Name()).
		Int("count", len(displaced)).
		Msg("Removed duplicate Privilege purchases")

	// Highlander rules: there can be only one
	return nil
}

// displacedPrivilegeIDs returns the ID of every Privilege in this group except the oldest
func (group privilegeGroup) displacedPrivilegeIDs() []primitive.ObjectID {

	// RULE: An empty group has no survivor, and displaces nothing
	if len(group.Privileges) == 0 {
		return nil
	}

	survivor := group.Privileges[0]

	for _, record := range group.Privileges[1:] {

		if record.CreateDate < survivor.CreateDate {
			survivor = record
			continue
		}

		if (record.CreateDate == survivor.CreateDate) && (record.PrivilegeID.Hex() < survivor.PrivilegeID.Hex()) {
			survivor = record
		}
	}

	result := make([]primitive.ObjectID, 0, len(group.Privileges)-1)

	for _, record := range group.Privileges {
		if record.PrivilegeID != survivor.PrivilegeID {
			result = append(result, record.PrivilegeID)
		}
	}

	return result
}

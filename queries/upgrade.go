package queries

import (
	"context"

	"github.com/EmissarySocial/emissary/queries/upgrades"
	"github.com/benpate/derp"
	"github.com/rs/zerolog/log"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// upgradeFns lists every upgrade slot in order.  The index of a slot is the databaseVersion that it writes.
var upgradeFns = []func(context.Context, *mongo.Database) error{
	nil,
	upgrades.Version1,
	upgrades.Version2,
	upgrades.Version3,
	upgrades.Version4,
	upgrades.Version5,
	upgrades.Version6,
	upgrades.Version7,
	upgrades.Version8,
	upgrades.Version9,
	upgrades.Version10,
	upgrades.Version11,
	upgrades.Version12,
	upgrades.Version13,
	upgrades.Version14,
	upgrades.Version15,
	upgrades.Version16,
	upgrades.Version17,
	upgrades.Version18,
	upgrades.Version19,
	upgrades.Version20,
	upgrades.Version21,
	upgrades.Version22,
	upgrades.Version23,
	upgrades.Version24,
	upgrades.Version25,
	upgrades.Version26,
	upgrades.Version27,
	upgrades.Version28,
	upgrades.Version29,
	upgrades.Version30,
	upgrades.Version31,
	upgrades.Version32,
	upgrades.Version33,
	upgrades.Version34,
	upgrades.Version35,
	upgrades.Version36,
	upgrades.Version37,
	upgrades.Version38,
	upgrades.Version39,
	upgrades.Version40,
	upgrades.Version41,
	upgrades.Version42,
	upgrades.Version43,
	upgrades.Version44,
	upgrades.Version45,
	upgrades.Version46,
	upgrades.Version47,
	upgrades.Version48,
	upgrades.Version49,
	upgrades.Version50,
	upgrades.Version51,
}

// CurrentDatabaseVersion returns the version of a database that has run every upgrade slot
func CurrentDatabaseVersion() uint {
	return uint(len(upgradeFns) - 1)
}

// UpgradeMongoDB runs every schema migration after databaseVersion against a Domain's database, in order
func UpgradeMongoDB(ctx context.Context, session *mongo.Database, databaseVersion uint) error {

	const location = "queries.UpgradeMongoDB"

	// If we're already at the target database version or higher, then skip any other work.
	// This check runs before `session` is touched, so an up-to-date domain costs nothing here.
	if databaseVersion >= CurrentDatabaseVersion() {
		return nil
	}

	// RULE: Work through the connection the CALLER already holds -- open nothing.  The old
	// connect-string signature dialed a fresh client per call and never disconnected it.
	if session == nil {
		return derp.Internal(location, "Cannot upgrade without a database connection")
	}

	log.Info().Msg("UPGRADING DATABASE...")

	for index, fn := range upgradeFns {

		// Skip version 00
		if fn == nil {
			continue
		}

		// Skip if this upgrade has already been run
		if databaseVersion >= uint(index) {
			continue
		}

		// Run the upgrade
		if err := fn(ctx, session); err != nil {
			return derp.Wrap(err, location, "Upgrading database to version %d", index)
		}

		// Mark the Domain as "upgraded".  The cached record is not touched: WatchDomain republishes
		// this write, and every whole-record save starts from the stored record (see AGENTS.md).
		domainCollection := session.Collection("Domain")

		filter := bson.M{"_id": primitive.NilObjectID}
		update := bson.M{"$set": bson.M{"databaseVersion": index}}

		if _, err := domainCollection.UpdateOne(ctx, filter, update); err != nil {
			return derp.Wrap(err, location, "Updating domain record")
		}
	}

	log.Info().Msg("DONE UPGRADING DATABASE")
	return nil
}

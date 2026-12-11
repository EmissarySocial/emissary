package upgrades

import (
	"context"

	"go.mongodb.org/mongo-driver/mongo"
)

// Version25 is retired (2026-12-03): it copied the Connection collection into the Domain's Connections map.
// It changes nothing, and only advances the database version.
func Version25(_ context.Context, _ *mongo.Database) error {
	return nil
}

// The original implementation follows, commented out.
//
// import (
// 	"context"
// 	"fmt"
//
// 	"github.com/EmissarySocial/emissary/model"
// 	"github.com/benpate/derp"
// 	"github.com/benpate/rosetta/mapof"
// 	"go.mongodb.org/mongo-driver/bson"
// 	"go.mongodb.org/mongo-driver/mongo"
// )
//
// // Version25 denormalizes the Connection collection into the Domain's Connections map
// func Version25(ctx context.Context, session *mongo.Database) error {
//
// 	const location = "upgrade.Version25"
//
// 	fmt.Println("... Version 25")
//
// 	// Read all Connections from the database
// 	cursor, err := session.Collection("Connection").Find(ctx, bson.M{})
//
// 	if err != nil {
// 		return derp.Wrap(err, location, "Reading Connections from database")
// 	}
//
// 	// Copy connections into a map
// 	connections := mapof.NewMatchable[model.Connection]()
//
// 	for cursor.Next(ctx) {
// 		var connection model.Connection
// 		if err := cursor.Decode(&connection); err != nil {
// 			return err
// 		}
// 		connections[connection.ProviderID] = connection
// 	}
//
// 	// Load the Domain record
// 	readOnlyDomain := model.NewDomain()
//
// 	if err := session.Collection("Domain").FindOne(ctx, bson.M{}).Decode(&readOnlyDomain); err != nil {
// 		return derp.Wrap(err, location, "Reading Domain from database")
// 	}
//
// 	// RULE: $set only the connections.  A whole-record replace from model.Domain, which has no
// 	// journal, strips createDate, and every later admin save then INSERTs a duplicate.
// 	update := bson.M{"$set": bson.M{"connections": connections}}
//
// 	if _, err := session.Collection("Domain").UpdateOne(ctx, bson.M{"_id": readOnlyDomain.DomainID}, update); err != nil {
// 		return derp.Wrap(err, location, "Writing Domain to database")
// 	}
//
// 	return nil
// }

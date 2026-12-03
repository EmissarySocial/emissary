package upgrades

import (
	"context"

	"go.mongodb.org/mongo-driver/mongo"
)

// Version24 is retired (2026-12-03): it defaulted each Domain's empty mlsMode to "NONE".
// It changes nothing, and only advances the database version.
func Version24(_ context.Context, _ *mongo.Database) error {
	return nil
}

// The original implementation follows, commented out.
//
// import (
// 	"context"
// 	"fmt"
//
// 	"github.com/benpate/rosetta/mapof"
// 	"go.mongodb.org/mongo-driver/mongo"
// )
//
// // Version24 defaults each Domain's empty mlsMode to "NONE"
// func Version24(ctx context.Context, session *mongo.Database) error {
//
// 	fmt.Println("... Version 24")
//
// 	return ForEachRecord(session.Collection("Domain"), func(record mapof.Any) bool {
//
// 		if record.GetString("mlsMode") == "" {
// 			record["mlsMode"] = "NONE"
// 			return true
// 		}
//
// 		return false
// 	})
// }

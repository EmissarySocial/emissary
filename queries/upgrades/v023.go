package upgrades

import (
	"context"

	"go.mongodb.org/mongo-driver/mongo"
)

// Version23 is retired (2026-12-03): it appended "/pub/context" to each Stream whose context still equalled its own URL.
// It changes nothing, and only advances the database version.
func Version23(_ context.Context, _ *mongo.Database) error {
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
// // Version23 appends "/pub/context" to each Stream whose context still equals its own URL
// func Version23(ctx context.Context, session *mongo.Database) error {
//
// 	fmt.Println("... Version 23")
//
// 	return ForEachRecord(session.Collection("Stream"), func(record mapof.Any) bool {
//
// 		if context := record.GetString("context"); context == record.GetString("url") {
// 			context += "/pub/context"
// 			record.SetString("context", context)
// 			return true
// 		}
//
// 		return false
// 	})
// }

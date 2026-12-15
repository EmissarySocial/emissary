package handler

import (
	"context"

	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/steranko"
	"github.com/rs/zerolog/log"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// ReIndexActivityStreamCache is a handler function that queues up individual tasks to
// re-index each ActivityStream in the shared cache, one-by-one.
func ReIndexActivityStreamCache(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

	activityStreamService := factory.ActivityStream()
	// A zero User reads only the documents stored for everyone; private copies are not revalidated
	iterator := activityStreamService.Range(context.Background(), primitive.NilObjectID, exp.All())

	for cachedValue := range iterator {

		url := cachedValue.URLs.First()

		log.Debug().Str("url", url).Msg("Re-indexing ActivityStream")

		// EXEMPT from postcommit.Publish (see POST-COMMIT-TASKS-DESIGN.md): this is a bulk
		// admin sweep over the entire shared cache — tasks carry only cache URLs (no rows
		// from the enclosing transaction), and streaming them into the queue is deliberate;
		// spooling the whole sweep in memory until commit would be worse than the race.
		factory.Queue().NewTask(
			"ReindexActivityStream",
			mapof.Any{
				"hostname": factory.Hostname(),
				"url":      url,
			},
		)
	}

	return nil
}

// Package activitypub_application serves the ActivityPub endpoints for the domain's "@application"
// actor: its JSON-LD profile, and the inbox that relays answer and deliver to.
//
// This is the actor that follows relays on the domain's behalf. It is distinct from the "@search"
// actor in activitypub_domain, the per-query actors in activitypub_search, and the per-user actors
// in activitypub_user. It publishes no posts and, today, reads none.
package activitypub_application

import (
	"net/http"

	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/steranko"
)

// GetJSONLD generates JSON-LD for the @application actor
func GetJSONLD(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

	const location = "handler.activitypub_application.GetJSONLD"

	// Generate JSON-LD for this @application actor
	domainService := factory.Domain()
	result, err := domainService.GetJSONLD(session)

	if err != nil {
		return derp.Wrap(err, location, "Generating JSON-LD for application actor")
	}

	// Return success
	ctx.Response().Header().Set("Content-Type", vocab.ContentTypeActivityPub)
	return ctx.JSON(http.StatusOK, result)
}

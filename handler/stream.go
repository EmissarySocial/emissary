package handler

import (
	"net/http"

	"github.com/EmissarySocial/emissary/build"
	"github.com/EmissarySocial/emissary/handler/activitypub_search"
	"github.com/EmissarySocial/emissary/handler/activitypub_stream"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/headers"
	"github.com/EmissarySocial/hannibal"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/steranko"
	"github.com/labstack/echo/v4"
)

// HeadStream handles HEAD requests
func HeadStream(ctx *steranko.Context, factory *service.Factory, session data.Session, stream *model.Stream) error {

	// RULE: HEAD must report the headers the equivalent GET would send (RFC 9110 s9.3.2). Both verbs
	// derive them from `headers`, so neither can drift away from the other.
	headers.SetAll(ctx.Response().Header(), headers.VariantOf(ctx.Request()), stream)

	return ctx.NoContent(http.StatusOK)
}

// GetStream handles GET requests with the default action.
// This handler also responds to JSON-LD requests
func GetStream(ctx *steranko.Context, factory *service.Factory, session data.Session, template *model.Template, stream *model.Stream) error {

	// Special case for JSON-LD requests.
	if hannibal.IsActivityPubRequest(ctx.Request()) {
		return getStreamJSONLD(ctx, factory, session, template, stream)
	}

	// Otherwise, just build the stream normally
	return getStreamPipeline(ctx, factory, session, template, stream, build.ActionMethodGet)
}

// GetStreamWithAction handles GET requests with a specified action
func GetStreamWithAction(ctx *steranko.Context, factory *service.Factory, session data.Session, template *model.Template, stream *model.Stream) error {
	return getStreamPipeline(ctx, factory, session, template, stream, build.ActionMethodGet)
}

// PostStreamWithAction handles POST requests with a specified action
func PostStreamWithAction(ctx *steranko.Context, factory *service.Factory, session data.Session, template *model.Template, stream *model.Stream) error {
	return getStreamPipeline(ctx, factory, session, template, stream, build.ActionMethodPost)
}

// getStreamJSONLD answers an ActivityPub request for a Stream: a search Actor, the Stream's own
// JSON-LD, or the HTML page when a search Template is asked for no search.
func getStreamJSONLD(ctx *steranko.Context, factory *service.Factory, session data.Session, template *model.Template, stream *model.Stream) error {

	const location = "handler.getStreamJSONLD"

	// Special case for "search" templates
	if template.IsSearch() {

		searchQueryService := factory.SearchQuery()

		// RULE: A search page is not an ActivityPub object.  Only a request that names a search
		// has an Actor to serve; every other request gets the page itself. (BUG-005936)
		if !searchQueryService.HasSearchValues(ctx.QueryParams()) {
			return getStreamPipeline(ctx, factory, session, template, stream, build.ActionMethodGet)
		}

		// Locate/Create the SearchQuery
		searchQuery, err := searchQueryService.LoadOrCreate(session, ctx.QueryParams())

		if err != nil {
			return derp.Wrap(err, location, "Loading SearchQuery")
		}

		// Return JSON-LD for this search query
		return activitypub_search.GetJSONLD(ctx, factory, session, &searchQuery)
	}

	// All other templates are "stream" templates
	return activitypub_stream.GetJSONLD(ctx, factory, session, template, stream)
}

// getStreamPipeline is the common Stream handler for both GET and POST requests
func getStreamPipeline(ctx *steranko.Context, factory *service.Factory, session data.Session, template *model.Template, stream *model.Stream, actionMethod build.ActionMethod) error {

	const location = "handler.getStreamPipeline"

	// Try to find the action requested by the user.
	actionID := getActionID(ctx)

	// Get a stream builder.  This also enforces permissions
	streamBuilder, err := build.NewStream(factory, session, ctx.Request(), ctx.Response(), *template, stream, actionID)

	if err != nil {
		return derp.Wrap(err, location, "Creating Builder.")
	}

	// Build the HTML page (execute the pipeline)
	if err := build.AsHTML(ctx, factory, streamBuilder, actionMethod); err != nil {
		return derp.Wrap(err, location, "Building page", stream.Token.Value())
	}

	// Yusss
	return nil
}

// getStreamToken returns the :stream token from the Request, which is empty when the route declares none
func getStreamToken(ctx echo.Context) string {
	token := ctx.Param("stream")

	// The "zero" ObjectID is another spelling of the home page
	if token == "000000000000000000000000" {
		return "home"
	}

	return token
}

// isStartupHome returns TRUE if the token names the home page of a Domain that is still being set up
func isStartupHome(token string, domain *model.Domain) bool {

	if token != "home" {
		return false
	}

	return domain.StateID == model.DomainStateStartup
}

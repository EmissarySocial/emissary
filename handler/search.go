package handler

import (
	"net/http"

	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/steranko"
	"github.com/benpate/uri"
)

// PostSearchIndexRebuild starts a background rebuild of this domain's search index, and tells the
// admin console to redraw its status.  It can only be called by the domain owner.
func PostSearchIndexRebuild(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

	const location = "handler.PostSearchIndexRebuild"

	// A rebuild that is already running keeps going, and the status shows its progress
	if _, err := factory.SearchResult().StartRebuild(session); err != nil {
		derp.Report(derp.Wrap(err, location, "Unable to start the rebuild"))

		// RULE: The status area is the page's only message line, so a failure is shown there
		ctx.Response().Header().Set("HX-Retarget", "#search-index-status")
		ctx.Response().Header().Set("HX-Reswap", "innerHTML")
		return ctx.HTML(http.StatusOK, `<span class="text-red">Unable to start the rebuild. The error has been logged.</span>`)
	}

	// RULE: The status panel is the only report, so tell it to redraw itself
	ctx.Response().Header().Set("HX-Trigger", "refreshSearchIndexStatus")
	return ctx.NoContent(http.StatusOK)
}

// ReindexReplies re-projects all reply Streams into their parents' Replies collections
// and refreshes reply counts. Admin-only; safe to re-run.
func ReindexReplies(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

	const location = "handler.ReindexReplies"

	if err := factory.Stream().ReindexReplies(session); err != nil {
		return derp.Wrap(err, location, "Reindexing replies")
	}

	return ctx.NoContent(http.StatusOK)
}

// PostSearchLookup records a visitor's search selection, and is callable only from a page on this domain
func PostSearchLookup(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

	const location = "handler.PostSearchLookup"

	// Collect and validate the referer/URL
	referer := ctx.Request().Header.Get("referer")

	if referer == "" {
		return derp.Forbidden(location, "No referer", referer)
	}

	if uri.Hostname(referer) != factory.Hostname() {
		return derp.Forbidden(location, "Invalid referer", referer)
	}

	// Load or create the SearchQuery
	searchQueryService := factory.SearchQuery()
	searchQuery, err := searchQueryService.LoadOrCreate(session, ctx.QueryParams())

	if err != nil {
		return derp.Wrap(err, location, "Creating search query token")
	}

	// Set the referer/URL if it's not already set
	if searchQuery.URL == "" {
		searchQuery.URL = referer
		if err := searchQueryService.Save(session, &searchQuery, "Set source URL"); err != nil {
			return derp.Wrap(err, location, "Applying URL to search query")
		}
	}

	// Redirect to this server's own Actor for the SearchQuery, using a GET request.
	return ctx.Redirect(http.StatusSeeOther, searchQueryService.ActivityPubURL(searchQuery.SearchQueryID))
}

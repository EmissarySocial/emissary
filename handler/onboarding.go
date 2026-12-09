package handler

import (
	"net/http"
	"strconv"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/steranko"
)

// onboardingCollectionsURL is the second welcome page, where a new User follows collections
const onboardingCollectionsURL = "/@me/settings/welcome-collections"

// PostOnboardingInterests saves the interests a new User picked, then moves them to the collections page
func PostOnboardingInterests(ctx *steranko.Context, factory *service.Factory, session data.Session, user *model.User) error {

	const location = "handler.PostOnboardingInterests"

	// Read the picked interests from the form
	form, err := ctx.FormParams()

	if err != nil {
		return derp.Wrap(err, location, "Reading form")
	}

	// Follow the picked interests, and unfollow the others that were offered
	if err := factory.Onboarding().SaveInterests(session, user.UserID, form["interests"]); err != nil {
		return derp.Wrap(err, location, "Saving interests", user.UserID)
	}

	// Onward to the collections
	ctx.Response().Header().Set(HxRedirectHeader, onboardingCollectionsURL)
	return ctx.NoContent(http.StatusOK)
}

// PostOnboardingFollowAll queues follows for every account in one collection, and answers with the updated button
func PostOnboardingFollowAll(ctx *steranko.Context, factory *service.Factory, session data.Session, user *model.User) error {

	const location = "handler.PostOnboardingFollowAll"

	count, err := factory.Onboarding().FollowAll(session, user.UserID, ctx.Param("packId"))

	if err != nil {
		return derp.Wrap(err, location, "Following collection", user.UserID, ctx.Param("packId"))
	}

	// The follows run in the background, so the button only says they are on their way
	return ctx.HTML(http.StatusOK, `<button type="button" class="primary" disabled>Following `+strconv.Itoa(count)+`</button>`)
}

// PostOnboardingFollowOne queues a follow for one account in a collection, and answers with the updated button
func PostOnboardingFollowOne(ctx *steranko.Context, factory *service.Factory, session data.Session, user *model.User) error {

	const location = "handler.PostOnboardingFollowOne"

	actorID := ctx.FormValue("actorId")

	if err := factory.Onboarding().FollowOne(session, user.UserID, ctx.Param("packId"), actorID); err != nil {
		return derp.Wrap(err, location, "Following account", user.UserID, ctx.Param("packId"), actorID)
	}

	// Done and done
	return ctx.HTML(http.StatusOK, `<button type="button" class="text-sm" disabled>Following</button>`)
}

// GetOnboardingStart sends a User who just finished setting up their account to the welcome
// pages when there are interests to pick, and to the home page otherwise
func GetOnboardingStart(ctx *steranko.Context, factory *service.Factory, session data.Session, user *model.User) error {

	// Signup itself lands on the profile, where a new User sets their password, so the welcome
	// pages come after that wizard and never in place of it
	if factory.Onboarding().IsAvailable(session) {
		return ctx.Redirect(http.StatusSeeOther, "/@me/settings/welcome")
	}

	// Nothing to pick, so off you go
	return ctx.Redirect(http.StatusSeeOther, "/")
}

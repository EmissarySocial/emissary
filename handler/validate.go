package handler

import (
	"io"
	"net/http"
	"net/url"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/steranko"
	"github.com/labstack/echo/v4"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// GetValidateSignupCode tells the invite-code registration form whether its code is correct
func GetValidateSignupCode(ctx *steranko.Context, factory *service.Factory, session data.Session) error {
	return validateSignupCode(ctx, factory.Registration(), factory.DigitalDome(), factory.Domain().Cached())
}

// inviteCodeChecker is the part of the Registration service that checks an invite code
type inviteCodeChecker interface {
	CheckInviteCode(readOnlyDomain *model.Domain, code string) error
}

// validateSignupCode answers whether the requested invite code is correct, and counts a wrong code against the client
func validateSignupCode(ctx echo.Context, checker inviteCodeChecker, blocker clientBlocker, readOnlyDomain *model.Domain) error {

	const location = "handler.validateSignupCode"

	// RULE: This service can only validate the "secret" field
	if field := ctx.QueryParam("field"); field != "secret" {
		return ctx.JSON(http.StatusBadRequest, mapof.Any{
			"valid":   false,
			"message": "Invalid field",
		})
	}

	// Check the code against the Domain's invite-code form
	if err := checker.CheckInviteCode(readOnlyDomain, ctx.QueryParam("value")); err != nil {

		// RULE: A wrong code is a guess, so it counts toward the Dome's block on the client IP (BUG-006150).
		// The Dome counts only returned errors, so this answer blocks explicitly and still sends JSON
		if derp.IsForbidden(err) {
			blocker.Block(ctx.Request())
			return ctx.JSON(http.StatusForbidden, mapof.Any{
				"valid":   false,
				"message": derp.RootMessage(err),
			})
		}

		return derp.Wrap(err, location, "Checking invite code")
	}

	// The code is correct
	return ctx.JSON(http.StatusOK, mapof.Any{
		"valid":   true,
		"message": "",
	})
}

// maxValidatePasswordBody bounds the body of a password check: a field name, a password, and their URL encoding.
const maxValidatePasswordBody = 64 * 1024

// QueryValidatePassword checks a proposed password against the server's password policy.
// The password arrives in the body of a QUERY request, so it never appears in a URL.
func QueryValidatePassword(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

	const location = "handler.QueryValidatePassword"

	// Read the form from the body ourselves, because ParseForm reads a body only for POST, PUT, and PATCH
	body, err := io.ReadAll(io.LimitReader(ctx.Request().Body, maxValidatePasswordBody+1))

	if err != nil {
		return derp.Wrap(err, location, "Reading request body")
	}

	if len(body) > maxValidatePasswordBody {
		return ctx.JSON(http.StatusOK, mapof.Any{
			"valid":   false,
			"message": "Password is too long",
		})
	}

	values, err := url.ParseQuery(string(body))

	if err != nil {
		return ctx.JSON(http.StatusBadRequest, mapof.Any{
			"valid":   false,
			"message": "Invalid request",
		})
	}

	// RULE: Report the policy's own message, which names the requirement that failed
	if err := factory.Steranko(session).ValidatePassword(values.Get("value")); err != nil {
		return ctx.JSON(http.StatusOK, mapof.Any{
			"valid":   false,
			"message": derp.RootMessage(err),
		})
	}

	return ctx.JSON(http.StatusOK, mapof.Any{
		"valid":   true,
		"message": "",
	})
}

// GetValidateUsername validates a User.Username for uniqueness/availability
func GetValidateUsername(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

	// This service can only validate the "username" field
	if field := ctx.QueryParam("field"); field != "username" {
		return ctx.JSON(http.StatusBadRequest, mapof.Any{
			"valid":   false,
			"message": "Invalid field",
		})
	}

	// Collect variables
	userService := factory.User()
	authorization := getAuthorization(ctx)
	userID := authorization.UserID
	username := ctx.QueryParam("value")

	// If the username is not allowed, then return an error
	if err := userService.ValidateUsername(session, userID, username); err != nil {
		return ctx.JSON(http.StatusOK, mapof.Any{
			"valid":   false,
			"message": derp.Message(err),
		})
	}

	// If the username is allowed, then return a success
	return ctx.JSON(http.StatusOK, mapof.Any{
		"valid":   true,
		"message": "",
	})
}

// GetValidateUserExists is the inverse of GetValidateUsername: it reports a username as VALID
// only when it already belongs to somebody on this server.  It backs form fields that name an
// existing account -- the Follow Button widget's "username" -- rather than claiming a new one.
//
// It is gated to signed-in Users, unlike its sibling above, which the public signup form calls.
// That is not because existence is a secret (/@username, WebFinger, and the availability check
// all answer the same question anonymously) but because the only caller is an editor form, and
// there is no reason to hand an unauthenticated client a lookup it has no use for.
func GetValidateUserExists(ctx *steranko.Context, factory *service.Factory, session data.Session, _ *model.User) error {

	const location = "handler.GetValidateUserExists"

	// This service can only validate the "username" field
	if field := ctx.QueryParam("field"); field != "username" {
		return ctx.JSON(http.StatusBadRequest, mapof.Any{
			"valid":   false,
			"message": "Invalid field",
		})
	}

	// RULE: Resolve the value exactly the way the "/@:userId" route will, so that this
	// validator and the URL it is vetting can never disagree about who exists.  LoadByToken
	// tries an ObjectID first and falls back to the username, which matters because a bare
	// hex string is a legal username and would otherwise validate differently than it routes.
	userService := factory.User()
	user := model.NewUser()

	if err := userService.LoadByToken(session, ctx.QueryParam("value"), &user); err != nil {

		if derp.IsNotFound(err) {
			return ctx.JSON(http.StatusOK, mapof.Any{
				"valid":   false,
				"message": "There is nobody with this username on this server",
			})
		}

		return derp.Wrap(err, location, "Loading User by token")
	}

	// The User exists, so the value is valid
	return ctx.JSON(http.StatusOK, mapof.Any{
		"valid":   true,
		"message": "",
	})
}

// GetValidateFoldername validates a Folder.Label for uniqueness within the User's own Folders
func GetValidateFoldername(ctx *steranko.Context, factory *service.Factory, session data.Session, user *model.User) error {

	// This service can only validate the "label" field
	if field := ctx.QueryParam("field"); field != "label" {
		return ctx.JSON(http.StatusBadRequest, mapof.Any{
			"valid":   false,
			"message": "Invalid field",
		})
	}

	// The Folder being edited is excluded from the search.  A missing or malformed
	// folderId leaves it zero, which excludes nothing -- correct for new Folders.
	folderID, _ := primitive.ObjectIDFromHex(ctx.QueryParam("folderId"))

	// If the label is not allowed, then return an error
	if err := factory.Folder().ValidateLabel(session, user.UserID, folderID, ctx.QueryParam("value")); err != nil {
		return ctx.JSON(http.StatusOK, mapof.Any{
			"valid":   false,
			"message": derp.Message(err),
		})
	}

	// If the label is allowed, then return a success
	return ctx.JSON(http.StatusOK, mapof.Any{
		"valid":   true,
		"message": "",
	})
}

// GetValidateCirclename validates a Circle.Name for uniqueness within the User's own Circles
func GetValidateCirclename(ctx *steranko.Context, factory *service.Factory, session data.Session, user *model.User) error {

	// This service can only validate the "name" field
	if field := ctx.QueryParam("field"); field != "name" {
		return ctx.JSON(http.StatusBadRequest, mapof.Any{
			"valid":   false,
			"message": "Invalid field",
		})
	}

	// The Circle being edited is excluded from the search.  A missing or malformed
	// circleId leaves it zero, which excludes nothing -- correct for new Circles.
	circleID, _ := primitive.ObjectIDFromHex(ctx.QueryParam("circleId"))

	// If the name is not allowed, then return an error
	if err := factory.Circle().ValidateName(session, user.UserID, circleID, ctx.QueryParam("value")); err != nil {
		return ctx.JSON(http.StatusOK, mapof.Any{
			"valid":   false,
			"message": derp.Message(err),
		})
	}

	// If the name is allowed, then return a success
	return ctx.JSON(http.StatusOK, mapof.Any{
		"valid":   true,
		"message": "",
	})
}

// GetValidateStreamToken validates a Stream.Token for uniqueness/availability
func GetValidateStreamToken(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

	const location = "handler.GetValidateStreamToken"

	// This service can only validate the "token" field
	if field := ctx.QueryParam("field"); field != "token" {
		return ctx.JSON(http.StatusBadRequest, mapof.Any{
			"valid":   false,
			"message": "Invalid field",
		})
	}

	// An absent or malformed streamId means a new Stream, which no existing record can match
	streamID, _ := primitive.ObjectIDFromHex(ctx.QueryParam("streamId"))
	token := ctx.QueryParam("value")

	// If the token is not allowed, then report why
	if err := factory.Stream().ValidateToken(session, streamID, token); err != nil {

		// A rejected token is a normal answer for this endpoint; anything else is a real failure
		if !derp.IsBadRequest(err) {
			return derp.Wrap(err, location, "Validating stream token", token)
		}

		return ctx.JSON(http.StatusOK, mapof.Any{
			"valid":   false,
			"message": derp.Message(err),
		})
	}

	// Otherwise, the token is available
	return ctx.JSON(http.StatusOK, mapof.Any{
		"valid":   true,
		"message": "",
	})
}

// GetValidateGroupToken validates a Group.Token for uniqueness/availability
func GetValidateGroupToken(ctx *steranko.Context, factory *service.Factory, session data.Session) error {

	const location = "handler.GetValidateGroupToken"

	token := ctx.QueryParam("value")

	if len(token) < 3 {
		return ctx.JSON(http.StatusOK, mapof.Any{
			"valid":   false,
			"message": "Token must be at least 3 characters",
		})
	}

	// This service can only validate the "token" field
	if field := ctx.QueryParam("field"); field != "token" {
		return ctx.JSON(http.StatusBadRequest, mapof.Any{
			"valid":   false,
			"message": "Invalid field",
		})
	}

	// Collect variables
	groupService := factory.Group()
	group := model.NewGroup()

	if err := groupService.LoadByToken(session, token, &group); err != nil {

		if derp.IsNotFound(err) {
			return ctx.JSON(http.StatusOK, mapof.Any{
				"valid":   true,
				"message": "",
			})
		}

		return derp.Wrap(err, location, "Loading group by token")
	}

	// If the only match is the Group being edited, then the token is still valid
	if group.ID() == ctx.QueryParam("groupId") {
		return ctx.JSON(http.StatusOK, mapof.Any{
			"valid":   true,
			"message": "",
		})
	}

	// Otherwise, the token is taken
	return ctx.JSON(http.StatusOK, mapof.Any{
		"valid":   false,
		"message": "This token is already in use by another group",
	})
}

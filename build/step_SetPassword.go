package build

import (
	"io"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/formdata"
	"github.com/benpate/derp"
)

// StepSetPassword is a Step that can update a user's password
type StepSetPassword struct {
}

// Get renders this step during a GET request. Implements the Step interface.
func (step StepSetPassword) Get(builder Builder, buffer io.Writer) PipelineBehavior {
	return nil
}

// Post sets a new password on the User this page holds, and saves it.
func (step StepSetPassword) Post(builder Builder, _ io.Writer) PipelineBehavior {

	const location = "build.StepSetPassword.Post"

	// Collect form POST information
	transaction, err := formdata.Parse(builder.request())

	if err != nil {
		return Halt().WithError(derp.Wrap(err, location, "Parsing form data"))
	}

	// RULE: Verify that the user is trying to set a new password
	newPassword := transaction.Get("new_password")

	if newPassword == "" {
		return Continue()
	}

	// RULE (Optional): If a confirmation password is provided, verify that it matches the new password
	if confirmPassword := transaction.Get("confirm_password"); confirmPassword != "" {
		if newPassword != confirmPassword {
			return Halt().WithError(NewInlineError(derp.Validation("New password must match the confirmation password")))
		}
	}

	// RULE: Users must be signed in to change a password
	factory := builder.factory()
	steranko := factory.Steranko(builder.session())
	authorization := builder.authorization()

	if !authorization.IsAuthenticated() {
		return Halt().WithError(NewInlineError(derp.Unauthorized(location, "You must be signed in to change your password")))
	}

	// RULE: New password must satisfy the server-side password policy (minimum length,
	// strength, and any configured breach rules). This is the authoritative check; the
	// template's minLength is only a client-side convenience that a crafted request ignores.
	if err := steranko.ValidatePassword(newPassword); err != nil {
		return Halt().WithError(NewInlineError(derp.Wrap(err, location, "Password does not meet requirements")))
	}

	// RULE: The step changes the User this page holds, so the page must hold one
	user, isUser := builder.object().(*model.User)

	if !isUser {
		return Halt().WithError(derp.Internal(location, "set-password requires a page that holds a User", builder.objectType()))
	}

	// RULE: A typed nil User would panic on the next read
	if user == nil {
		return Halt().WithError(derp.Internal(location, "set-password requires a page that holds a User"))
	}

	// RULE: Users can only change their own passwords, even a domain owner
	if user.UserID != authorization.UserID {
		return Halt().WithError(NewInlineError(derp.Forbidden(location, "You can only change your own password", user.UserID, authorization.UserID)))
	}

	// RULE: IF the user already has a password, then they must verify it before creating a new one
	if user.Password != "" {

		currentPassword := transaction.Get("current_password")

		// RULE: Current password cannot be blank
		if currentPassword == "" {
			return Halt().WithError(NewInlineError(derp.Validation("Current password is required")))
		}

		// RULE: Verify that the current password matches the database before allowing the user to continue.
		if matches, _ := steranko.ComparePassword(currentPassword, user.Password); !matches {
			return Halt().WithError(NewInlineError(derp.Validation("Current password is incorrect")))
		}
	}

	// Update the User's password using the server-wide hashing policy
	if err := steranko.SetPassword(user, newPassword); err != nil {
		return Halt().WithError(NewInlineError(derp.Wrap(err, location, "Setting password")))
	}

	// Save the page's own User, so a later save step writes the new password too (BUG-006126)
	if err := builder.service().ObjectSave(builder.session(), user, "Password changed"); err != nil {
		return Halt().WithError(NewInlineError(derp.Wrap(err, location, "Saving user")))
	}

	// Silence is AU-some
	return nil
}

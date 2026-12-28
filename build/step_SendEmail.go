package build

import (
	"io"
	"text/template"

	modelStep "github.com/EmissarySocial/emissary/model/step"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
)

// StepSendEmail is a Step that can send a named email to a recipient
type StepSendEmail struct {
	Email  string
	Values map[string]*template.Template
}

// Get renders this step during a GET request. Implements the Step interface.
func (step StepSendEmail) Get(_ Builder, _ io.Writer) PipelineBehavior {
	return nil
}

// Post sends the email named by this step
func (step StepSendEmail) Post(builder Builder, buffer io.Writer) PipelineBehavior {

	// The built-in emails each mint a credential before they send, so they route
	// through the User service instead of the generic path
	if modelStep.IsBuiltInEmail(step.Email) {
		return step.postBuiltIn(builder, buffer)
	}

	return step.postTemplateEmail(builder)
}

// postTemplateEmail sends any email defined by a Template, with values rendered by this step
func (step StepSendEmail) postTemplateEmail(builder Builder) PipelineBehavior {

	const location = "build.StepSendEmail.postTemplateEmail"

	// Render the values that this step passes into the email
	values := make(mapof.Any, len(step.Values))

	for key, valueTemplate := range step.Values {
		values[key] = executeTemplate(valueTemplate, builder)
	}

	// RULE: a send failure halts the pipeline.  Nothing here is stored or queued, so an error
	// reported-and-continued is a message that vanishes with nobody aware it ever existed.
	if err := builder.factory().Email().Send(step.Email, values); err != nil {
		return Halt().WithError(derp.Wrap(err, location, "Error sending email", step.Email))
	}

	// Return to sender
	return nil
}

// postBuiltIn sends one of the two emails that require a freshly minted credential
func (step StepSendEmail) postBuiltIn(builder Builder, buffer io.Writer) PipelineBehavior {

	const location = "build.StepSendEmail.postBuiltIn"

	// Confirm that we have a User builder object
	userBuilder, ok := builder.(User)

	if !ok {
		return Halt().WithError(derp.Internal(location, "Invalid Builder", "Builder must be Admin/User"))
	}

	// Send the invitation or the password reset, each of which mints its own code
	userService := builder.factory().User()
	send := userService.SendPasswordResetEmail

	if step.Email == "welcome" {
		send = userService.SendInvitationEmail
	}

	// RULE: a failed send is shown to the person who pressed the button, and is not a request error,
	// because a returned error answers 500, which htmx discards without showing anything
	sendError := send(builder.session(), userBuilder._user)

	if sendError != nil {
		derp.Report(derp.Wrap(sendError, location, "Sending email", step.Email, userBuilder._user.UserID))
	}

	// Banana
	return writeBuiltInResult(buffer, sendError)
}

// writeBuiltInResult writes the outcome of a built-in send as inline-success or inline-error
// do, and halts the pipeline when the send failed
func writeBuiltInResult(buffer io.Writer, sendError error) PipelineBehavior {

	const location = "build.writeBuiltInResult"

	// RULE: the message is fixed text, because the send error can quote the recipient's address
	if sendError != nil {

		if err := writeInlineError(buffer, "The email could not be sent. Check this site's email settings."); err != nil {
			return Halt().WithError(derp.Wrap(err, location, "Writing failure message"))
		}

		return Halt().AsInlineMessage()
	}

	// Deliver a success message to the browser
	if err := writeInlineSuccess(buffer, "Email sent.", ""); err != nil {
		return Halt().WithError(derp.Wrap(err, location, "Writing success message"))
	}

	// With great power comes great responsibility
	return Continue().AsInlineMessage()
}

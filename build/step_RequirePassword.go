package build

import (
	"io"
	"text/template"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/formdata"
	"github.com/benpate/derp"
	"github.com/benpate/html"
)

// StepRequirePassword is a Step that requires the user to enter their password before performing a sensitive action
type StepRequirePassword struct {
	Title       *template.Template
	Message     *template.Template
	Submit      string
	SubmitClass string
	Cancel      string
	Method      string
}

// Get renders this step during a GET request. Implements the Step interface.
func (step StepRequirePassword) Get(builder Builder, _ io.Writer) PipelineBehavior {

	// A post-only step draws no dialog, because the form before it carries its own confirm_password field
	if step.Method == "post" {
		return nil
	}

	b := html.New()

	b.H1().InnerText(executeTemplate(step.Title, builder)).Close()
	b.Div().Class("margin-bottom").InnerHTML(executeTemplate(step.Message, builder)).Close()

	b.Form("", "").
		Attr("hx-post", builder.RelativeURL()).
		Attr("hx-swap", "none").
		Attr("hx-push-url", "false").
		Script("on submit set #htmx-response-message.innerHTML to ''")

	b.Div().Class("layout-vertical")
	b.Div().Class("layout-elements")
	b.Div().Class("layout-element")
	b.Label("idConfirmPassword").InnerText("Confirm Your Password to Continue").Close()
	b.Input("password", "confirm_password").ID("idConfirmPassword").Close()
	b.Close()
	b.Close()
	b.Close()

	b.Button().Type("submit").Class(step.SubmitClass, "htmx-request-hide").
		InnerText(step.Submit).
		Close()

	b.Button().Class(step.SubmitClass, "htmx-request-show").Attr("disabled", "true")
	b.Span().InnerHTML(builder.factory().Icons().Get("loading")).Close()
	b.Span().Class("margin-left-sm").InnerText(step.Submit).Close()
	b.Close()

	b.Button().Script("on click trigger closeModal").InnerText(step.Cancel).Close()
	b.Span().ID("htmx-response-message").Class("margin-left").Close()
	b.CloseAll()

	modalHTML := WrapModal(builder.response(), b.String())

	if _, err := io.WriteString(builder.response(), modalHTML); err != nil {
		return Halt().WithError(derp.Wrap(err, "build.StepRequirePassword.Get", "Writing modal HTML to response"))
	}

	return Halt().AsFullPage()

}

// Post checks the password that the signed-in User typed into the form
func (step StepRequirePassword) Post(builder Builder, writer io.Writer) PipelineBehavior {

	if step.Method == "get" {
		return nil
	}

	// RULE: Require authentication to publish content
	if !builder.IsAuthenticated() {
		return step.error("Invalid user. Sign out and try again.")
	}

	// Load the currently signed in user from the database
	factory := builder.factory()

	userService := factory.User()
	user := model.NewUser()
	authorization := builder.authorization()

	if err := userService.LoadByID(builder.session(), authorization.UserID, &user); err != nil {
		return step.error("Invalid user. Sign out and try again.")
	}

	// Collect password from the Form POST
	transaction, err := formdata.Parse(builder.request())

	if err != nil {
		return step.error("Invalid form data. Reload and try again.")
	}

	password := transaction.Get("confirm_password")

	// Validate the password. If no match, then halt
	steranko := factory.Steranko(builder.session())
	if matches, _ := steranko.ComparePassword(password, user.GetHashedPassword()); !matches {
		return step.error("Invalid password.")
	}

	// Success.  Allow the rest of the pipeline to continue.
	return nil
}

// error halts the pipeline, and shows a message in the page's htmx response slot
func (step StepRequirePassword) error(message string) PipelineBehavior {
	return Halt().WithError(newFormMistake("#htmx-response-message", message))
}

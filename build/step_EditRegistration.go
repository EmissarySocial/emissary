package build

import (
	"io"

	"github.com/EmissarySocial/emissary/tools/formdata"
	"github.com/EmissarySocial/emissary/tools/random"
	"github.com/benpate/derp"
	"github.com/benpate/form"
	"github.com/benpate/html"
	"github.com/benpate/rosetta/mapof"
)

// editRegistrationDescription is the note between the signup modal's title and its options
const editRegistrationDescription = "Allow website visitors to create a new account for themselves on this website.  There are several signup styles to choose from.  If you choose 'Not Allowed' then only domain admins can create new users."

// StepEditRegistration is a Step that can update the data.DataMap custom data stored in a Stream
type StepEditRegistration struct{}

// Get renders this step during a GET request. Implements the Step interface.
func (step StepEditRegistration) Get(builder Builder, buffer io.Writer) PipelineBehavior {

	const location = "builder.StepEditRegistration.Get"

	// Require that this is only run in a Domain Builder
	domainBuilder, ok := builder.(Domain)

	if !ok {
		return Halt().WithError(derp.Internal(location, "Step edit-registration can only be used in an admin/domain template"))
	}

	factory := builder.factory()
	registrationService := factory.Registration()
	options := registrationService.List()

	// Get the RegistrationID from a) the URL query string, or b) the current domain settings.
	registration := domainBuilder.RegistrationTemplate()
	registrationID := registration.RegistrationID

	b := html.New()

	b.H1().ID("modal-title").InnerHTML(`<i class="bi bi-person"></i> New User Signups`).Close()
	b.Div().Class("margin-bottom").InnerText(editRegistrationDescription).Close()
	b.Form("", "").Attr("hx-get", "/admin/domain/signup").Attr("hx-trigger", "change").Attr("hx-push-url", "false")
	b.Div().Class("layout layout-vertical")
	b.Div().Class("layout-elements")
	b.Div().Class("layout-element")
	b.Select("registrationId").ID("select-template").TabIndex("0")

	if registrationID == "" {
		b.OptionSelected("Not Allowed", "")
	} else {
		b.Option("Not Allowed", "")
	}

	for _, option := range options {
		if option.Value == registrationID {
			b.OptionSelected(option.Label, option.Value)
		} else {
			b.Option(option.Label, option.Value)
		}
	}

	b.CloseAll()
	result := b.String()

	if registration.IsZero() {
		b.Button().Type("button").Class("primary").Attr("hx-post", "/admin/domain/signup?registrationId=").Attr("push-url", "false").Attr("hx-swap", "none").InnerText("Save Changes").Close()
		b.Button().Script("on click send closeModal").InnerText("Cancel").Close()
		result = b.String()

	} else {
		userID := builder.authorization().UserID
		lookupProvider := factory.LookupProvider(builder.request(), builder.session(), userID)

		f := form.New(registration.Schema, registration.Form)
		formHTML, err := f.Editor(domainBuilder._writableDomain.RegistrationData, lookupProvider)

		if err != nil {
			return Halt().WithError(derp.Wrap(err, "builder.StepEditRegistration", "Building registration form"))
		}

		result += WrapForm("/admin/domain/signup?registrationId="+registrationID, formHTML, "")
	}

	result = WrapModal(builder.response(), result)

	if _, err := buffer.Write([]byte(result)); err != nil {
		return Halt().WithError(derp.Wrap(err, "builder.StepEditRegistration", "Writing response buffer"))
	}

	return Halt()
}

// Post updates the stream with approved data from the request body.
func (step StepEditRegistration) Post(builder Builder, _ io.Writer) PipelineBehavior {

	const location = "builder.StepEditRegistration.Post"

	// Require that this is only run in a Domain Builder
	domainBuilder, ok := builder.(Domain)

	if !ok {
		return Halt().WithError(derp.Internal(location, "Step edit-registration can only be used in an admin/domain template"))
	}

	factory := builder.factory()

	// Collect variables for this transaction
	registrationID := domainBuilder.QueryParam("registrationId")

	// If the registrationID is empty, then we are disabling signups
	if registrationID == "" {
		domainBuilder._writableDomain.RegistrationID = ""
		domainBuilder._writableDomain.RegistrationData = mapof.NewString()
		return Continue().WithHeader("Hx-Push-Url", "false").WithEvent("closeModal", "true").WithEvent("refreshPage", "true")
	}

	// Otherwise, load and validate the Template
	registration, err := factory.Registration().Load(registrationID)

	if err != nil {
		return Halt().WithError(derp.Wrap(err, location, "Loading template", registrationID))
	}

	// Bind to the form POST data
	inputs, err := formdata.Parse(builder.request())
	if err != nil {
		return Halt().WithError(derp.Wrap(err, location, "Binding form data"))
	}

	// RULE: `registrationId` is a control parameter in the endpoint's query string, and
	// formdata.Parse merges query values with the request body.  It is not part of the
	// Registration schema, so it must be removed before the schema validates the inputs.
	inputs.Del("registrationId")

	// Use the schema to set the form inputs into a new map
	data := mapof.NewString()
	if err := registration.Schema.SetURLValues(&data, inputs); err != nil {
		return Halt().WithError(derp.Wrap(err, location, "Updating domain object form"))
	}

	if data.GetString("secret") == "" {
		secret, _ := random.GenerateString(32)
		data["secret"] = secret
	}

	// RULE: Every required field must be present.  SetURLValues checks only the fields that were
	// posted, and this runs after the secret is generated, so a webhook may leave it out (BUG-238)
	if err := registration.Schema.Validate(data); err != nil {
		return Halt().WithError(derp.Wrap(err, location, "Validating registration data"))
	}

	// Apply the new values to the domain object
	domainBuilder._writableDomain.RegistrationID = registrationID
	domainBuilder._writableDomain.RegistrationData = data

	// Success. (close the modal)
	return Continue().WithHeader("Hx-Push-Url", "false").WithEvent("closeModal", "true").WithEvent("refreshPage", "true")
}

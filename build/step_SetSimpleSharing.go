package build

import (
	"io"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/formdata"
	"github.com/EmissarySocial/emissary/tools/id"
	"github.com/benpate/derp"
	"github.com/benpate/form"
	"github.com/benpate/html"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/schema"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// StepSetSimpleSharing represents an action that can edit a top-level folder in the Domain
type StepSetSimpleSharing struct {
	Title   string
	Message string
	Role    string
}

// Get renders this step during a GET request. Implements the Step interface.
func (step StepSetSimpleSharing) Get(builder Builder, buffer io.Writer) PipelineBehavior {

	const location = "build.StepSetSimpleSharing.Get"

	streamBuilder, isStreamBuilder := builder.(Stream)

	if !isStreamBuilder {
		return Halt().WithError(derp.BadRequest(location, "Builder is not a StreamBuilder"))
	}

	// Calculate the value object for this step
	value := step.calculateValue(streamBuilder._stream)
	schema := step.schema()
	element, err := step.form()

	if err != nil {
		return Halt().WithError(derp.Wrap(err, location, "Building form for StepSetSimpleSharing"))
	}

	form := form.New(schema, element)

	// Write the rest of the HTML that contains the form
	b := html.New()

	// Heading
	b.H2().InnerText(step.Title).Close()

	if step.Message != "" {
		b.H3().InnerText(step.Message).Close()
	}

	formHTML, err := form.Editor(value, builder.lookupProvider())

	if err != nil {
		return Halt().WithError(derp.Wrap(err, location, "Rendering form for StepSetSimpleSharing"))
	}

	b.WriteString(formHTML) // #nosec G104 -- html.Builder embeds *strings.Builder, whose WriteString is documented to always return a nil error
	b.CloseAll()

	options := []string{}
	if authorization := builder.authorization(); authorization.DomainOwner {
		options = append(options, "next:/admin/groups", "next-label:Edit Groups &rarr;")
	}

	result := WrapForm(builder.RelativeURL(), b.String(), "application/x-www-form-urlencoded", options...)

	// Write the result to the buffer
	if _, err := io.WriteString(buffer, result); err != nil {
		return Halt().WithError(derp.Wrap(err, location, "Writing HTML to buffer"))
	}

	return nil
}

// Post applies this step during a POST request. Implements the Step interface.
func (step StepSetSimpleSharing) Post(builder Builder, _ io.Writer) PipelineBehavior {

	const location = "build.StepSetSimpleSharing.Post"

	// Guarantee that we have a Stream builder
	streamBuilder, isStreamBuilder := builder.(Stream)

	if !isStreamBuilder {
		return Halt().WithError(derp.BadRequest(location, "Builder is not a StreamBuilder"))
	}

	// RULE: Read the author's choice from the body alone. The form posts back to the address
	// that opened it, and a query string there could append "Everyone" (BUG-006019)
	values, err := formdata.ParseBody(streamBuilder.request())

	if err != nil {
		return Halt().WithError(derp.Wrap(err, location, "Parsing form input"))
	}

	// Reset mapped privileges for the Stream
	stream := streamBuilder._stream

	result := id.NewSlice()

	for _, permission := range values["groupIds"] {

		// Verify we have a valid GroupID, then add it to the list of allowed Groups
		groupID, err := primitive.ObjectIDFromHex(permission)

		if err != nil {
			return Halt().WithError(derp.Wrap(err, location, "Invalid GroupID in form input"))
		}

		if groupID == model.MagicGroupIDAnonymous {
			result = id.Slice{model.MagicGroupIDAnonymous}
			break
		}

		if groupID == model.MagicGroupIDAuthenticated {
			result = id.Slice{model.MagicGroupIDAuthenticated}
			break
		}

		if groupID == model.MagicGroupIDOwners {
			result = id.Slice{model.MagicGroupIDOwners}
			break
		}

		// Otherwise, add the CircleID to the list of allowed Circles
		result = append(result, groupID)
	}

	if result.IsEmpty() {
		result = id.Slice{model.MagicGroupIDOwners}
	}

	stream.Groups[step.Role] = result

	// Done!
	return nil
}

// schema returns the validating schema for this form
func (step StepSetSimpleSharing) schema() schema.Schema {
	return schema.Schema{
		Element: schema.Object{
			Properties: map[string]schema.Element{
				"groupIds": schema.Array{Items: schema.String{}},
			},
		},
	}
}

// form returns the form to be displayed
func (step StepSetSimpleSharing) form() (form.Element, error) {

	// Build the form element
	return form.Element{
		Type: "layout-vertical",
		Children: []form.Element{
			{
				Type: "check-button-group",
				Path: "groupIds",
				Options: mapof.Template{
					"class": "simple-sharing simple-sharing-not-group",
					"enum": []form.LookupCode{
						{
							Value:       model.MagicGroupIDAnonymous.Hex(),
							Label:       "Share with Everyone",
							Description: "Publicly visible to everyone on the Internet, signed in or not.",
							Icon:        "globe",
						},
						{
							Value:       model.MagicGroupIDAuthenticated.Hex(),
							Label:       "Signed-In Users Only",
							Description: "Visible to all authenticated website users.",
							Icon:        "person-circle",
						},
						{
							Value:       model.MagicGroupIDOwners.Hex(),
							Label:       "Domain Owners",
							Description: "Only visible to domain owners.",
							Icon:        "lock",
						},
					},
					"script": "on click tell <.simple-sharing /> set your.checked to false end then set my.checked to true",
				},
			},
			{
				Type:  "check-button-group",
				Path:  "groupIds",
				Label: "These Groups Only",
				Options: mapof.Template{
					"class":    "simple-sharing",
					"provider": "groups",
					"script":   "on click tell <.simple-sharing-not-group /> set your.checked to false",
				},
			},
		},
	}, nil
}

// calculateValue returns the Groups this Stream is shared with, defaulting to owners-only when it has none
func (step StepSetSimpleSharing) calculateValue(stream *model.Stream) mapof.Object[id.Slice] {

	// An unshared Stream opens this form on "owners only", so accepting the default cannot
	// publish something the author meant to keep private.  StepSetCircleSharing deliberately
	// defaults the other way, because a Circle is already a deliberate act of sharing.
	if groupIDs := stream.Groups[step.Role]; groupIDs.NotEmpty() {
		return mapof.Object[id.Slice]{
			"groupIds": groupIDs,
		}
	}

	return mapof.Object[id.Slice]{
		"groupIds": id.Slice{model.MagicGroupIDOwners},
	}
}

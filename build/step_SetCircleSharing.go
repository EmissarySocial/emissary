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

// StepSetCircleSharing represents an action that can edit a top-level folder in the Domain
type StepSetCircleSharing struct {
	Method  string
	Title   string
	Message string
	Button  string
	Role    string
}

// Get renders this step during a GET request. Implements the Step interface.
func (step StepSetCircleSharing) Get(builder Builder, buffer io.Writer) PipelineBehavior {

	const location = "build.StepSetCircleSharing.Get"

	if step.Method == "post" {
		return Continue()
	}

	streamBuilder, isStreamBuilder := builder.(Stream)

	if !isStreamBuilder {
		return Halt().WithError(derp.BadRequest(location, "Builder is not a StreamBuilder"))
	}

	// Calculate the value object for this step
	value := step.calculateValue(streamBuilder._stream)
	schema := step.schema()
	element, err := step.form(builder.lookupProvider())

	if err != nil {
		return Halt().WithError(derp.Wrap(err, location, "Building form for StepSetCircleSharing"))
	}

	f := form.New(schema, element)

	// Write the rest of the HTML that contains the form
	b := html.New()

	// Heading
	b.H2().Class("margin-none", "flex-grow").InnerText(step.Title).Close()
	b.Div().Class("margin-top-sm text-lg margin-bottom-lg").InnerText(step.Message).Close()

	formHTML, err := f.Editor(value, builder.lookupProvider())

	if err != nil {
		return Halt().WithError(derp.Wrap(err, location, "Rendering form for StepSetCircleSharing"))
	}

	b.WriteString(formHTML) // #nosec G104 -- html.Builder embeds *strings.Builder, whose WriteString is documented to always return a nil error
	b.CloseAll()

	result := WrapForm(
		builder.RelativeURL(),
		b.String(),
		"application/x-www-form-urlencoded",
		"submit-label:"+step.Button,
		"next:"+"/@me/settings/circles",
		"next-label:Manage Circles &rarr;",
	)

	// Write the result to the buffer
	if _, err := io.WriteString(buffer, result); err != nil {
		return Halt().WithError(derp.Wrap(err, location, "Writing HTML to buffer"))
	}

	return nil
}

// Post applies this step during a POST request. Implements the Step interface.
func (step StepSetCircleSharing) Post(builder Builder, _ io.Writer) PipelineBehavior {

	const location = "build.StepSetCircleSharing.Post"

	if step.Method == "get" {
		return Continue()
	}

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
	stream.Groups[step.Role] = id.NewSlice()
	stream.Circles[step.Role] = id.NewSlice()

	for _, permission := range values["circles"] {

		// Verify we have a valid CircleID, then add it to the list of allowed Circles
		circleID, err := primitive.ObjectIDFromHex(permission)

		if err != nil {
			return Halt().WithError(derp.Wrap(err, location, "Invalid CircleID in form input"))
		}

		// If "Anonymous" permissions are allowed, then that's all we need.
		if circleID == model.MagicGroupIDAnonymous {
			stream.Circles[step.Role] = id.NewSlice()
			break
		}

		// RULE: "Not Shared" grants the role to no one, so only the author keeps access.  Its button carries
		// the Owners ID as a marker, because storing that Group would also admit the domain's owners.
		if circleID == model.MagicGroupIDOwners {
			return nil
		}

		// Otherwise, add the CircleID to the list of allowed Circles
		stream.Circles[step.Role] = append(stream.Circles[step.Role], circleID)
	}

	// If no privileges have been set, then we allow Anonymous by default
	if len(stream.Circles[step.Role]) == 0 {
		stream.Groups[step.Role] = id.Slice{model.MagicGroupIDAnonymous}
	}

	// Done!
	return nil
}

// schema returns the validating schema for this form
func (step StepSetCircleSharing) schema() schema.Schema {
	return schema.Schema{
		Element: schema.Object{
			Properties: map[string]schema.Element{
				"circles": schema.Array{Items: schema.String{}},
			},
		},
	}
}

// form returns the form to be displayed
func (step StepSetCircleSharing) form(lookupProvider form.LookupProvider) (form.Element, error) {

	// Build the form element
	result := form.Element{
		Type: "layout-vertical",
		Children: []form.Element{
			{
				Type:        "check-button",
				Path:        "circles",
				Label:       "Share with Everyone",
				Description: "Publicly visible to everyone on the Internet, signed in or not.",
				Options: mapof.Template{
					"icon":   "globe",
					"class":  "checkbutton-public",
					"value":  model.MagicGroupIDAnonymous,
					"script": "on change if my.checked tell .checkbutton-circle set your.checked to false end set .checkbutton-private.checked to false else set my.checked to true",
				},
			},
			{
				Type:        "check-button",
				Path:        "circles",
				Label:       "Not Shared",
				Description: "Visible only to you.",
				Options: mapof.Template{
					"icon":   "lock",
					"class":  "checkbutton-private",
					"value":  model.MagicGroupIDOwners,
					"script": "on change if my.checked tell .checkbutton-circle set your.checked to false end set .checkbutton-public.checked to false else set my.checked to true",
				},
			},
		},
	}

	// If circles are defined, then include this option here.
	if circles := lookupProvider.Group("circles").Get(); len(circles) > 0 {
		result.Children = append(result.Children, form.Element{
			Type:  "check-button-group",
			Path:  "circles",
			Label: "These Circles Only",
			Options: mapof.Template{
				"class":    "checkbutton-circle",
				"provider": "circles",
				"script":   "on change if my.checked then set .checkbutton-public.checked to false then set .checkbutton-private.checked to false",
			},
		})

	} else {

		// Otherwise, add a message about no circles being available
		result.Children = append(result.Children, form.Element{
			Type:        "check-button",
			Label:       "No Circles Defined",
			Description: "Create circles to share this content with specific groups of people.",
			Options: mapof.Template{
				"icon":     "circle",
				"disabled": true,
			},
		})
	}

	return result, nil
}

// calculateValue returns the choice this Stream is shared with: its Circles, "Everyone" when it is
// public, or "Not Shared" otherwise, because a Stream that grants the role to no Group is private.
func (step StepSetCircleSharing) calculateValue(stream *model.Stream) mapof.Object[id.Slice] {

	if circles := stream.Circles[step.Role]; circles.NotEmpty() {
		return mapof.Object[id.Slice]{
			"circles": circles,
		}
	}

	if stream.Groups[step.Role].Contains(model.MagicGroupIDAnonymous) {
		return mapof.Object[id.Slice]{
			"circles": id.Slice{model.MagicGroupIDAnonymous},
		}
	}

	return mapof.Object[id.Slice]{
		"circles": id.Slice{model.MagicGroupIDOwners},
	}
}

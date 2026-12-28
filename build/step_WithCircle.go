package build

import (
	"io"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/model/step"
	"github.com/benpate/derp"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// StepWithCircle is a Step that can update the data.DataMap custom data stored in a Stream
type StepWithCircle struct {
	SubSteps []step.Step
}

// Get renders this step during a GET request. Implements the Step interface.
func (step StepWithCircle) Get(builder Builder, buffer io.Writer) PipelineBehavior {
	return step.execute(builder, buffer, ActionMethodGet)
}

// Post updates the stream with approved data from the request body.
func (step StepWithCircle) Post(builder Builder, buffer io.Writer) PipelineBehavior {
	return step.execute(builder, buffer, ActionMethodPost)
}

// execute performs this step's work for either a GET or a POST
func (step StepWithCircle) execute(builder Builder, buffer io.Writer, actionMethod ActionMethod) PipelineBehavior {

	const location = "build.StepWithCircle.execute"

	if !builder.IsAuthenticated() {
		return Halt().WithError(derp.Unauthorized(location, "Anonymous user is not authorized to perform this action"))
	}

	// Try to find the Template for this builder.
	// This *should* work for all builders that use CommonWithTemplate
	template, exists := getTemplate(builder)

	if !exists {
		return Halt().WithError(derp.Internal(location, "This step cannot be used in this Renderer."))
	}

	// Collect required services and values
	factory := builder.factory()
	circle := model.NewCircle()
	circle.UserID = builder.AuthenticatedID()

	if token := builder.QueryParam("circleId"); notNewOrEmpty(token) {

		circleID, err := primitive.ObjectIDFromHex(token)
		if err != nil {
			return Halt().WithError(derp.Wrap(err, location, "Invalid Circle ID", token))
		}

		if err := factory.Circle().LoadByID(builder.session(), builder.AuthenticatedID(), circleID, &circle); err != nil {
			if actionMethod == ActionMethodGet {
				return Halt().WithError(derp.Wrap(err, location, "Loading Circle", circleID))
			}
			// Fall through for POSTS..  we're just creating a new circle.
		}
	}

	// Create a new builder tied to the Circle record
	subBuilder, err := NewModel(factory, builder.session(), builder.request(), builder.response(), template, &circle, builder.actionID())

	if err != nil {
		return Halt().WithError(derp.Wrap(err, location, "Creating sub-builder"))
	}

	// Execute the POST build pipeline on the child
	result := Pipeline(step.SubSteps).Execute(factory, subBuilder, buffer, actionMethod)
	result.Error = derp.WrapIf(result.Error, location, "Executing steps for child")

	return UseResult(result)
}

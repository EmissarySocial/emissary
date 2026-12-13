package build

import (
	"io"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/model/step"
	"github.com/benpate/derp"
)

// StepWithPrevSibling is a Step that can update the data.DataMap custom data stored in a Stream
type StepWithPrevSibling struct {
	SubSteps []step.Step
}

// Get renders this step during a GET request. Implements the Step interface.
func (step StepWithPrevSibling) Get(builder Builder, buffer io.Writer) PipelineBehavior {
	return step.execute(builder, buffer, ActionMethodGet)
}

// Post executes the subSteps on the parent Stream
func (step StepWithPrevSibling) Post(builder Builder, buffer io.Writer) PipelineBehavior {
	return step.execute(builder, buffer, ActionMethodPost)
}

// Post executes the subSteps on the parent Stream
func (step StepWithPrevSibling) execute(builder Builder, buffer io.Writer, actionMethod ActionMethod) PipelineBehavior {

	const location = "build.StepWithPrevSibling.execute"

	// RULE: This step can only run on a Stream builder
	streamBuilder, isStream := builder.(Stream)

	if !isStream {
		return Halt().WithError(derp.Internal(location, "Builder must be a Stream builder"))
	}

	var sibling model.Stream

	factory := builder.factory()
	stream := streamBuilder._stream

	if err := factory.Stream().LoadPrevSibling(builder.session(), stream.ParentID, stream.Rank, &sibling); err != nil {
		return Halt().WithError(derp.Wrap(err, location, "Listing parent"))
	}

	// Make a builder with the new parent stream
	// TODO: Is "view" really the best action to use here??
	siblingBuilder, err := NewStreamWithoutTemplate(streamBuilder.factory(), streamBuilder.session(), streamBuilder.request(), streamBuilder.response(), &sibling, "view")

	if err != nil {
		return Halt().WithError(derp.Wrap(err, location, "Creating builder for sibling"))
	}

	// Execute the POST build pipeline on the parent
	result := Pipeline(step.SubSteps).Execute(factory, siblingBuilder, buffer, actionMethod)
	result.Error = derp.WrapIf(result.Error, location, "Executing steps for parent")
	return UseResult(result)
}

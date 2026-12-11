package build

import (
	"io"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/model/step"
	"github.com/benpate/derp"
)

// StepWithNextSibling is a Step that can update the data.DataMap custom data stored in a Stream
type StepWithNextSibling struct {
	SubSteps []step.Step
}

// Get renders this step during a GET request. Implements the Step interface.
func (step StepWithNextSibling) Get(builder Builder, buffer io.Writer) PipelineBehavior {
	return step.execute(builder, buffer, ActionMethodGet)
}

// Post executes the subSteps on the parent Stream
func (step StepWithNextSibling) Post(builder Builder, buffer io.Writer) PipelineBehavior {
	return step.execute(builder, buffer, ActionMethodPost)
}

// Post executes the subSteps on the parent Stream
func (step StepWithNextSibling) execute(builder Builder, buffer io.Writer, actionMethod ActionMethod) PipelineBehavior {

	const location = "build.StepWithNextSibling.execute"

	// RULE: This step can only run on a Stream builder
	streamBuilder, isStream := builder.(Stream)

	if !isStream {
		return Halt().WithError(derp.Internal(location, "Builder must be a Stream builder"))
	}

	var sibling model.Stream

	factory := builder.factory()
	stream := streamBuilder._stream

	if err := factory.Stream().LoadNextSibling(builder.session(), stream.ParentID, stream.Rank, &sibling); err != nil {
		return Halt().WithError(derp.Wrap(err, location, "Listing parent"))
	}

	// Make a builder with the new parent stream
	// TODO: LOW: Is "view" really the best action to use here??
	siblingBuilder, err := NewStreamWithoutTemplate(streamBuilder.factory(), builder.session(), streamBuilder.request(), streamBuilder.response(), &sibling, "view")

	if err != nil {
		return Halt().WithError(derp.Wrap(err, location, "Creating builder for sibling"))
	}

	// execute the POST build pipeline on the parent
	result := Pipeline(step.SubSteps).Execute(factory, siblingBuilder, buffer, actionMethod)
	result.Error = derp.WrapIf(result.Error, location, "Executing steps for parent")

	return UseResult(result)
}

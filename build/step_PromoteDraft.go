package build

import (
	"io"

	"github.com/benpate/derp"
	"github.com/benpate/rosetta/sliceof"
)

// StepStreamPromoteDraft is a Step that can copy the Container from a StreamDraft into its corresponding Stream
type StepStreamPromoteDraft struct {
	StateID string
	Omit    sliceof.String
}

// Get renders this step during a GET request. Implements the Step interface.
func (step StepStreamPromoteDraft) Get(builder Builder, _ io.Writer) PipelineBehavior {
	return nil
}

// Post copies relevant information from the draft into the primary stream, then deletes the draft
func (step StepStreamPromoteDraft) Post(builder Builder, _ io.Writer) PipelineBehavior {

	const location = "build.StepStreamPromoteDraft.Post"

	// RULE: This step can only run on a Stream builder
	streamBuilder, isStream := builder.(Stream)

	if !isStream {
		return Halt().WithError(derp.Internal(location, "Builder must be a Stream builder"))
	}

	factory := builder.factory()

	// Try to load the draft from the database, overwriting the stream already in the builder
	stream, err := factory.StreamDraft().Promote(builder.session(), builder.objectID(), step.StateID, step.Omit)

	if err != nil {
		return Halt().WithError(derp.Wrap(err, location, "Publishing draft"))
	}

	// Push the newly updated stream back to the builder so that subsequent
	// steps (e.g. publish) can use the correct data.
	streamBuilder._stream.Update(stream)

	return nil
}

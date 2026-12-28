package build

import (
	"io"
)

// StepSetFramePolicy is a Step that chooses which websites may show the page in a frame
type StepSetFramePolicy struct {
	Allow string
}

// Get sets the frame policy during a GET request. Implements the Step interface.
func (step StepSetFramePolicy) Get(_ Builder, _ io.Writer) PipelineBehavior {
	return step.setFramePolicy()
}

// Post sets the frame policy during a POST request. Implements the Step interface.
func (step StepSetFramePolicy) Post(_ Builder, _ io.Writer) PipelineBehavior {
	return step.setFramePolicy()
}

// setFramePolicy replaces the default frame headers that middleware.SecurityHeaders set.
// NewSetFramePolicy accepts only "all", so every website may frame the page.
func (step StepSetFramePolicy) setFramePolicy() PipelineBehavior {

	// RULE: This replaces the whole CSP header, so a future script policy must be merged in here too
	return Continue().
		WithHeader("Content-Security-Policy", "frame-ancestors *").
		WithoutHeader("X-Frame-Options")
}

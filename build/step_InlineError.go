package build

import (
	"io"
	"text/template"
)

// StepInlineError is a Step that can build a Stream into HTML
type StepInlineError struct {
	Message *template.Template
}

// Get builds the Stream HTML to the context
func (step StepInlineError) Get(builder Builder, buffer io.Writer) PipelineBehavior {
	return nil
}

// Post applies this step during a POST request. Implements the Step interface.
func (step StepInlineError) Post(builder Builder, buffer io.Writer) PipelineBehavior {
	result := executeTemplate(step.Message, builder)

	if err := writeInlineError(buffer, result); err != nil {
		return Halt().WithError(err)
	}

	return Halt().WithHeader("HX-Reswap", "innerHTML").WithHeader("HX-Retarget", "#htmx-response-message")
}

// writeInlineError writes a message as red text, in the form that inline-error displays it
func writeInlineError(buffer io.Writer, message string) error {
	_, err := buffer.Write([]byte(`<span class="text-red">` + message + `</span>`))
	return err
}

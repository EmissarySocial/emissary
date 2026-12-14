package build

import (
	"io"
	"text/template"
)

// StepInlineSuccess is a Step that can build a Stream into HTML
type StepInlineSuccess struct {
	Message *template.Template
	Href    *template.Template
}

// Get builds the Stream HTML to the context
func (step StepInlineSuccess) Get(builder Builder, buffer io.Writer) PipelineBehavior {
	return nil
}

// Post applies this step during a POST request. Implements the Step interface.
func (step StepInlineSuccess) Post(builder Builder, buffer io.Writer) PipelineBehavior {
	result := executeTemplate(step.Message, builder)
	href := executeTemplate(step.Href, builder)

	if err := writeInlineSuccess(buffer, result, href); err != nil {
		return Halt().WithError(err)
	}

	return Halt().WithHeader("HX-Reswap", "innerHTML").WithHeader("HX-Retarget", "#htmx-response-message")
}

// writeInlineSuccess writes a message as green text, or as a link when href is not empty,
// in the form that inline-success displays it
func writeInlineSuccess(buffer io.Writer, message, href string) error {

	// If we have an HREF, then wrap the result in an anchor tag
	if href != "" {
		message = `<a href="` + href + `" class="margin-left-sm">` + message + `</a>`
	} else {
		// Otherwise, write the result as green text.
		message = `<span class="text-green margin-left-sm">` + message + `</span>`
	}

	_, err := buffer.Write([]byte(message))
	return err
}

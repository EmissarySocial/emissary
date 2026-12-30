package build

import (
	stdhtml "html"
	"net/http"

	"github.com/benpate/derp"
)

// InlineError is an error whose message is shown inside the form that was posted, not on an error page
type InlineError struct {
	err        error  // The error that stopped the request
	target     string // CSS selector of the element that shows the message
	isReported bool   // TRUE if this error belongs in the error log
}

// NewInlineError returns an InlineError that is reported, and shown in the #htmx-response-message element
func NewInlineError(err error) InlineError {
	return InlineError{
		err:        err,
		target:     "#htmx-response-message",
		isReported: true,
	}
}

// newFormMistake returns an InlineError for something the visitor can correct, which is not reported
func newFormMistake(target string, message string) InlineError {
	return InlineError{
		err:    derp.Validation(message),
		target: target,
	}
}

// Error implements the error interface
func (inline InlineError) Error() string {
	return inline.err.Error()
}

// Unwrap returns the error that stopped the request, so its status code is still readable
func (inline InlineError) Unwrap() error {
	return inline.err
}

// Write reports this error, and sends its message to the element that shows it
func (inline InlineError) Write(response http.ResponseWriter) error {

	if inline.isReported {
		derp.Report(inline.err)
	}

	// Content-Type must be explicit: Go's sniffer doesn't recognize `<span` as HTML, so an
	// unlabeled fragment goes out as text/plain and renders as raw markup anywhere the
	// browser shows the response directly (BUG-109's headline symptom).
	response.Header().Set("Content-Type", "text/html; charset=utf-8")
	response.Header().Set("HX-Reswap", "innerHTML")
	response.Header().Set("HX-Retarget", inline.target)
	response.WriteHeader(http.StatusOK)

	// Escape the message: error text can echo fragments of remote/user input, and this span
	// is swapped into the page as raw HTML.
	message := stdhtml.EscapeString(inlineErrorMessage(inline.err))

	if _, err := response.Write([]byte(`<span class="text-red">` + message + `</span>`)); err != nil {
		return derp.Wrap(err, "build.InlineError.Write", "Writing response", inline.err)
	}

	// Oops! ...I did it again
	return nil
}

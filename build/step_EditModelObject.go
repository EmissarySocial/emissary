package build

import (
	"io"
	"strings"
	"text/template"

	"github.com/EmissarySocial/emissary/tools/formdata"
	"github.com/benpate/derp"
	"github.com/benpate/form"
)

// StepEditModelObject is an action that can add new sub-streams to the domain.
type StepEditModelObject struct {
	Form      form.Element
	ThemeForm bool
	Options   []*template.Template
}

// Get displays a modal form that lets users enter data for their new model object.
func (step StepEditModelObject) Get(builder Builder, buffer io.Writer) PipelineBehavior {

	const location = "build.StepEditModelObject.Get"

	// Evaluate options to pass into the form.
	optionStrings := step.getOptions(builder)

	// Try to build the Form HTML
	schema := builder.schema()
	element, err := step.getForm(builder)

	if err != nil {
		return Halt().WithError(derp.Wrap(err, location, "Getting form"))
	}

	result, err := form.Editor(schema, element, builder.object(), builder.lookupProvider(), optionStrings...)

	if err != nil {
		return Halt().WithError(derp.Wrap(err, location, "Generating form"))
	}

	// Wrap the form layout in a <form> element
	result = WrapForm(builder.RelativeURL(), result, element.Encoding(), optionStrings...)

	// Write to the result buffer
	if _, err := io.WriteString(buffer, result); err != nil {
		return Halt().WithError(derp.Wrap(err, "build.StepEditModelObject.Get", "Writing form HTML to buffer"))
	}

	// Retire in Cabo.
	return nil
}

// Post initializes a new model object, populates it with data from the form, then saves it to the database.
func (step StepEditModelObject) Post(builder Builder, _ io.Writer) PipelineBehavior {

	const location = "build.StepEditModelObject.Post"

	// RULE: Read the request body only, because the form posts back to its own URL and a
	// query value would arrive as a second value for the same field (BUG-006248)
	values, err := formdata.ParseBody(builder.request())

	if err != nil {
		return Halt().WithError(derp.Wrap(err, location, "Parsing form values"))
	}

	// RULE: Save through the options that Get drew with, because a field the options hide
	// must never be written, and a missing option reads as FALSE (BUG-334)
	element, err := step.getForm(builder)

	if err != nil {
		return Halt().WithError(derp.Wrap(err, location, "Getting form"))
	}

	stepForm := form.New(builder.schema(), element, step.getOptions(builder)...)

	// Apply request body to the object (limited and validated by the form schema)
	object := builder.object()

	if err := stepForm.SetURLValues(object, values, builder.lookupProvider()); err != nil {
		return Halt().WithError(derp.Wrap(err, location, "Applying request body to model object"))
	}

	// Success!
	return nil
}

// getOptions renders the step's option templates for this request, leaving out "delete" options on a new object.
func (step StepEditModelObject) getOptions(builder Builder) []string {

	result := make([]string, 0, len(step.Options))

	for _, option := range step.Options {

		optionString := executeTemplate(option, builder)

		// Remove "delete" options from new objects.
		if builder.object().IsNew() && strings.HasPrefix(optionString, "delete:") {
			continue
		}

		// Otherwise, generate the text string for the option.
		result = append(result, optionString)
	}

	return result
}

// getForm returns the form this step edits with: its own, or the Theme's form on a Domain builder
func (step StepEditModelObject) getForm(builder Builder) (form.Element, error) {

	const location = "build.StepEditModelObject.getForm"

	if !step.ThemeForm {
		return step.Form, nil
	}

	// RULE: Only a Builder with a PropertyForm (the Domain builder) can supply the Theme's form
	getter, ok := builder.(PropertyFormGetter)

	if !ok {
		return form.Element{}, derp.Internal(location, "Step 'edit' with 'theme-form' requires a Domain builder")
	}

	return getter.PropertyForm(), nil
}

package step

import (
	"text/template"

	"github.com/benpate/derp"
	"github.com/benpate/form"
	"github.com/benpate/rosetta/mapof"
)

// EditModelObject is an action that can add new sub-streams to the domain.
type EditModelObject struct {
	Form      form.Element
	ThemeForm bool
	Options   []*template.Template
}

// NewEditModelObject returns a fully initialized EditModelObject record, or an error
// unless the step names exactly one of a form or the Theme's form
func NewEditModelObject(stepInfo mapof.Any, funcMap template.FuncMap) (EditModelObject, error) {

	const location = "model.step.NewEditModelObject"

	formElement := form.NewElement()
	themeForm := stepInfo.GetBool("theme-form")

	if formObject := stepInfo.GetAny("form"); formObject != nil {

		var err error

		// Parse the form definition
		formElement, err = form.Parse(stepInfo.GetAny("form"))

		if err != nil {
			return EditModelObject{}, derp.Wrap(err, location, "Invalid 'form'", stepInfo)
		}
	}

	// RULE: A step edits with its own form or the Theme's, never neither and never both
	if formElement.IsEmpty() && !themeForm {
		return EditModelObject{}, derp.BadRequest(location, "Step 'edit' requires a 'form', or 'theme-form: true' on a Domain Template")
	}

	if !formElement.IsEmpty() && themeForm {
		return EditModelObject{}, derp.BadRequest(location, "Step 'edit' may not have both a 'form' and 'theme-form: true'")
	}

	// Parse options
	options := stepInfo.GetSliceOfString("options")
	optionTemplates := make([]*template.Template, len(options))

	for index, option := range options {
		template, err := template.New("option").Funcs(funcMap).Parse(option)

		if err != nil {
			return EditModelObject{}, derp.Wrap(err, location, "Invalid 'options'", stepInfo)
		}

		optionTemplates[index] = template
	}

	return EditModelObject{
		Form:      formElement,
		ThemeForm: themeForm,
		Options:   optionTemplates,
	}, nil
}

// Name returns the name of the step, which is used in debugging.
func (step EditModelObject) Name() string {
	return "edit"
}

// GetForm returns the form rendered by this step.
func (step EditModelObject) GetForm() form.Element {
	return step.Form
}

// RequiredModel returns the name of the model object that MUST be present in the Template.
// If this value is not empty, then the Template MUST use this model object.
func (step EditModelObject) RequiredModel() string {

	// RULE: Only the Domain builder has a Theme form
	if step.ThemeForm {
		return "Domain"
	}

	return ""
}

// RequiredStates returns a slice of states that must be defined any Template that uses this Step
func (step EditModelObject) RequiredStates() []string {
	return []string{}
}

// RequiredRoles returns a slice of roles that must be defined any Template that uses this Step
func (step EditModelObject) RequiredRoles() []string {
	return []string{}
}

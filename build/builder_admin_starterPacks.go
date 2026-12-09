package build

import (
	"bytes"
	"html/template"
	"net/http"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/schema"
	"github.com/rs/zerolog/log"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// StarterPack is a builder for the admin/starterPacks page.
// It can only be accessed by a Domain Owner
type StarterPack struct {
	_starterPack *model.StarterPack
	CommonWithTemplate
}

// NewStarterPack returns a fully initialized `StarterPack` builder
func NewStarterPack(factory Factory, session data.Session, request *http.Request, response http.ResponseWriter, template model.Template, starterPack *model.StarterPack, actionID string) (StarterPack, error) {

	const location = "build.NewStarterPack"

	// Create the underlying Common builder
	common, err := NewCommonWithTemplate(factory, session, request, response, template, starterPack, actionID)

	if err != nil {
		return StarterPack{}, derp.Wrap(err, location, "Creating common builder")
	}

	// RULE: Only Domain Owners may manage Starter Packs
	if !common._authorization.DomainOwner {
		return StarterPack{}, derp.Forbidden(location, "Must be domain owner to continue")
	}

	return StarterPack{
		_starterPack:       starterPack,
		CommonWithTemplate: common,
	}, nil
}

/******************************************
 * Renderer Interface
 ******************************************/

// Render generates the HTML for this StarterPack page
func (w StarterPack) Render() (template.HTML, error) {

	var buffer bytes.Buffer

	// Execute step (write HTML to buffer, update context)
	status := Pipeline(w._action.Steps).Get(w._factory, &w, &buffer)

	if status.Error != nil {
		err := derp.Wrap(status.Error, "build.StarterPack.Render", "Generating HTML")
		derp.Report(err)
		return "", err
	}

	// Success!
	status.Apply(w._response)
	return template.HTML(buffer.String()), nil // #nosec G203 -- buffer holds the action pipeline's own rendered output, already escaped by html/template
}

// View executes a separate view for this StarterPack
func (w StarterPack) View(actionID string) (template.HTML, error) {

	builder, err := NewStarterPack(w._factory, w._session, w._request, w._response, w._template, w._starterPack, actionID)

	if err != nil {
		return template.HTML(""), derp.Wrap(err, "build.StarterPack.View", "Creating StarterPack builder")
	}

	return builder.Render()
}

// NavigationID returns the top-level navigation item to highlight. Implements the Builder interface.
func (w StarterPack) NavigationID() string {
	return "admin"
}

// Permalink returns the permanent URL of the record being built. Implements the Builder interface.
func (w StarterPack) Permalink() string {
	return w.Host() + w.BasePath()
}

// BasePath returns the URL path of this object, without any action. Implements the Builder interface.
func (w StarterPack) BasePath() string {
	return "/admin/starterPacks/" + w.StarterPackID()
}

// Token returns the URL token of the record being built. Implements the Builder interface.
func (w StarterPack) Token() string {
	return "starterPacks"
}

// PageTitle returns the human-friendly title to display at the top of the page. Implements the Builder interface.
func (w StarterPack) PageTitle() string {
	return "Starter Packs"
}

// object returns the model object being built. Implements the Builder interface.
func (w StarterPack) object() data.Object {
	return w._starterPack
}

// objectID returns the unique ID of the object being built. Implements the Builder interface.
func (w StarterPack) objectID() primitive.ObjectID {
	return w._starterPack.StarterPackID
}

// objectType returns the name of the model type being built. Implements the Builder interface.
func (w StarterPack) objectType() string {
	return "StarterPack"
}

// schema returns the rosetta schema that validates this object. Implements the Builder interface.
func (w StarterPack) schema() schema.Schema {
	return schema.New(model.StarterPackSchema())
}

// service returns the ModelService that backs this Builder. Implements the Builder interface.
func (w StarterPack) service() service.ModelService {
	return w._factory.StarterPack()
}

// clone returns a copy of this Builder, pointed at a different action. Implements the Builder interface.
func (w StarterPack) clone(action string) (Builder, error) {
	return NewStarterPack(w._factory, w._session, w._request, w._response, w._template, w._starterPack, action)
}

// debug writes this Builder's state to the console. Implements the Builder interface.
func (w StarterPack) debug() {
	log.Debug().Interface("object", w.object()).Msg("builder_admin_starterPack")
}

/******************************************
 * Other Data Accessors
 ******************************************/

// IsAdminBuilder returns TRUE, since StarterPacks are edited only in the admin console
func (w StarterPack) IsAdminBuilder() bool {
	return true
}

// StarterPackID returns the unique ID of the StarterPack being built, as a string
func (w StarterPack) StarterPackID() string {
	if w._starterPack == nil {
		return ""
	}
	return w._starterPack.StarterPackID.Hex()
}

// Title returns the name of the StarterPack being built
func (w StarterPack) Title() string {
	if w._starterPack == nil {
		return ""
	}
	return w._starterPack.Title()
}

// StarterPacks returns every StarterPack on this Domain, in rank order
func (w StarterPack) StarterPacks() []model.StarterPack {

	result, err := w._factory.StarterPack().Query(w._session, exp.All(), option.SortAsc("rank"), option.SortAsc("createDate"))

	if err != nil {
		derp.Report(derp.Wrap(err, "build.StarterPack.StarterPacks", "Loading StarterPacks"))
	}

	return result
}

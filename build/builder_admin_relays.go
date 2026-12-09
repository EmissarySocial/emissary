package build

import (
	"bytes"
	"html/template"
	"net/http"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/schema"
	"github.com/rs/zerolog/log"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Relay is a builder for the admin/relays page.
// It can only be accessed by a Domain Owner
type Relay struct {
	_relay *model.Relay
	CommonWithTemplate
}

// NewRelay returns a fully initialized `Relay` builder.
func NewRelay(factory Factory, session data.Session, request *http.Request, response http.ResponseWriter, template model.Template, relay *model.Relay, actionID string) (Relay, error) {

	const location = "build.NewRelay"

	// Create the underlying Common builder
	common, err := NewCommonWithTemplate(factory, session, request, response, template, relay, actionID)

	if err != nil {
		return Relay{}, derp.Wrap(err, location, "Creating common builder")
	}

	// RULE: Only a Domain Owner chooses where this domain's posts go
	if !common._authorization.DomainOwner {
		return Relay{}, derp.Forbidden(location, "Must be domain owner to continue")
	}

	return Relay{
		_relay:             relay,
		CommonWithTemplate: common,
	}, nil
}

/******************************************
 * Renderer Interface
 ******************************************/

// Render generates the string value for this Relay
func (w Relay) Render() (template.HTML, error) {

	var buffer bytes.Buffer

	// Execute step (write HTML to buffer, update context)
	status := Pipeline(w._action.Steps).Get(w._factory, &w, &buffer)

	if status.Error != nil {
		err := derp.Wrap(status.Error, "build.Relay.Render", "Generating HTML")
		derp.Report(err)
		return "", err
	}

	// Success!
	status.Apply(w._response)
	return template.HTML(buffer.String()), nil // #nosec G203 -- buffer holds the action pipeline's own rendered output, already escaped by html/template
}

// View executes a separate view for this Relay
func (w Relay) View(actionID string) (template.HTML, error) {

	builder, err := NewRelay(w._factory, w._session, w._request, w._response, w._template, w._relay, actionID)

	if err != nil {
		return template.HTML(""), derp.Wrap(err, "build.Relay.View", "Creating builder")
	}

	return builder.Render()
}

// NavigationID returns the top-level navigation item to highlight. Implements the Builder interface.
func (w Relay) NavigationID() string {
	return "admin"
}

// Token returns the URL token of the record being built. Implements the Builder interface.
func (w Relay) Token() string {
	return "relays"
}

// PageTitle returns the human-friendly title to display at the top of the page. Implements the Builder interface.
func (w Relay) PageTitle() string {
	return "Settings"
}

// Permalink returns the permanent URL of the record being built. Implements the Builder interface.
func (w Relay) Permalink() string {
	return w.Host() + "/admin/relays/" + w.ID()
}

// BasePath returns the URL path of this object, without any action. Implements the Builder interface.
func (w Relay) BasePath() string {
	return "/admin/relays/" + w.ID()
}

// object returns the model object being built. Implements the Builder interface.
func (w Relay) object() data.Object {
	return w._relay
}

// objectID returns the unique ID of the object being built. Implements the Builder interface.
func (w Relay) objectID() primitive.ObjectID {
	return w._relay.RelayID
}

// objectType returns the name of the model type being built. Implements the Builder interface.
func (w Relay) objectType() string {
	return "Relay"
}

// schema returns the rosetta schema that validates this object. Implements the Builder interface.
func (w Relay) schema() schema.Schema {
	return schema.New(model.RelaySchema())
}

// service returns the ModelService that backs this Builder. Implements the Builder interface.
func (w Relay) service() service.ModelService {
	return w._factory.Relay()
}

// clone returns a copy of this Builder, pointed at a different action. Implements the Builder interface.
func (w Relay) clone(action string) (Builder, error) {
	return NewRelay(w._factory, w._session, w._request, w._response, w._template, w._relay, action)
}

/******************************************
 * Relay Data
 ******************************************/

// ID returns the unique ID of the Relay being built, as a string
func (w Relay) ID() string {
	return w._relay.RelayID.Hex()
}

// Label returns the label of the Relay being built
func (w Relay) Label() string {
	return w._relay.Label
}

// InboxURL returns the inbox URL of the Relay being built
func (w Relay) InboxURL() string {
	return w._relay.InboxURL
}

// InboxHost returns the hostname of the Relay's inbox
func (w Relay) InboxHost() string {
	return w._relay.InboxHost()
}

// WebsiteURL returns the address of the Relay's home page, or "" when its inbox is not a web address
func (w Relay) WebsiteURL() string {
	return w._relay.WebsiteURL()
}

// StateID returns the Relay's state, which is one of the model.RelayState* constants
func (w Relay) StateID() string {
	return w._relay.StateID.Value()
}

// StateLabel returns a human-friendly description of the Relay's state
func (w Relay) StateLabel() string {
	return w._relay.StateLabel()
}

// IsCustom returns TRUE if an owner added the Relay being built by hand, so it can be renamed and deleted
func (w Relay) IsCustom() bool {
	return w._relay.IsCustom
}

// PolicyLabel returns a human-friendly description of who may subscribe to the Relay being built
func (w Relay) PolicyLabel() string {
	return w._relay.PolicyLabel()
}

// Location returns the place the Relay being built serves, if the catalog names one
func (w Relay) Location() string {
	return w._relay.Location
}

// Focus returns the audience, language, or subject the Relay being built states, if the catalog names one
func (w Relay) Focus() string {
	return w._relay.Focus
}

// Sites returns the number of sites the Relay being built served when the catalog surveyed it
func (w Relay) Sites() int {
	return w._relay.Sites
}

// Software returns the software the Relay being built runs, as the catalog reports it
func (w Relay) Software() string {
	return w._relay.Software
}

/******************************************
 * Other Data Accessors
 ******************************************/

// IsAdminBuilder returns TRUE because Relay is an admin route.
func (w Relay) IsAdminBuilder() bool {
	return true
}

// Relays returns a QueryBuilder over every relay on this domain, from the catalog or added by hand,
// which the page sorts by the column it chooses
func (w Relay) Relays() *QueryBuilder[model.Relay] {
	result := NewQueryBuilder[model.Relay](w._factory.Relay(), w._session, exp.All())
	return &result
}

/******************************************
 * Debugging Methods
 ******************************************/

// debug writes this Builder's state to the console. Implements the Builder interface.
func (w Relay) debug() {
	log.Debug().Interface("object", w.object()).Msg("builder_admin_relays")
}

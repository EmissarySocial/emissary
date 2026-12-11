package build

import (
	"bytes"
	"html/template"
	"net/http"
	"slices"
	"sort"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/service/providers"
	"github.com/EmissarySocial/emissary/tools/dataset"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	builder "github.com/benpate/exp-builder"
	"github.com/benpate/form"
	"github.com/benpate/rosetta/list"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/schema"
	"github.com/benpate/rosetta/sliceof"
	"github.com/rs/zerolog/log"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Domain is the builder for the admin/domain page
// It can only be accessed by a Domain Owner
type Domain struct {
	_provider       *service.Provider
	_writableDomain *model.WritableDomain

	CommonWithTemplate
}

// NewDomain returns a fully initialized `Domain` builder.
func NewDomain(factory Factory, session data.Session, request *http.Request, response http.ResponseWriter, template model.Template, actionID string) (Domain, error) {

	const location = "build.NewDomain"

	// Create the common Builder around a record that is loaded below, once the caller is allowed in
	writableDomain := model.NewWritableDomain()
	common, err := NewCommonWithTemplate(factory, session, request, response, template, &writableDomain, actionID)

	if err != nil {
		return Domain{}, derp.Wrap(err, location, "Creating common builder")
	}

	// Verify that the user is a Domain Owner
	if !common._authorization.DomainOwner {
		return Domain{}, derp.Forbidden(location, "Must be domain owner to continue")
	}

	// Edit the stored Domain record, never the cached one that every request shares
	if err := factory.Domain().Load(session, &writableDomain); err != nil {
		return Domain{}, derp.Wrap(err, location, "Loading Domain")
	}

	// Create and return the Domain builder
	result := Domain{
		_provider:          factory.Provider(),
		_writableDomain:    &writableDomain,
		CommonWithTemplate: common,
	}

	return result, nil
}

/******************************************
 * Renderer Interface
 ******************************************/

// Render generates the string value for this Stream
func (w Domain) Render() (template.HTML, error) {

	var buffer bytes.Buffer

	// Execute step (write HTML to buffer, update context)
	status := Pipeline(w._action.Steps).Get(w._factory, &w, &buffer)

	if status.Error != nil {
		err := derp.Wrap(status.Error, "build.Domain.Render", "Generating HTML")
		derp.Report(err)
		return "", err
	}

	// Success!
	status.Apply(w._response)
	return template.HTML(buffer.String()), nil // #nosec G203 -- buffer holds the action pipeline's own rendered output, already escaped by html/template
}

// View executes a separate view for this Group
func (w Domain) View(actionID string) (template.HTML, error) {

	const location = "build.Domain.View"

	builder, err := NewDomain(w._factory, w._session, w._request, w._response, w._template, actionID)

	if err != nil {
		return template.HTML(""), derp.Wrap(err, location, "Creating Group builder")
	}

	return builder.Render()
}

// Token returns the URL token of the record being built. Implements the Builder interface.
func (w Domain) Token() string {
	return list.Second(w.PathList())
	// return w.context().Param("param1")
}

// object returns the model object being built. Implements the Builder interface.
func (w Domain) object() data.Object {
	return w._writableDomain
}

// objectID returns the unique ID of the object being built. Implements the Builder interface.
func (w Domain) objectID() primitive.ObjectID {
	return w._writableDomain.DomainID
}

// objectType returns the name of the model type being built. Implements the Builder interface.
func (w Domain) objectType() string {
	return "Domain"
}

// schema returns the rosetta schema that validates this object. Implements the Builder interface.
func (w Domain) schema() schema.Schema {
	theme := w.Theme(w.ThemeID())
	domainSchema := schema.New(model.DomainSchema())
	domainSchema.Inherit(theme.Schema)
	return domainSchema
}

// service returns the ModelService that backs this Builder. Implements the Builder interface.
func (w Domain) service() service.ModelService {
	return w._factory.Domain()
}

// NavigationID returns the top-level navigation item to highlight. Implements the Builder interface.
func (w Domain) NavigationID() string {
	return "admin"
}

// Permalink returns the permanent URL of the record being built. Implements the Builder interface.
func (w Domain) Permalink() string {
	return w.Host() + "/admin/domains"
}

// BasePath returns the URL path of this object, without any action. Implements the Builder interface.
func (w Domain) BasePath() string {
	return "/admin/domains"
}

// PageTitle returns the human-friendly title to display at the top of the page. Implements the Builder interface.
func (w Domain) PageTitle() string {
	return "Settings"
}

// clone returns a copy of this Builder, pointed at a different action. Implements the Builder interface.
func (w Domain) clone(action string) (Builder, error) {
	return NewDomain(w._factory, w._session, w._request, w._response, w._template, action)
}

/******************************************
 * Other Data Accessors
 ******************************************/

// MLSMode returns the MLS mode of the Domain being built
func (w Domain) MLSMode() string {
	return w._writableDomain.MLSMode
}

// MLSGroupIDs returns the MLS group IDs of the Domain being built
func (w Domain) MLSGroupIDs() sliceof.String {
	return w._writableDomain.MLSGroupIDs
}

// Data returns the named value from this Domain's custom data map
func (w Domain) Data(key string) string {
	return w._writableDomain.Data.GetString(key)
}

// IsAdminBuilder returns TRUE because Domain is an admin route.
func (w Domain) IsAdminBuilder() bool {
	return true
}

// StateID returns the state ID of the Domain being built
func (w Domain) StateID() string {
	return w._writableDomain.StateID
}

// StartupTasks returns the startup tasks of the Domain being built
func (w Domain) StartupTasks() sliceof.String {
	return w._writableDomain.StartupTasks
}

// SearchIndex returns the progress of the Domain's latest search index rebuild, which is empty
// when no rebuild has run
func (w Domain) SearchIndex() model.DomainSearchIndex {

	if w._writableDomain.SearchIndex == nil {
		return model.DomainSearchIndex{}
	}

	return *w._writableDomain.SearchIndex
}

// SearchIndexIsRunning returns TRUE if a search index rebuild is in progress and still reporting
func (w Domain) SearchIndexIsRunning() bool {
	return w.SearchIndex().IsRunning(time.Now().Unix() - service.SearchIndexStaleSeconds)
}

// PropertyForm returns the custom property form for this Domain,
// defined by the Theme that it uses.
func (w Domain) PropertyForm() form.Element {
	return w.Theme(w.ThemeID()).PropertyForm(w._template.TemplateID)
}

/******************************************
 * Registration Methods
 ******************************************/

// RegistrationTemplates returns all available signup templates
func (w Domain) RegistrationTemplates() sliceof.Object[form.LookupCode] {
	result := w._factory.Registration().List()
	slices.SortFunc(result, form.SortLookupCodeByLabel)
	return result
}

// RegistrationTemplate returns the signup template selected for this domain
func (w Domain) RegistrationTemplate() model.Registration {

	// Load the signup style this request asks for
	if template, err := w._factory.Registration().Load(w.RegistrationTemplateID()); err == nil {
		return template
	}

	// Otherwise, just fail.
	return model.NewRegistration("", nil)
}

// RegistrationTemplateID returns the signup style named in the request, or the Domain's saved one when the request names none
func (w Domain) RegistrationTemplateID() string {

	if query := w._request.URL.Query(); query.Has("registrationId") {
		return query.Get("registrationId")
	}

	return w._writableDomain.RegistrationID
}

/******************************************
 * Queries
 ******************************************/

// Followers returns a QueryBuilder that lists the Followers of this Domain's search actor
func (w Domain) Followers() QueryBuilder[model.FollowerSummary] {

	query := builder.NewBuilder().
		String("label").
		ObjectID("groupId")

	criteria := exp.And(
		query.Evaluate(w._request.URL.Query()),
		exp.Equal("parentId", primitive.NilObjectID),
		exp.Equal("type", model.FollowerTypeSearchDomain),
		exp.Equal("deleteDate", 0),
	)

	return NewQueryBuilder[model.FollowerSummary](w._factory.Follower(), w._session, criteria)
}

// Following returns a QueryBuilder that lists the actors this Domain follows
func (w Domain) Following() QueryBuilder[model.FollowingSummary] {

	query := builder.NewBuilder().
		String("label").
		ObjectID("groupId")

	criteria := exp.And(
		query.Evaluate(w._request.URL.Query()),
		exp.Equal("userId", primitive.NilObjectID),
		exp.Equal("deleteDate", 0),
	)

	return NewQueryBuilder[model.FollowingSummary](w._factory.Following(), w._session, criteria)
}

// Groups returns every Group on this Domain, sorted by label
func (w Domain) Groups() (sliceof.Object[model.Group], error) {

	groupService := w._factory.Group()
	criteria := exp.All()

	return groupService.Query(w._session, criteria, option.SortAsc("label"))
}

/******************************************
 * Other Methods
 ******************************************/

// Themes returns every Theme installed on this server, in display order
func (w Domain) Themes() sliceof.Object[model.Theme] {
	themeService := w._factory.Theme()
	result := themeService.List()

	sort.Slice(result, func(i, j int) bool {
		return model.SortThemes(result[i], result[j])
	})

	return result
}

// Providers lists all available external services that can be connected to this domain
func (w Domain) Providers() sliceof.Object[form.LookupCode] {
	return dataset.Providers()
}

// Provider returns the third-party service provider with the provided ID
func (w Domain) Provider(providerID string) providers.Provider {
	result, _ := w._provider.GetProvider(providerID)
	return result
}

// AllConnections lists every external service connection configured for this Domain
func (w Domain) AllConnections() mapof.Object[model.Connection] {
	return w._factory.Connection().AllAsMap(w._session)
}

// debug writes this Builder's state to the console. Implements the Builder interface.
func (w Domain) debug() {
	log.Debug().Interface("object", w.object()).Msg("builder_admin_domain")
}

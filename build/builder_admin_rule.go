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
	builder "github.com/benpate/exp-builder"
	"github.com/benpate/rosetta/schema"
	"github.com/rs/zerolog/log"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Rule is a builder for the admin/rules page
// It can only be accessed by a Domain Owner
type Rule struct {
	_rule *model.Rule
	CommonWithTemplate
}

// NewRule returns a fully initialized `Rule` builder.
func NewRule(factory Factory, session data.Session, request *http.Request, response http.ResponseWriter, rule *model.Rule, template model.Template, actionID string) (Rule, error) {

	const location = "build.NewRule"

	// Create the underlying Common builder
	common, err := NewCommonWithTemplate(factory, session, request, response, template, rule, actionID)

	if err != nil {
		return Rule{}, derp.Wrap(err, location, "Creating common builder")
	}

	// Verify that the user is a Domain Owner
	if !common._authorization.DomainOwner {
		return Rule{}, derp.Forbidden(location, "Must be domain owner to continue")
	}

	// Return the Rule builder
	return Rule{
		_rule:              rule,
		CommonWithTemplate: common,
	}, nil
}

/******************************************
 * Renderer Interface
 ******************************************/

// Render generates the string value for this Stream
func (w Rule) Render() (template.HTML, error) {

	var buffer bytes.Buffer

	// Execute step (write HTML to buffer, update context)
	status := Pipeline(w._action.Steps).Get(w._factory, &w, &buffer)

	if status.Error != nil {
		err := derp.Wrap(status.Error, "build.Rule.Render", "Generating HTML")
		derp.Report(err)
		return "", err
	}

	// Success!
	status.Apply(w._response)
	return template.HTML(buffer.String()), nil // #nosec G203 -- buffer holds the action pipeline's own rendered output, already escaped by html/template
}

// View executes a separate view for this Rule
func (w Rule) View(actionID string) (template.HTML, error) {

	const location = "build.Rule.View"

	builder, err := NewRule(w._factory, w._session, w._request, w._response, w._rule, w._template, actionID)

	if err != nil {
		return template.HTML(""), derp.Wrap(err, location, "Creating Rule builder")
	}

	return builder.Render()
}

// NavigationID returns the top-level navigation item to highlight. Implements the Builder interface.
func (w Rule) NavigationID() string {
	return "admin"
}

// Permalink returns the permanent URL of the record being built. Implements the Builder interface.
func (w Rule) Permalink() string {
	return w.Host() + "/admin/rules/" + w.RuleID()
}

// BasePath returns the URL path of this object, without any action. Implements the Builder interface.
func (w Rule) BasePath() string {
	return "/admin/rules/" + w.RuleID()
}

// Token returns the URL token of the record being built. Implements the Builder interface.
func (w Rule) Token() string {
	return "rules"
}

// PageTitle returns the human-friendly title to display at the top of the page. Implements the Builder interface.
func (w Rule) PageTitle() string {
	return "Settings"
}

// object returns the model object being built. Implements the Builder interface.
func (w Rule) object() data.Object {
	return w._rule
}

// objectID returns the unique ID of the object being built. Implements the Builder interface.
func (w Rule) objectID() primitive.ObjectID {
	return w._rule.RuleID
}

// objectType returns the name of the model type being built. Implements the Builder interface.
func (w Rule) objectType() string {
	return "Rule"
}

// schema returns the rosetta schema that validates this object. Implements the Builder interface.
func (w Rule) schema() schema.Schema {
	return schema.New(model.RuleSchema())
}

// service returns the ModelService that backs this Builder. Implements the Builder interface.
func (w Rule) service() service.ModelService {
	return w._factory.Rule()
}

// clone returns a copy of this Builder, pointed at a different action. Implements the Builder interface.
func (w Rule) clone(action string) (Builder, error) {
	return NewRule(w._factory, w._session, w._request, w._response, w._rule, w._template, action)
}

/******************************************
 * Other Data Accessors
 ******************************************/

// IsAdminBuilder returns TRUE because Rule is an admin route.
func (w Rule) IsAdminBuilder() bool {
	return true
}

// RuleID returns the unique ID of the Rule being built, as a string
func (w Rule) RuleID() string {
	if w._rule == nil {
		return ""
	}
	return w._rule.RuleID.Hex()
}

// IsNew returns TRUE if the Rule being built has not been saved yet
func (w Rule) IsNew() bool {
	if w._rule == nil {
		return true
	}
	return w._rule.IsNew()
}

// Label returns the label of the Rule being built
func (w Rule) Label() string {
	if w._rule == nil {
		return ""
	}
	return w._rule.Label
}

/******************************************
 * Query Builders
 ******************************************/

// ServerWideRules returns a QueryBuilder for the domain-level Rules (owned by no User) that apply to every account on this server
func (w Rule) ServerWideRules() *QueryBuilder[model.Rule] {

	// RULE: "search" matches part of a trigger; "trigger" stays free for the paging cursor
	query := builder.NewBuilder().
		String("type").
		String("action").
		String("search", builder.WithAlias("trigger"), builder.WithDefaultOpContains()).
		String("trigger")

	criteria := exp.And(
		query.Evaluate(w._request.URL.Query()),
		exp.Equal("userId", primitive.NilObjectID),
		exp.Equal("deleteDate", 0),
	)

	result := NewQueryBuilder[model.Rule](w._factory.Rule(), w._session, criteria)

	return &result
}

// CountServerWideRules returns the number of server-wide Rules of every type
func (w Rule) CountServerWideRules() (int64, error) {
	return w.countServerWideRules(exp.All())
}

// CountServerWidePeople returns the number of server-wide Rules that match a person
func (w Rule) CountServerWidePeople() (int64, error) {
	return w.countServerWideRules(exp.Equal("type", model.RuleTypeActor))
}

// CountServerWideServers returns the number of server-wide Rules that match a server
func (w Rule) CountServerWideServers() (int64, error) {
	return w.countServerWideRules(exp.Equal("type", model.RuleTypeDomain))
}

// CountServerWideHashtags returns the number of server-wide Rules that match a hashtag
func (w Rule) CountServerWideHashtags() (int64, error) {
	return w.countServerWideRules(exp.Equal("type", model.RuleTypeTag))
}

// countServerWideRules returns the number of server-wide Rules that also match the criteria
func (w Rule) countServerWideRules(criteria exp.Expression) (int64, error) {

	const location = "build.Rule.countServerWideRules"

	result, err := w._factory.Rule().Count(w._session, exp.And(criteria, exp.Equal("userId", primitive.NilObjectID)))

	if err != nil {
		return 0, derp.Wrap(err, location, "Counting server-wide rules")
	}

	return result, nil
}

// debug writes this Builder's state to the console. Implements the Builder interface.
func (w Rule) debug() {
	log.Debug().Interface("object", w.object()).Msg("builder_admin_rule")
}

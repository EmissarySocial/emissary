package model

import (
	"encoding/json"
	"html/template"
	"io/fs"
	"slices"
	"strings"

	"github.com/EmissarySocial/emissary/tools/templatemap"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/form"
	"github.com/benpate/rosetta/compare"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/schema"
	"github.com/benpate/rosetta/slice"
	"github.com/benpate/rosetta/sliceof"
	"github.com/benpate/rosetta/translate"
)

// Template represents an HTML template used for building Streams
type Template struct {
	TemplateID         string               `json:"templateId"         bson:"templateId"`         // Internal name/token other objects (like streams) will use to reference this Template.
	URL                string               `json:"url"                bson:"url"`                // URL where this template is published
	TemplateRole       string               `json:"templateRole"       bson:"templateRole"`       // Role that this Template performs in the system.  Used to match which streams can be contained by which other streams.
	SocialRole         string               `json:"socialRole"         bson:"socialRole"`         // Role to use for this Template in social integrations (Article, Note, etc)
	SocialRules        translate.Pipeline   `json:"socialRules"        bson:"socialRules"`        // List of rules to convert this Template into a social object
	SocialSchema       schema.Schema        `json:"socialSchema"       bson:"socialSchema"`       // JSON Schema of the properties that SocialRules write, on top of ActivityStreamSchema
	Model              string               `json:"model"              bson:"model"`              // Type of model object that this template works with. (Stream, User, Group, Domain, etc.)
	Extends            sliceof.String       `json:"extends"            bson:"extends"`            // List of templates that this template extends.  The first template in the list is the most important, and the last template in the list is the least important.
	ContainedBy        sliceof.String       `json:"containedBy"        bson:"containedBy"`        // Slice of Templates that can contain Streams that use this Template.
	Label              string               `json:"label"              bson:"label"`              // Human-readable label used in management UI.
	Description        string               `json:"description"        bson:"description"`        // Human-readable long-description text used in management UI.
	Category           string               `json:"category"           bson:"category"`           // Human-readable category (grouping) used in management UI.
	Icon               string               `json:"icon"               bson:"icon"`               // Icon image used in management UI.
	Sort               int                  `json:"sort"               bson:"sort"`               // Sort order used in management UI.
	ChildSortType      string               `json:"childSortType"      bson:"childSortType"`      // SortType used to display children
	ShareWithChildren  bool                 `json:"shareWithChildren"  bson:"shareWithChildren"`  // TRUE if Streams using this Template stamp their sharing (Groups, Circles, Products, and ReplyPolicy) on every child Stream
	ChildSortDirection string               `json:"childSortDirection" bson:"childSortDirection"` // Sort direction "ASC" or "DESC", in any case (Default is ascending)
	DefaultChildren    []mapof.Any          `json:"defaultChildren"    bson:"defaultChildren"`    // Dataset of Streams to create beneath each new User (in an outbox Template) or each added Stream that uses this Template.
	OutboxMap          mapof.String         `json:"outboxMap"          bson:"outboxMap"`          // Map of ActivityPub object types to the Template IDs that an outbox Template uses for new objects
	WidgetLocations    sliceof.String       `json:"widget-locations"   bson:"widgetLocations"`    // List of locations where widgets can be placed.  Common values are: "TOP", "BOTTOM", "LEFT", "RIGHT"
	Schema             schema.Schema        `json:"schema"             bson:"schema"`             // JSON Schema that describes the data required to populate this Template.
	States             mapof.Object[State]  `json:"states"             bson:"states"`             // Map of States (by state.ID) that Streams of this Template can be in.
	AccessRoles        mapof.Object[Role]   `json:"roles"              bson:"accessRoles"`        // Map of custom roles defined by this Template.
	Actions            mapof.Object[Action] `json:"actions"            bson:"actions"`            // Map of actions that can be performed on streams of this Template
	HTMLTemplate       *template.Template   `json:"-"                  bson:"-"`                  // Compiled HTML template
	TagPaths           []string             `json:"tagPaths"           bson:"tagPaths"`           // List of schema paths whose values are scanned for #hashtags
	TagURL             string               `json:"tagUrl"             bson:"tagUrl"`             // URL prefix for hashtag links rendered into content ("%23" + tag is appended)
	SearchOptions      templatemap.Map      `json:"search"             bson:"search"`             // Compiled templates that override default search result values
	Bundles            mapof.Object[Bundle] `json:"bundles"            bson:"bundles"`            // Additional resources (JS, HS, CSS) reqired tp remder this Template.
	Resources          fs.FS                `json:"-"                  bson:"-"`                  // File system containing the template resources
	Datasets           DatasetMap           `json:"datasets"           bson:"-"`                  // Lookup codes defined by this template
	DefaultAction      string               `json:"defaultAction"      bson:"defaultAction"`      // Name of the action to be used when none is provided.  Also serves as the permissions for viewing a Stream.  If this is empty, it is assumed to be "view"
	Actor              StreamActor          `json:"actor"              bson:"actor"`              // ActivityPub Actor operated on behalf of this Template/Stream
	funcMap            template.FuncMap     // Helper functions for the HTML template and every step template
}

// DatasetMap is the set of lookup-code groups that a Template makes available to its forms
type DatasetMap map[string]form.ReadOnlyLookupGroup

// NewTemplate creates a new, fully initialized Template object
func NewTemplate(templateID string, funcMap template.FuncMap) Template {

	return Template{
		TemplateID:         templateID,
		SocialRules:        make(translate.Pipeline, 0),
		Extends:            make([]string, 0),
		ContainedBy:        make([]string, 0),
		ChildSortType:      "rank",
		ChildSortDirection: option.SortDirectionAscending,
		DefaultChildren:    make([]mapof.Any, 0),
		OutboxMap:          mapof.NewString(),
		WidgetLocations:    make(sliceof.String, 0),
		States:             make(map[string]State),
		AccessRoles:        make(map[string]Role),
		Actions:            make(map[string]Action),
		DefaultAction:      "view",
		HTMLTemplate:       template.New("").Funcs(funcMap),
		SearchOptions:      make(templatemap.Map),
		Bundles:            make(map[string]Bundle),
		Datasets:           make(DatasetMap),
		funcMap:            funcMap,
	}
}

// ID implements the set.Value interface
func (template Template) ID() string {
	return template.TemplateID
}

// UnmarshalJSON decodes a Template, parsing every step template with the Template's helper functions
func (template *Template) UnmarshalJSON(data []byte) error {

	const location = "model.Template.UnmarshalJSON"

	// Decode every field except "actions", which needs the helper functions
	type templateFields Template
	wrapper := struct {
		*templateFields
		Actions map[string]map[string]any `json:"actions"`
	}{templateFields: (*templateFields)(template)}

	if err := json.Unmarshal(data, &wrapper); err != nil {
		return derp.Wrap(err, location, "Invalid JSON")
	}

	// Build each Action with the helper functions
	if template.Actions == nil {
		template.Actions = make(mapof.Object[Action])
	}

	if err := unmarshalActions(template.Actions, wrapper.Actions, template.funcMap); err != nil {
		return derp.Wrap(err, location, "Invalid actions", template.TemplateID)
	}

	// Some assembly required
	return nil
}

// AfterUnmarshal performs some post-processing on the Template object
// after it has been unmarshalled from JSON.
func (template *Template) AfterUnmarshal() {

	// Apply RoleIDs to each AccessRole
	for roleID, accessRole := range template.AccessRoles {
		accessRole.RoleID = roleID
		template.AccessRoles[roleID] = accessRole
	}
}

// IsZero returns TRUE if this Template is a zero value
func (template Template) IsZero() bool {

	if template.TemplateID != "" {
		return false
	}

	if template.TemplateRole != "" {
		return false
	}

	if len(template.Actions) > 0 {
		return false
	}

	return true
}

// CanBeContainedBy returns TRUE if Streams using this Template can be nested inside of
// Streams whose Template has one of the provided roles
func (template *Template) CanBeContainedBy(templateRoles ...string) bool {

	// NILCHECK: Template cannot be nil
	if template == nil {
		return false
	}

	// Otherwise, this template MUSt list the potential parent Stream's *role* in its ContainedBy list
	for _, templateRole := range templateRoles {
		if slice.Contains(template.ContainedBy, templateRole) {
			return true
		}
	}
	return false
}

// IsValidWidgetLocation returns TRUE if this Template accepts widgets in the named location
func (template *Template) IsValidWidgetLocation(location string) bool {

	// NILCHECK: Template cannot be nil
	if template == nil {
		return false
	}

	return slice.Contains(template.WidgetLocations, location)
}

// IsValidRole returns TRUE if the provided roleID is valid for this Template
func (template *Template) IsValidRole(roleID string) bool {

	// NILCHECK: Template cannot be nil
	if template == nil {
		return false
	}

	switch roleID {

	// MagicRoles are always valid
	case MagicRoleOwner:
	case MagicRoleAnonymous:
	case MagicRoleAuthenticated:
	case MagicRoleMyself:
	case MagicRoleAuthor:

	// Custom roles must be defined in the Template
	default:
		if _, ok := template.AccessRoles[roleID]; !ok {
			return false
		}
	}

	return true
}

// IsValidState returns TRUE if the provided stateID is valid for this Template
func (template *Template) IsValidState(stateID string) bool {

	// NILCHECK: Template cannot be nil
	if template == nil {
		return false
	}

	if _, ok := template.States[stateID]; !ok {
		return false
	}
	return true
}

// State searches for the State in this Template that matches the provided StateID
// If found, it is returned along with a TRUE
// If not found, an empty state is returned along with a FALSE
func (template *Template) State(stateID string) (State, bool) {

	// NILCHECK: Template cannot be nil
	if template == nil {
		return State{}, false
	}

	state, ok := template.States[stateID]
	return state, ok
}

// Action returns the action object for a specified name
func (template *Template) Action(actionID string) (Action, bool) {

	// NILCHECK: Template cannot be nil
	if template == nil {
		return Action{}, false
	}

	action, ok := template.Actions[actionID]
	return action, ok
}

// Default returns the default Action for this Template.
func (template *Template) Default() Action {

	// NILCHECK: Template cannot be nil
	if template == nil {
		return Action{}
	}

	return template.Actions[template.DefaultAction]
}

// Inherit fills in this Template's empty values from a parent Template
func (template *Template) Inherit(parent *Template) {

	// NILCHECK: Parent cannot be nil
	if parent == nil {
		return
	}

	// Inherit schema items from the parent.
	template.Schema.Inherit(parent.Schema)
	template.SocialSchema.Inherit(parent.SocialSchema)

	// Inherit WidgetLocations.
	if len(template.WidgetLocations) == 0 {
		template.WidgetLocations = parent.WidgetLocations
	}

	// Inherit TemplateRole.
	if template.TemplateRole == "" {
		template.TemplateRole = parent.TemplateRole
	}

	// Inherit SocialRole.
	if template.SocialRole == "" {
		template.SocialRole = parent.SocialRole
	}

	// Inherit ContainedBy.
	if len(template.ContainedBy) == 0 {
		template.ContainedBy = parent.ContainedBy
	}

	// Inherit Model.
	if template.Model == "" {
		template.Model = parent.Model
	}

	// Inherit TagURL. (TagPaths deliberately does NOT inherit; external template packages depend on that.)
	if template.TagURL == "" {
		template.TagURL = parent.TagURL
	}

	// Inherit DefaultChildren.
	if len(template.DefaultChildren) == 0 {
		template.DefaultChildren = parent.DefaultChildren
	}

	// Inherit OutboxMap.
	if len(template.OutboxMap) == 0 {
		template.OutboxMap = parent.OutboxMap
	}

	// Apply SocialRules.  Concat always allocates, where append would write into spare
	// capacity in the parent's list that its other children share.
	if len(parent.SocialRules) > 0 {
		template.SocialRules = slices.Concat(parent.SocialRules, template.SocialRules)
	}

	// A template whose JSON says "states": null (and so on) decodes with nil maps, so make them first
	if template.Datasets == nil {
		template.Datasets = make(DatasetMap, len(parent.Datasets))
	}

	if template.SearchOptions == nil {
		template.SearchOptions = make(templatemap.Map, len(parent.SearchOptions))
	}

	if template.AccessRoles == nil {
		template.AccessRoles = make(mapof.Object[Role], len(parent.AccessRoles))
	}

	if template.States == nil {
		template.States = make(mapof.Object[State], len(parent.States))
	}

	if template.Actions == nil {
		template.Actions = make(mapof.Object[Action], len(parent.Actions))
	}

	// Inherit Datasets from the parent
	for datasetID, dataset := range parent.Datasets {
		if _, exists := template.Datasets[datasetID]; !exists {
			template.Datasets[datasetID] = dataset
		}
	}

	// Inherit SearchTemplate
	for optionID, option := range parent.SearchOptions {
		if _, exists := template.SearchOptions[optionID]; !exists {
			template.SearchOptions[optionID] = option
		}
	}

	// Inherit Roles from the parent.
	for roleID, role := range parent.AccessRoles {
		if _, exists := template.AccessRoles[roleID]; !exists {
			template.AccessRoles[roleID] = role
		}
	}

	// Inherit States from the parent.
	for stateID, state := range parent.States {
		if _, exists := template.States[stateID]; !exists {
			template.States[stateID] = state
		}
	}

	// Inherit Actions from the parent.
	for actionID, action := range parent.Actions {
		if _, exists := template.Actions[actionID]; !exists {
			template.Actions[actionID] = action
		}
	}

	// RULE: Both sides need compiled HTML before there are any templates to copy across
	if template.HTMLTemplate == nil || parent.HTMLTemplate == nil {
		return
	}

	// Inherit HTMLTemplates from the parent.
	for _, templateName := range parent.HTMLTemplate.Templates() {
		if template.HTMLTemplate.Lookup(templateName.Name()) == nil {
			// Add a copy, because html/template escapes a tree in place and each set must escape its own (BUG-203)
			if _, err := template.HTMLTemplate.AddParseTree(templateName.Name(), templateName.Tree.Copy()); err != nil {
				derp.Report(derp.Wrap(err, "model.Template.Inherit", "Adding template", templateName.Name()))
			}
		}
	}
}

// IsSearch returns TRUE if this is Template is a search engine
func (template Template) IsSearch() bool {
	return template.TemplateRole == "search"
}

// IsChildSortDescending returns TRUE if this Template lists its children in descending order
func (template Template) IsChildSortDescending() bool {

	// Case-insensitive, because the default is benpate/data's "ASC" while older templates write "desc"
	return strings.EqualFold(template.ChildSortDirection, option.SortDirectionDescending)
}

// IsSubscribable returns TRUE if this Template has at-least-one role that requires a product
func (template Template) IsSubscribable() bool {

	for _, role := range template.AccessRoles {
		if role.IsPrivileged {
			return true
		}
	}

	return false
}

// IsPrivilegedCategory returns TRUE if this Attachment category is reserved for a privileged Role, which
// is the case when the two share a name
func (template Template) IsPrivilegedCategory(category string) bool {
	return template.AccessRoles[category].IsPrivileged
}

// PrivilegedRoles returns every Role in this Template that requires a purchase or membership
func (template Template) PrivilegedRoles() []Role {

	result := make([]Role, 0)

	for _, role := range template.AccessRoles {
		if role.IsPrivileged {
			result = append(result, role)
		}
	}

	// Sort the results by the role Label
	slices.SortFunc(result, func(a, b Role) int {
		return compare.String(a.Label, b.Label)
	})

	return result
}

/******************************************
 * OEmbed Methods
 ******************************************/

// TODO: (oembed/TODO.md Phases 9+11) These two lookups have no callers anywhere.
// Re-evaluate when the oEmbed rework lands: either wire them into the /.oembed
// handler so template packages can serve custom (rich/video) oEmbed documents
// via the Phase 9 primitives, or delete them. Consumer-side metadata is moving
// to sherlock/metadata and will not use these.

// HasOEmbed returns TRUE if this Template has an OEmbed template
func (template Template) HasOEmbed() bool {
	return template.GetOEmbed() != nil
}

// GetOEmbed returns the OEmbed template for this Template
// If no OEmbed template is found, then nil is returned
func (template Template) GetOEmbed() *template.Template {

	// A Template that was never compiled has no HTML at all
	if template.HTMLTemplate == nil {
		return nil
	}

	return template.HTMLTemplate.Lookup("oembed")
}

// templateModel pairs the schema and the object constructor for a single model type.
// Keeping them together in ONE registry entry guarantees BaseSchema() and NewObject()
// can never disagree about which schema validates which object.
type templateModel struct {
	schema    func() schema.Element // baseline schema for this model's builder
	newObject func() any            // fresh, zero-value instance of this model's object
}

// templateModelRegistry is the single source of truth mapping a Template's "Model"
// property to the schema + object its builder uses.  This mapping mirrors the builder
// dispatch in handler/admin.go and each builder's schema() method, so that load-time
// validation of a Template's forms uses the same schema the forms will see at runtime.
//
// Model names NOT listed here (including "Stream", "None", and the empty string) fall
// back to the Stream model via templateModelForName().  Every list that used to
// enumerate model names by hand -- BaseSchema, NewObject, the load-time allowedModels
// whitelist, and the drift test -- now derives from this one map.
var templateModelRegistry = map[string]templateModel{
	// The Outbox, Inbox, Settings, User, Conversations, and Notifications builders all build User objects
	"User":          {schema: UserSchema, newObject: newObjectPointer(NewUser)},
	"Outbox":        {schema: UserSchema, newObject: newObjectPointer(NewUser)},
	"Inbox":         {schema: UserSchema, newObject: newObjectPointer(NewUser)},
	"Settings":      {schema: UserSchema, newObject: newObjectPointer(NewUser)},
	"Conversations": {schema: UserSchema, newObject: newObjectPointer(NewUser)},
	"Notifications": {schema: UserSchema, newObject: newObjectPointer(NewUser)},

	// The Domain, Search, SSO, Followers, Following, and Syndication builders all build Domain
	// objects, and only a WritableDomain can be written through the schema
	"Domain":      {schema: DomainSchema, newObject: newObjectPointer(NewWritableDomain)},
	"Search":      {schema: DomainSchema, newObject: newObjectPointer(NewWritableDomain)},
	"SSO":         {schema: DomainSchema, newObject: newObjectPointer(NewWritableDomain)},
	"Followers":   {schema: DomainSchema, newObject: newObjectPointer(NewWritableDomain)},
	"Following":   {schema: DomainSchema, newObject: newObjectPointer(NewWritableDomain)},
	"Syndication": {schema: DomainSchema, newObject: newObjectPointer(NewWritableDomain)},

	"Group":       {schema: GroupSchema, newObject: newObjectPointer(NewGroup)},
	"Identity":    {schema: IdentitySchema, newObject: newObjectPointer(NewIdentity)},
	"Relay":       {schema: RelaySchema, newObject: newObjectPointer(NewRelay)},
	"Rule":        {schema: RuleSchema, newObject: newObjectPointer(NewRule)},
	"StarterPack": {schema: StarterPackSchema, newObject: newObjectPointer(NewStarterPack)},
	"Tag":         {schema: SearchTagSchema, newObject: newObjectPointer(NewSearchTag)},
}

// templateModelStreamDefault is the entry used for "Stream", "None", the empty string,
// and any model name not present in templateModelRegistry.
var templateModelStreamDefault = templateModel{schema: StreamSchema, newObject: newObjectPointer(NewStream)}

// newObjectPointer adapts a value constructor (e.g. NewUser) into a func that returns
// a pointer to a fresh instance, as required by the schema getter/setter interfaces.
func newObjectPointer[T any](constructor func() T) func() any {
	return func() any {
		value := constructor()
		return &value
	}
}

// templateModelForName resolves a model name to its registry entry, falling back to the
// Stream default for "Stream", "None", "", and any unrecognized name.
func templateModelForName(model string) templateModel {
	if entry, found := templateModelRegistry[model]; found {
		return entry
	}
	return templateModelStreamDefault
}

// TemplateModelNames returns every model name the system recognizes: the explicit
// registry keys plus the names that implicitly resolve to the Stream model.  This is the
// canonical whitelist -- callers (e.g. load-time Template validation) should use it
// instead of maintaining their own list.
func TemplateModelNames() []string {
	result := make([]string, 0, len(templateModelRegistry)+3)

	for name := range templateModelRegistry {
		result = append(result, name)
	}

	// Names that implicitly resolve to the Stream model (the registry's default).
	result = append(result, "Stream", "None", "")

	return result
}

// BaseSchema returns the schema of the model object that this Template builds,
// as identified by this Template's "Model" property.
func (template Template) BaseSchema() schema.Element {
	return templateModelForName(template.Model).schema()
}

// SocialTargetSchema returns the schema of the document that this Template's SocialRules write:
// ActivityStreamSchema, with this Template's SocialSchema properties in place of its own
func (template Template) SocialTargetSchema() schema.Schema {

	base := ActivityStreamSchema()

	// A Template with no socialSchema writes into the base schema alone
	social, isObject := template.SocialSchema.Element.(schema.Object)

	if !isObject {
		return schema.New(base)
	}

	// The Template's own properties win, and any other property stays allowed
	for name, element := range social.Properties {
		base.Properties[name] = element
	}

	if social.Wildcard != nil {
		base.Wildcard = social.Wildcard
	}

	return schema.New(base)
}

// SocialSchemaIsValid returns TRUE if this Template has no socialSchema, or one that is an object
func (template Template) SocialSchemaIsValid() bool {

	if template.SocialSchema.Element == nil {
		return true
	}

	_, isObject := template.SocialSchema.Element.(schema.Object)
	return isObject
}

// ActivityStreamSchema returns the base schema of every social document: the common
// ActivityStreams terms, with any other property allowed
func ActivityStreamSchema() schema.Object {

	// RULE: Every Array has a MaxLength, because rosetta bounds lists only through the schema
	return schema.Object{
		Properties: schema.ElementMap{
			"@context":   schema.Array{Items: schema.Any{}, MaxLength: 16},
			"to":         schema.Array{Items: schema.Any{}, MaxLength: 256},
			"cc":         schema.Array{Items: schema.Any{}, MaxLength: 256},
			"tag":        schema.Array{Items: schema.Any{}, MaxLength: 256},
			"attachment": schema.Array{Items: schema.Any{}, MaxLength: 64},
		},
		Wildcard: schema.Any{},
	}
}

// NewObject returns a fresh, zero-value instance of the model object that this
// Template builds, as identified by this Template's "Model" property.  Because both
// BaseSchema() and NewObject() read the SAME registry entry, the schema and the object
// it validates are guaranteed to stay in lockstep.
func (template Template) NewObject() any {
	return templateModelForName(template.Model).newObject()
}

// UnsupportedSchemaProperties returns the property paths in this Template's schema that do NOT
// resolve to a real accessor on the model object the Template builds
func (template Template) UnsupportedSchemaProperties() []string {

	// These "orphans" look valid at load time but blow up the first time the object is saved.  They
	// are detected with the SAME operation Stream.Save runs -- schema.Normalize against a fresh
	// model object -- so the check matches runtime exactly.  ("data.*" properties are NOT orphans:
	// Normalize writes them even though a naive Get would fail on the empty map.)

	// Only Stream templates normalize against their own Template schema at save time.  Every other
	// model saves against a FIXED model schema whose builder ignores the Template schema, so extra
	// properties there (the virtual "new_password" field, widget config) are harmless.
	if template.Model != "Stream" {
		return nil
	}

	// Fast path: Normalize the whole object exactly as Stream.Save does.  If it succeeds,
	// there are no orphaned properties and we can return immediately.
	if _, err := template.Schema.Normalize(template.NewObject()); err == nil {
		return nil
	}

	// Something failed to normalize.  Localize the offender(s) by normalizing each leaf
	// property in isolation against a fresh object, and collect the ones whose failure is
	// the getter's "unsupported property" signature (as opposed to a value/validation
	// error, which is not an orphan-schema problem).
	result := make([]string, 0)

	for path, element := range template.Schema.AllProperties() {

		propertySchema := schema.New(pathToSchema(path, element))

		if _, err := propertySchema.Normalize(template.NewObject()); err != nil {
			if strings.Contains(derp.Message(derp.Unwrap(err)), "does not support this") {
				result = append(result, path)
			}
		}
	}

	slices.Sort(result)
	return result
}

// pathToSchema wraps a single leaf element in the nested Object structure implied by its
// dotted path, so it can be normalized in isolation.  e.g. ("content.type", String{})
// becomes Object{content: Object{type: String{}}}.
func pathToSchema(path string, element schema.Element) schema.Element {

	segments := strings.Split(path, ".")

	// Build from the leaf outward.
	for i := len(segments) - 1; i >= 0; i-- {
		element = schema.Object{Properties: schema.ElementMap{segments[i]: element}}
	}

	return element
}

// CompareTemplate orders two Templates by their sort value, then by their ID
func CompareTemplate(a, b Template) int {

	if compareSort := compare.Int(a.Sort, b.Sort); compareSort != 0 {
		return compareSort
	}

	return compare.String(a.TemplateID, b.TemplateID)
}

package model

import (
	"bytes"
	"encoding/json"
	htmltemplate "html/template"
	"reflect"
	"slices"
	"strings"
	"testing"
	texttemplate "text/template"

	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/form"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/schema"
	"github.com/benpate/rosetta/sliceof"
	"github.com/benpate/rosetta/translate"
	"github.com/stretchr/testify/require"
)

// pinModelPipeline builds a social-rule pipeline in which each rule writes its own name to "name".
func pinModelPipeline(t *testing.T, names ...string) translate.Pipeline {
	t.Helper()

	rules := make([]map[string]any, 0, len(names))

	for _, name := range names {
		rules = append(rules, map[string]any{"target": "name", "value": name})
	}

	pipeline, err := translate.NewFromMap(rules...)
	require.NoError(t, err)

	return pipeline
}

// pinModelPipelineNames lists the value each rule in the pipeline writes, in order.
func pinModelPipelineNames(pipeline translate.Pipeline) []string {

	result := make([]string, 0, len(pipeline))

	for _, rule := range pipeline.MarshalSliceOfMap() {
		value, _ := rule["value"].(string)
		result = append(result, value)
	}

	return result
}

// TestNewTemplate confirms a new Template has its defaults and empty, non-nil collections.
func TestNewTemplate(t *testing.T) {

	template := NewTemplate("article", nil)

	require.Equal(t, "article", template.TemplateID)
	require.Equal(t, "article", template.ID())
	require.Equal(t, "rank", template.ChildSortType)
	require.Equal(t, option.SortDirectionAscending, template.ChildSortDirection)
	require.Equal(t, "view", template.DefaultAction)
	require.False(t, template.ShareWithChildren)

	require.NotNil(t, template.SocialRules)
	require.NotNil(t, template.Extends)
	require.NotNil(t, template.ContainedBy)
	require.NotNil(t, template.DefaultChildren)
	require.NotNil(t, template.OutboxMap)
	require.NotNil(t, template.WidgetLocations)
	require.NotNil(t, template.States)
	require.NotNil(t, template.AccessRoles)
	require.NotNil(t, template.Actions)
	require.NotNil(t, template.SearchOptions)
	require.NotNil(t, template.Bundles)
	require.NotNil(t, template.Datasets)
	require.NotNil(t, template.HTMLTemplate)
	require.Empty(t, template.Actions)
	require.Empty(t, template.States)

	// The ID is used as written, even when empty
	require.Empty(t, NewTemplate("", nil).ID())
	require.Empty(t, Template{}.ID())
}

// TestNewTemplate_FuncMap confirms the helper functions reach the Template's HTML template.
func TestNewTemplate_FuncMap(t *testing.T) {

	funcMap := htmltemplate.FuncMap{"shout": strings.ToUpper}
	template := NewTemplate("article", funcMap)

	_, err := template.HTMLTemplate.New("body").Parse(`{{shout "hello"}}`)
	require.NoError(t, err)

	var buffer bytes.Buffer
	require.NoError(t, template.HTMLTemplate.ExecuteTemplate(&buffer, "body", nil))
	require.Equal(t, "HELLO", buffer.String())

	// Without the helper, the same source does not parse
	_, err = NewTemplate("article", nil).HTMLTemplate.New("body").Parse(`{{shout "hello"}}`)
	require.Error(t, err)
}

// TestTemplate_UnmarshalJSON confirms the plain fields and the actions are both read from one document.
func TestTemplate_UnmarshalJSON(t *testing.T) {

	template := NewTemplate("original", nil)

	err := json.Unmarshal([]byte(`{
		"templateId": "article",
		"templateRole": "article",
		"socialRole": "Article",
		"model": "Stream",
		"label": "Article",
		"sort": 7,
		"extends": ["base"],
		"containedBy": ["folder", "outbox"],
		"widget-locations": ["TOP", "BOTTOM"],
		"roles": {"editor": {"label": "Editor", "privileged": true}},
		"states": {"published": {"label": "Published", "outbox": true}},
		"actions": {
			"view": {"roles": ["anonymous"], "steps": []},
			"edit": {"roles": ["author", "editor"], "states": ["default"]}
		}
	}`), &template)

	require.NoError(t, err)
	require.Equal(t, "article", template.TemplateID)
	require.Equal(t, "article", template.TemplateRole)
	require.Equal(t, "Article", template.SocialRole)
	require.Equal(t, "Stream", template.Model)
	require.Equal(t, "Article", template.Label)
	require.Equal(t, 7, template.Sort)
	require.Equal(t, sliceof.String{"base"}, template.Extends)
	require.Equal(t, sliceof.String{"folder", "outbox"}, template.ContainedBy)
	require.Equal(t, sliceof.String{"TOP", "BOTTOM"}, template.WidgetLocations)
	require.Equal(t, Role{Label: "Editor", IsPrivileged: true}, template.AccessRoles["editor"])
	require.Equal(t, State{Label: "Published", IsOutbox: true}, template.States["published"])

	require.Len(t, template.Actions, 2)
	require.Equal(t, sliceof.String{"anonymous"}, template.Actions["view"].Roles)
	require.Equal(t, sliceof.String{"author", "editor"}, template.Actions["edit"].Roles)
	require.Equal(t, sliceof.String{"default"}, template.Actions["edit"].States)

	// Fields the document does not mention keep their constructor defaults
	require.Equal(t, "view", template.DefaultAction)
	require.Equal(t, "rank", template.ChildSortType)
}

// TestTemplate_UnmarshalJSON_Errors confirms malformed documents and malformed actions are both refused.
func TestTemplate_UnmarshalJSON_Errors(t *testing.T) {

	// checkErr defines one document that must fail with the given message
	checkErr := func(name string, document string, message string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			template := NewTemplate("test", nil)
			err := template.UnmarshalJSON([]byte(document))
			require.Error(t, err)
			require.Equal(t, message, derp.Message(err))
		})
	}

	checkErr("truncated JSON", `{bad`, "Invalid JSON")
	checkErr("an empty document", ``, "Invalid JSON")
	checkErr("an array in place of an object", `[]`, "Invalid JSON")
	checkErr("a string in place of an object", `"article"`, "Invalid JSON")
	checkErr("a field of the wrong type", `{"sort": "seven"}`, "Invalid JSON")
	checkErr("actions as an array", `{"actions": []}`, "Invalid JSON")
	checkErr("an action as a string", `{"actions": {"view": "nope"}}`, "Invalid JSON")
	checkErr("invalid UTF-8 outside a string", "{\xff}", "Invalid JSON")
	checkErr("an action with an unknown step", `{"actions": {"view": {"steps": [{"do": "no-such-step"}]}}}`, "Invalid actions")
}

// TestTemplate_UnmarshalJSON_NilActions confirms a Template that was never initialized still gets an Actions map.
func TestTemplate_UnmarshalJSON_NilActions(t *testing.T) {

	// A zero-value Template has a nil Actions map, and the document adds one action
	var template Template
	require.NoError(t, template.UnmarshalJSON([]byte(`{"templateId": "z", "actions": {"view": {}}}`)))
	require.Equal(t, "z", template.TemplateID)
	require.Len(t, template.Actions, 1)
	require.Contains(t, template.Actions, "view")

	// A null "actions" leaves an empty, non-nil map
	var nullActions Template
	require.NoError(t, nullActions.UnmarshalJSON([]byte(`{"actions": null}`)))
	require.NotNil(t, nullActions.Actions)
	require.Empty(t, nullActions.Actions)

	// "null" and "{}" are both accepted as empty documents
	var empty Template
	require.NoError(t, empty.UnmarshalJSON([]byte(`null`)))
	require.NoError(t, empty.UnmarshalJSON([]byte(`{}`)))
	require.NotNil(t, empty.Actions)
}

// TestTemplate_UnmarshalJSON_MergesActions confirms a second document adds to and replaces existing actions.
func TestTemplate_UnmarshalJSON_MergesActions(t *testing.T) {

	template := NewTemplate("test", nil)
	require.NoError(t, template.UnmarshalJSON([]byte(`{"actions": {"view": {"roles": ["anonymous"]}, "edit": {"roles": ["author"]}}}`)))
	require.NoError(t, template.UnmarshalJSON([]byte(`{"actions": {"view": {"roles": ["authenticated"]}, "delete": {"roles": ["owner"]}}}`)))

	require.Len(t, template.Actions, 3)
	require.Equal(t, sliceof.String{"authenticated"}, template.Actions["view"].Roles)
	require.Equal(t, sliceof.String{"author"}, template.Actions["edit"].Roles)
	require.Equal(t, sliceof.String{"owner"}, template.Actions["delete"].Roles)
}

// FuzzTemplate_UnmarshalJSON confirms no document can make the decoder panic, and success leaves a usable Actions map.
func FuzzTemplate_UnmarshalJSON(f *testing.F) {

	f.Add([]byte(`{"templateId": "article", "actions": {"view": {"roles": ["anonymous"], "steps": []}}}`))
	f.Add([]byte(`{bad`))
	f.Add([]byte(`[]`))
	f.Add([]byte(`null`))
	f.Add([]byte(`{"actions": null, "states": null, "roles": null}`))
	f.Add([]byte(`{"actions": {"view": {"steps": [{"do": "no-such-step"}]}}}`))
	f.Add([]byte(`{"actions": {"view": {"steps": [{"do": "view-html"}]}}}`))
	f.Add([]byte(`{"actions": {"": {"steps": [null, 1, "x", {"do": 7, "steps": [[]]}]}}}`))
	f.Add([]byte(`{"schema": {"type": "object", "properties": {"a": {"type": "string"}}}, "socialRules": [{"target": "a", "value": 1}]}`))
	f.Add([]byte("{\xff}"))

	f.Fuzz(func(t *testing.T, document []byte) {

		template := NewTemplate("fuzz", nil)

		if err := template.UnmarshalJSON(document); err != nil {
			return
		}

		if template.Actions == nil {
			t.Fatalf("a successful decode of %q left a nil Actions map", document)
		}

		// The read-only helpers must accept whatever was decoded
		template.AfterUnmarshal()
		_ = template.IsZero()
		_ = template.IsSubscribable()
		_ = template.PrivilegedRoles()
		_ = template.Default()
		_ = template.IsValidRole("editor")
		_ = template.IsValidState("default")
		_ = template.BaseSchema()
		_ = template.NewObject()
		_ = template.SocialSchemaIsValid()
	})
}

// TestTemplate_AfterUnmarshal confirms every role is stamped with the key it is stored under.
func TestTemplate_AfterUnmarshal(t *testing.T) {

	template := NewTemplate("test", nil)
	template.AccessRoles["editor"] = Role{Label: "Editor"}
	template.AccessRoles["viewer"] = Role{RoleID: "stale-id", Label: "Viewer", IsPrivileged: true}
	template.AccessRoles[""] = Role{Label: "Blank"}

	template.AfterUnmarshal()

	require.Equal(t, Role{RoleID: "editor", Label: "Editor"}, template.AccessRoles["editor"])
	require.Equal(t, Role{RoleID: "viewer", Label: "Viewer", IsPrivileged: true}, template.AccessRoles["viewer"], "a stale ID is overwritten")
	require.Equal(t, Role{RoleID: "", Label: "Blank"}, template.AccessRoles[""])
	require.Len(t, template.AccessRoles, 3)

	// A Template with a nil role map is safe
	var zero Template
	require.NotPanics(t, zero.AfterUnmarshal)
	require.Nil(t, zero.AccessRoles)
}

// TestTemplate_IsZero confirms a Template is zero until it has an ID, a role, or an action.
func TestTemplate_IsZero(t *testing.T) {

	require.True(t, Template{}.IsZero())
	require.True(t, NewTemplate("", nil).IsZero())
	require.False(t, NewTemplate("article", nil).IsZero())
	require.False(t, Template{TemplateRole: "article"}.IsZero())
	require.False(t, Template{Actions: mapof.Object[Action]{"view": NewAction()}}.IsZero())

	// Every other field can be set and the Template still counts as zero
	require.True(t, Template{Label: "Label", Model: "Stream", SocialRole: "Article", States: mapof.Object[State]{"x": {}}}.IsZero())
	require.True(t, Template{Actions: mapof.Object[Action]{}}.IsZero())
}

// TestTemplate_CanBeContainedBy_Edges confirms any one matching role is enough, and matching is exact.
func TestTemplate_CanBeContainedBy_Edges(t *testing.T) {

	template := NewTemplate("article", nil)
	template.ContainedBy = sliceof.String{"folder", "outbox"}

	require.True(t, template.CanBeContainedBy("folder"))
	require.True(t, template.CanBeContainedBy("other", "outbox"))
	require.False(t, template.CanBeContainedBy("other"))
	require.False(t, template.CanBeContainedBy("Folder"))
	require.False(t, template.CanBeContainedBy(""))
	require.False(t, template.CanBeContainedBy())

	// A Template that lists nothing can be contained by nothing
	empty := NewTemplate("top", nil)
	require.False(t, empty.CanBeContainedBy("folder"))
	require.False(t, empty.CanBeContainedBy(""))
	require.False(t, (&Template{}).CanBeContainedBy("folder"))
}

// TestTemplate_CanBeContainedBy_NilReceiver exposes the nil dereference that its sibling methods guard against.
func TestTemplate_CanBeContainedBy_NilReceiver(t *testing.T) {
	t.Skip("BUG: Template.CanBeContainedBy panics on a nil receiver (template.go:157); IsValidState and its siblings return false")

	var template *Template
	require.False(t, template.CanBeContainedBy("folder"))
}

// TestTemplate_IsValidWidgetLocation confirms only listed locations are valid, and a nil Template has none.
func TestTemplate_IsValidWidgetLocation(t *testing.T) {

	template := NewTemplate("article", nil)
	template.WidgetLocations = sliceof.String{"TOP", "BOTTOM"}

	require.True(t, template.IsValidWidgetLocation("TOP"))
	require.True(t, template.IsValidWidgetLocation("BOTTOM"))
	require.False(t, template.IsValidWidgetLocation("LEFT"))
	require.False(t, template.IsValidWidgetLocation("top"))
	require.False(t, template.IsValidWidgetLocation(""))

	var nilTemplate *Template
	require.False(t, nilTemplate.IsValidWidgetLocation("TOP"))
	require.False(t, (&Template{}).IsValidWidgetLocation("TOP"))
}

// TestTemplate_IsValidRole_Edges confirms the five magic roles are always valid and others must be declared.
func TestTemplate_IsValidRole_Edges(t *testing.T) {

	template := NewTemplate("article", nil)
	template.AccessRoles["editor"] = Role{Label: "Editor"}

	for _, roleID := range []string{MagicRoleOwner, MagicRoleAnonymous, MagicRoleAuthenticated, MagicRoleMyself, MagicRoleAuthor, "editor"} {
		require.True(t, template.IsValidRole(roleID), "role %q", roleID)
	}

	for _, roleID := range []string{"", "viewer", "Editor", "OWNER", "Anonymous", " owner"} {
		require.False(t, template.IsValidRole(roleID), "role %q", roleID)
	}

	// A Template with a nil role map still knows the magic roles
	zero := &Template{}
	require.True(t, zero.IsValidRole(MagicRoleOwner))
	require.False(t, zero.IsValidRole("editor"))

	// A nil Template has no roles at all
	var nilTemplate *Template
	require.False(t, nilTemplate.IsValidRole(MagicRoleAuthor))
}

// TestTemplate_IsValidRole_NilReceiver exposes the nil dereference on a custom role.
func TestTemplate_IsValidRole_NilReceiver(t *testing.T) {
	t.Skip("BUG: Template.IsValidRole panics on a nil receiver for any non-magic role (template.go:189)")

	var template *Template
	require.False(t, template.IsValidRole("editor"))
}

// TestTemplate_States confirms states are found by exact ID, and a nil Template has none.
func TestTemplate_States(t *testing.T) {

	template := NewTemplate("article", nil)
	template.States["published"] = State{Label: "Published", IsOutbox: true}
	template.States[""] = State{Label: "Blank"}

	require.True(t, template.IsValidState("published"))
	require.True(t, template.IsValidState(""), "an empty ID is valid when it is declared")
	require.False(t, template.IsValidState("Published"))
	require.False(t, template.IsValidState("draft"))

	state, ok := template.State("published")
	require.True(t, ok)
	require.Equal(t, State{Label: "Published", IsOutbox: true}, state)

	state, ok = template.State("draft")
	require.False(t, ok)
	require.Equal(t, State{}, state)

	// A new Template declares no states at all, not even "default"
	fresh := NewTemplate("x", nil)
	require.False(t, fresh.IsValidState("default"))

	var nilTemplate *Template
	require.False(t, nilTemplate.IsValidState("published"))

	state, ok = nilTemplate.State("published")
	require.False(t, ok)
	require.Equal(t, State{}, state)

	// A Template with a nil state map is safe to read
	require.False(t, (&Template{}).IsValidState("published"))
	_, ok = (&Template{}).State("published")
	require.False(t, ok)
}

// TestTemplate_Actions confirms actions are found by exact ID, and Default follows DefaultAction.
func TestTemplate_Actions(t *testing.T) {

	view := NewAction()
	view.Roles = sliceof.String{"anonymous"}

	edit := NewAction()
	edit.Roles = sliceof.String{"author"}

	template := NewTemplate("article", nil)
	template.Actions["view"] = view
	template.Actions["edit"] = edit

	action, ok := template.Action("edit")
	require.True(t, ok)
	require.Equal(t, edit, action)

	action, ok = template.Action("delete")
	require.False(t, ok)
	require.Equal(t, Action{}, action)

	_, ok = template.Action("VIEW")
	require.False(t, ok)

	// The constructor's default action is "view"
	require.Equal(t, view, template.Default())

	template.DefaultAction = "edit"
	require.Equal(t, edit, template.Default())

	// A default that names no action, or no default at all, yields an empty Action
	template.DefaultAction = "missing"
	require.Equal(t, Action{}, template.Default())

	template.DefaultAction = ""
	require.Equal(t, Action{}, template.Default(), "an empty DefaultAction is not read as \"view\"")

	var nilTemplate *Template
	require.Equal(t, Action{}, nilTemplate.Default())

	action, ok = nilTemplate.Action("view")
	require.False(t, ok)
	require.Equal(t, Action{}, action)

	// A Template with a nil action map is safe to read
	require.Equal(t, Action{}, (&Template{DefaultAction: "view"}).Default())
}

// TestTemplate_Inherit_NilParent confirms inheriting from nothing changes nothing.
func TestTemplate_Inherit_NilParent(t *testing.T) {

	child := NewTemplate("child", nil)
	child.TemplateRole = "article"

	require.NotPanics(t, func() { child.Inherit(nil) })
	require.Equal(t, "article", child.TemplateRole)
	require.Empty(t, child.Actions)
}

// TestTemplate_Inherit_ScalarsAndLists confirms each empty field takes the parent's value and each set field is kept.
func TestTemplate_Inherit_ScalarsAndLists(t *testing.T) {

	newParent := func() Template {
		parent := NewTemplate("parent", nil)
		parent.WidgetLocations = sliceof.String{"TOP"}
		parent.TemplateRole = "parent-role"
		parent.SocialRole = "Article"
		parent.ContainedBy = sliceof.String{"folder"}
		parent.Model = "Stream"
		parent.TagURL = "/parent?q="
		parent.DefaultChildren = []mapof.Any{{"templateId": "note"}}
		parent.OutboxMap = mapof.String{"Note": "parent-note"}
		parent.Label = "Parent Label"
		parent.Description = "Parent Description"
		parent.Category = "Parent Category"
		parent.Icon = "parent-icon"
		parent.Sort = 9
		parent.ChildSortType = "label"
		parent.ChildSortDirection = option.SortDirectionDescending
		parent.DefaultAction = "edit"
		parent.ShareWithChildren = true
		parent.Extends = sliceof.String{"grandparent"}
		return parent
	}

	t.Run("an empty child takes every inheritable field", func(t *testing.T) {
		parent := newParent()
		child := NewTemplate("child", nil)
		child.Inherit(&parent)

		require.Equal(t, sliceof.String{"TOP"}, child.WidgetLocations)
		require.Equal(t, "parent-role", child.TemplateRole)
		require.Equal(t, "Article", child.SocialRole)
		require.Equal(t, sliceof.String{"folder"}, child.ContainedBy)
		require.Equal(t, "Stream", child.Model)
		require.Equal(t, "/parent?q=", child.TagURL)
		require.Equal(t, []mapof.Any{{"templateId": "note"}}, child.DefaultChildren)
		require.Equal(t, mapof.String{"Note": "parent-note"}, child.OutboxMap)
	})

	t.Run("fields that describe one Template are never inherited", func(t *testing.T) {
		parent := newParent()
		child := NewTemplate("child", nil)
		child.Inherit(&parent)

		require.Equal(t, "child", child.TemplateID)
		require.Empty(t, child.Label)
		require.Empty(t, child.Description)
		require.Empty(t, child.Category)
		require.Empty(t, child.Icon)
		require.Zero(t, child.Sort)
		require.Equal(t, "rank", child.ChildSortType)
		require.Equal(t, option.SortDirectionAscending, child.ChildSortDirection)
		require.Equal(t, "view", child.DefaultAction)
		require.False(t, child.ShareWithChildren)
		require.Empty(t, child.Extends)
	})

	t.Run("a child keeps every field it has set", func(t *testing.T) {
		parent := newParent()
		child := NewTemplate("child", nil)
		child.WidgetLocations = sliceof.String{"BOTTOM"}
		child.TemplateRole = "child-role"
		child.SocialRole = "Note"
		child.ContainedBy = sliceof.String{"outbox"}
		child.Model = "User"
		child.TagURL = "/child?q="
		child.DefaultChildren = []mapof.Any{{"templateId": "photo"}}
		child.OutboxMap = mapof.String{"Note": "child-note"}
		child.Inherit(&parent)

		require.Equal(t, sliceof.String{"BOTTOM"}, child.WidgetLocations)
		require.Equal(t, "child-role", child.TemplateRole)
		require.Equal(t, "Note", child.SocialRole)
		require.Equal(t, sliceof.String{"outbox"}, child.ContainedBy)
		require.Equal(t, "User", child.Model)
		require.Equal(t, "/child?q=", child.TagURL)
		require.Equal(t, []mapof.Any{{"templateId": "photo"}}, child.DefaultChildren)

		// The outbox map is all or nothing: the parent's entries are not merged in
		require.Equal(t, mapof.String{"Note": "child-note"}, child.OutboxMap)
	})
}

// TestTemplate_Inherit_Maps confirms each keyed collection gains the parent's entries without replacing its own.
func TestTemplate_Inherit_Maps(t *testing.T) {

	parentView := NewAction()
	parentView.Roles = sliceof.String{"anonymous"}
	parentEdit := NewAction()
	parentEdit.Roles = sliceof.String{"author"}
	childView := NewAction()
	childView.Roles = sliceof.String{"authenticated"}

	parentSearch := texttemplate.Must(texttemplate.New("parent").Parse("parent"))
	childSearch := texttemplate.Must(texttemplate.New("child").Parse("child"))

	parent := NewTemplate("parent", nil)
	parent.Datasets["colors"] = form.NewReadOnlyLookupGroup(form.LookupCode{Value: "red"})
	parent.Datasets["sizes"] = form.NewReadOnlyLookupGroup(form.LookupCode{Value: "large"})
	parent.SearchOptions["title"] = parentSearch
	parent.SearchOptions["summary"] = parentSearch
	parent.AccessRoles["editor"] = Role{Label: "Parent Editor"}
	parent.AccessRoles["viewer"] = Role{Label: "Parent Viewer"}
	parent.States["default"] = State{Label: "Parent Default"}
	parent.States["published"] = State{Label: "Parent Published"}
	parent.Actions["view"] = parentView
	parent.Actions["edit"] = parentEdit
	parent.Bundles["script"] = Bundle{ContentType: "text/javascript"}

	child := NewTemplate("child", nil)
	child.Datasets["colors"] = form.NewReadOnlyLookupGroup(form.LookupCode{Value: "blue"})
	child.SearchOptions["title"] = childSearch
	child.AccessRoles["editor"] = Role{Label: "Child Editor"}
	child.States["default"] = State{Label: "Child Default"}
	child.Actions["view"] = childView

	child.Inherit(&parent)

	require.Equal(t, form.NewReadOnlyLookupGroup(form.LookupCode{Value: "blue"}), child.Datasets["colors"])
	require.Equal(t, form.NewReadOnlyLookupGroup(form.LookupCode{Value: "large"}), child.Datasets["sizes"])
	require.Len(t, child.Datasets, 2)

	require.Same(t, childSearch, child.SearchOptions["title"])
	require.Same(t, parentSearch, child.SearchOptions["summary"])
	require.Len(t, child.SearchOptions, 2)

	require.Equal(t, Role{Label: "Child Editor"}, child.AccessRoles["editor"])
	require.Equal(t, Role{Label: "Parent Viewer"}, child.AccessRoles["viewer"])
	require.Len(t, child.AccessRoles, 2)

	require.Equal(t, State{Label: "Child Default"}, child.States["default"])
	require.Equal(t, State{Label: "Parent Published"}, child.States["published"])
	require.Len(t, child.States, 2)

	require.Equal(t, childView, child.Actions["view"])
	require.Equal(t, parentEdit, child.Actions["edit"])
	require.Len(t, child.Actions, 2)

	// Bundles are not inherited
	require.Empty(t, child.Bundles)

	// The parent is not changed by lending its entries
	require.Equal(t, Role{Label: "Parent Editor"}, parent.AccessRoles["editor"])
	require.Equal(t, parentView, parent.Actions["view"])
	require.Len(t, parent.States, 2)
}

// TestTemplate_Inherit_SocialRules confirms the parent's rules run first and the child's follow.
func TestTemplate_Inherit_SocialRules(t *testing.T) {

	t.Run("parent rules come before child rules", func(t *testing.T) {
		parent := NewTemplate("parent", nil)
		parent.SocialRules = pinModelPipeline(t, "parent-1", "parent-2")

		child := NewTemplate("child", nil)
		child.SocialRules = pinModelPipeline(t, "child-1")
		child.Inherit(&parent)

		require.Equal(t, []string{"parent-1", "parent-2", "child-1"}, pinModelPipelineNames(child.SocialRules))
		require.Equal(t, []string{"parent-1", "parent-2"}, pinModelPipelineNames(parent.SocialRules))
	})

	t.Run("a parent with no rules leaves the child's rules alone", func(t *testing.T) {
		parent := NewTemplate("parent", nil)

		child := NewTemplate("child", nil)
		child.SocialRules = pinModelPipeline(t, "child-1")
		child.Inherit(&parent)

		require.Equal(t, []string{"child-1"}, pinModelPipelineNames(child.SocialRules))
	})

	t.Run("a child with no rules takes the parent's", func(t *testing.T) {
		parent := NewTemplate("parent", nil)
		parent.SocialRules = pinModelPipeline(t, "parent-1")

		child := NewTemplate("child", nil)
		child.Inherit(&parent)

		require.Equal(t, []string{"parent-1"}, pinModelPipelineNames(child.SocialRules))
	})

	t.Run("inheriting twice repeats the parent's rules", func(t *testing.T) {
		parent := NewTemplate("parent", nil)
		parent.SocialRules = pinModelPipeline(t, "parent-1")

		child := NewTemplate("child", nil)
		child.SocialRules = pinModelPipeline(t, "child-1")
		child.Inherit(&parent)
		child.Inherit(&parent)

		require.Equal(t, []string{"parent-1", "parent-1", "child-1"}, pinModelPipelineNames(child.SocialRules))
	})
}

// TestTemplate_Inherit_SocialRulesAreIndependent confirms that two children of one parent never overwrite each other's rules.
func TestTemplate_Inherit_SocialRulesAreIndependent(t *testing.T) {

	// Spare capacity in the parent's slice is what would let both children append into the same memory
	parent := NewTemplate("parent", nil)
	parent.SocialRules = append(make(translate.Pipeline, 0, 8), pinModelPipeline(t, "parent-1")...)

	first := NewTemplate("first", nil)
	first.SocialRules = pinModelPipeline(t, "first-1")
	first.Inherit(&parent)
	require.Equal(t, []string{"parent-1", "first-1"}, pinModelPipelineNames(first.SocialRules))

	second := NewTemplate("second", nil)
	second.SocialRules = pinModelPipeline(t, "second-1")
	second.Inherit(&parent)

	require.Equal(t, []string{"parent-1", "second-1"}, pinModelPipelineNames(second.SocialRules))
	require.Equal(t, []string{"parent-1", "first-1"}, pinModelPipelineNames(first.SocialRules), "the first child keeps its own rule")
}

// TestTemplate_Inherit_Schema confirms the child's data schema gains the parent's properties.
func TestTemplate_Inherit_Schema(t *testing.T) {

	parent := NewTemplate("parent", nil)
	parent.Schema = schema.New(schema.Object{Properties: schema.ElementMap{
		"label":   schema.String{MaxLength: 10},
		"summary": schema.String{},
	}})

	child := NewTemplate("child", nil)
	child.Schema = schema.New(schema.Object{Properties: schema.ElementMap{
		"label": schema.String{MaxLength: 99},
	}})

	child.Inherit(&parent)

	properties := child.Schema.Element.(schema.Object).Properties
	require.Contains(t, properties, "summary")
	require.Equal(t, schema.String{MaxLength: 99}, properties["label"], "the child's own definition wins")
}

// TestTemplate_Inherit_AddParseTreeFails confirms a child that has already rendered reports the failure and moves on.
func TestTemplate_Inherit_AddParseTreeFails(t *testing.T) {

	parent := NewTemplate("parent", nil)
	_, err := parent.HTMLTemplate.New("extra").Parse("from the parent")
	require.NoError(t, err)

	child := NewTemplate("child", nil)
	_, err = child.HTMLTemplate.New("body").Parse("from the child")
	require.NoError(t, err)

	// html/template refuses new parse trees once any template in the set has executed
	var buffer bytes.Buffer
	require.NoError(t, child.HTMLTemplate.ExecuteTemplate(&buffer, "body", nil))

	parent.TemplateRole = "parent-role"

	require.NotPanics(t, func() { child.Inherit(&parent) })
	require.Nil(t, child.HTMLTemplate.Lookup("extra"), "the parent's template could not be added")
	require.Equal(t, "parent-role", child.TemplateRole, "the rest of the inheritance still happened")
}

// TestTemplate_Inherit_ZeroValueParent exposes the nil dereference on a parent that has no HTML template.
func TestTemplate_Inherit_ZeroValueParent(t *testing.T) {
	t.Skip("BUG: Template.Inherit panics when the parent's HTMLTemplate is nil (template.go:341); a parent decoded into a zero-value Template has none")

	child := NewTemplate("child", nil)
	parent := Template{TemplateRole: "parent-role"}

	child.Inherit(&parent)
	require.Equal(t, "parent-role", child.TemplateRole)
}

// TestTemplate_Inherit_NullMapInChild exposes the nil-map write after a document sets a keyed collection to null.
func TestTemplate_Inherit_NullMapInChild(t *testing.T) {
	t.Skip(`BUG: Template.Inherit panics with "assignment to entry in nil map" (template.go:308, 322, 329) when the child's JSON said "states": null; same for "roles" and "datasets"`)

	child := NewTemplate("child", nil)
	require.NoError(t, child.UnmarshalJSON([]byte(`{"states": null, "roles": null, "datasets": null}`)))

	parent := NewTemplate("parent", nil)
	parent.States["published"] = State{Label: "Published"}
	parent.AccessRoles["editor"] = Role{Label: "Editor"}
	parent.Datasets["colors"] = form.NewReadOnlyLookupGroup()

	child.Inherit(&parent)
	require.Contains(t, child.States, "published")
}

// TestTemplate_UnmarshalJSON_NullMaps pins the state that makes TestTemplate_Inherit_NullMapInChild panic.
func TestTemplate_UnmarshalJSON_NullMaps(t *testing.T) {

	// Looks wrong: only Actions is repaired after decoding, so a null leaves these three maps nil.
	template := NewTemplate("test", nil)
	require.NoError(t, template.UnmarshalJSON([]byte(`{"states": null, "roles": null, "datasets": null, "actions": null}`)))

	require.Nil(t, template.States)
	require.Nil(t, template.AccessRoles)
	require.Nil(t, template.Datasets)
	require.NotNil(t, template.Actions)
}

// TestTemplate_IsSearch confirms only the exact "search" role marks a search Template.
func TestTemplate_IsSearch(t *testing.T) {

	require.True(t, Template{TemplateRole: "search"}.IsSearch())

	for _, templateRole := range []string{"", "Search", "SEARCH", "search ", "article"} {
		require.False(t, Template{TemplateRole: templateRole}.IsSearch(), "role %q", templateRole)
	}

	// The Model plays no part
	require.False(t, Template{Model: "Search"}.IsSearch())
}

// TestTemplate_PrivilegedRoles confirms privileged roles are listed in label order, and make a Template subscribable.
func TestTemplate_PrivilegedRoles(t *testing.T) {

	template := NewTemplate("article", nil)
	require.False(t, template.IsSubscribable())
	require.NotNil(t, template.PrivilegedRoles())
	require.Empty(t, template.PrivilegedRoles())

	template.AccessRoles["editor"] = Role{RoleID: "editor", Label: "Editor"}
	require.False(t, template.IsSubscribable(), "an ordinary role does not make a Template subscribable")
	require.Empty(t, template.PrivilegedRoles())

	template.AccessRoles["gold"] = Role{RoleID: "gold", Label: "Zebra Tier", IsPrivileged: true}
	template.AccessRoles["silver"] = Role{RoleID: "silver", Label: "Apple Tier", IsPrivileged: true}
	template.AccessRoles["bronze"] = Role{RoleID: "bronze", Label: "Mango Tier", IsPrivileged: true}

	require.True(t, template.IsSubscribable())

	// Sorted by label, not by role ID
	require.Equal(t, []Role{
		{RoleID: "silver", Label: "Apple Tier", IsPrivileged: true},
		{RoleID: "bronze", Label: "Mango Tier", IsPrivileged: true},
		{RoleID: "gold", Label: "Zebra Tier", IsPrivileged: true},
	}, template.PrivilegedRoles())

	// A category is reserved when it shares its name with a privileged role
	require.True(t, template.IsPrivilegedCategory("gold"))
	require.False(t, template.IsPrivilegedCategory("editor"))
	require.False(t, template.IsPrivilegedCategory("photos"))
	require.False(t, template.IsPrivilegedCategory(""))

	// A Template with a nil role map is safe
	require.False(t, Template{}.IsPrivilegedCategory("gold"))
	require.False(t, Template{}.IsSubscribable())
	require.Empty(t, Template{}.PrivilegedRoles())
}

// TestTemplate_OEmbed_Edges confirms an "oembed" template is found by that exact name.
func TestTemplate_OEmbed_Edges(t *testing.T) {

	template := NewTemplate("article", nil)
	require.False(t, template.HasOEmbed())
	require.Nil(t, template.GetOEmbed())

	_, err := template.HTMLTemplate.New("OEmbed").Parse("wrong case")
	require.NoError(t, err)
	require.False(t, template.HasOEmbed(), "the name is case-sensitive")

	_, err = template.HTMLTemplate.New("oembed").Parse("<b>{{.}}</b>")
	require.NoError(t, err)
	require.True(t, template.HasOEmbed())

	oembed := template.GetOEmbed()
	require.NotNil(t, oembed)
	require.Equal(t, "oembed", oembed.Name())

	var buffer bytes.Buffer
	require.NoError(t, oembed.Execute(&buffer, "<x>"))
	require.Equal(t, "<b>&lt;x&gt;</b>", buffer.String())
}

// TestTemplate_OEmbed_ZeroValue_Edges exposes the nil dereference on a Template that has no HTML template.
func TestTemplate_OEmbed_ZeroValue_Edges(t *testing.T) {
	t.Skip("BUG: Template.HasOEmbed and GetOEmbed panic when HTMLTemplate is nil (template.go:399, template.go:405), as on any zero-value Template")

	require.False(t, Template{}.HasOEmbed())
	require.Nil(t, Template{}.GetOEmbed())
}

// TestTemplateModelNames confirms every registered model is listed once, followed by "Stream", "None" and "".
func TestTemplateModelNames(t *testing.T) {

	names := TemplateModelNames()

	require.Len(t, names, len(templateModelRegistry)+3)
	require.Equal(t, []string{"Stream", "None", ""}, names[len(names)-3:])

	// The registry part is in map order, so compare it sorted
	registered := slices.Clone(names[:len(names)-3])
	slices.Sort(registered)

	require.Equal(t, []string{
		"Conversations", "Domain", "Followers", "Following", "Group", "Identity", "Inbox", "Notifications",
		"Outbox", "Relay", "Rule", "SSO", "Search", "Settings", "StarterPack", "Syndication", "Tag", "User",
	}, registered)

	// Each call returns a fresh slice
	names[0] = "CHANGED"
	require.NotContains(t, TemplateModelNames(), "CHANGED")
}

// TestTemplate_NewObject confirms each model name builds a pointer to its own type, with Stream as the fallback.
func TestTemplate_NewObject(t *testing.T) {

	// check defines one model name and the type of object it must build
	check := func(model string, want any) {
		t.Helper()
		t.Run("model "+model, func(t *testing.T) {
			require.IsType(t, want, Template{Model: model}.NewObject())
		})
	}

	for _, model := range []string{"User", "Outbox", "Inbox", "Settings", "Conversations", "Notifications"} {
		check(model, &User{})
	}

	for _, model := range []string{"Domain", "Search", "SSO", "Followers", "Following", "Syndication"} {
		check(model, &WritableDomain{})
	}

	check("Group", &Group{})
	check("Identity", &Identity{})
	check("Relay", &Relay{})
	check("Rule", &Rule{})
	check("Tag", &SearchTag{})

	// Anything unregistered falls back to a Stream, including names that differ only by case
	for _, model := range []string{"Stream", "None", "", "user", "USER", "Unknown", " User"} {
		check(model, &Stream{})
	}

	// Each call builds a new object
	template := Template{Model: "User"}
	first, isUser := template.NewObject().(*User)
	require.True(t, isUser)
	second, isUser := template.NewObject().(*User)
	require.True(t, isUser)
	require.NotSame(t, first, second)
	require.NotEqual(t, first.UserID, second.UserID)
}

// TestTemplate_BaseSchema confirms each model name returns its own schema, with Stream as the fallback.
func TestTemplate_BaseSchema(t *testing.T) {

	// hasProperty reports whether the model's base schema declares the property
	hasProperty := func(model string, property string) bool {
		object, isObject := Template{Model: model}.BaseSchema().(schema.Object)
		require.True(t, isObject, "model %q", model)
		_, found := object.Properties[property]
		return found
	}

	require.True(t, hasProperty("User", "username"))
	require.True(t, hasProperty("Outbox", "username"))
	require.False(t, hasProperty("User", "templateId"))

	require.True(t, hasProperty("Rule", "trigger"))
	require.False(t, hasProperty("Rule", "username"))

	// Unregistered names fall back to the Stream schema
	for _, model := range []string{"Stream", "None", "", "user", "Unknown"} {
		require.True(t, hasProperty(model, "templateId"), "model %q", model)
		require.False(t, hasProperty(model, "username"), "model %q", model)
	}

	require.Equal(t, templateModelStreamDefault.schema(), templateModelForName("nope").schema())
}

// TestNewObjectPointer confirms the wrapper calls the constructor each time and returns a pointer to the result.
func TestNewObjectPointer(t *testing.T) {

	calls := 0
	build := newObjectPointer(func() int {
		calls++
		return calls * 10
	})

	first, isPointer := build().(*int)
	require.True(t, isPointer)
	require.Equal(t, 10, *first)

	second, isPointer := build().(*int)
	require.True(t, isPointer)
	require.Equal(t, 20, *second)
	require.NotSame(t, first, second)
	require.Equal(t, 2, calls)
}

// TestTemplate_UnsupportedSchemaProperties_EarlyReturns confirms the check is skipped for other models and clean schemas.
func TestTemplate_UnsupportedSchemaProperties_EarlyReturns(t *testing.T) {

	orphan := schema.New(schema.Object{Properties: schema.ElementMap{"title": schema.String{}}})

	// Only the exact model name "Stream" is checked; the implied Stream models are not
	for _, model := range []string{"", "None", "User", "stream", "Unknown"} {
		template := NewTemplate("test", nil)
		template.Model = model
		template.Schema = orphan
		require.Nil(t, template.UnsupportedSchemaProperties(), "model %q", model)
	}

	// A schema that the Stream fully supports returns nil without walking its properties
	clean := NewTemplate("test", nil)
	clean.Model = "Stream"
	clean.Schema = schema.New(schema.Object{Properties: schema.ElementMap{"label": schema.String{}}})
	require.Nil(t, clean.UnsupportedSchemaProperties())

	// A Stream Template with no schema fails to normalize, but has no properties to report
	empty := NewTemplate("test", nil)
	empty.Model = "Stream"
	result := empty.UnsupportedSchemaProperties()
	require.NotNil(t, result)
	require.Empty(t, result)
}

// TestTemplate_UnsupportedSchemaProperties_Sorted confirms every orphan is reported, in path order.
func TestTemplate_UnsupportedSchemaProperties_Sorted(t *testing.T) {

	template := NewTemplate("test", nil)
	template.Model = "Stream"
	template.Schema = schema.New(schema.Object{Properties: schema.ElementMap{
		"zebra": schema.String{},
		"label": schema.String{},
		"apple": schema.String{},
		"mango": schema.Integer{},
	}})

	require.Equal(t, []string{"apple", "mango", "zebra"}, template.UnsupportedSchemaProperties())
}

// TestPathToSchema confirms a dotted path becomes one nested object per segment, around the element.
func TestPathToSchema(t *testing.T) {

	leaf := schema.String{MaxLength: 5}

	require.Equal(t,
		schema.Object{Properties: schema.ElementMap{"label": leaf}},
		pathToSchema("label", leaf))

	require.Equal(t,
		schema.Object{Properties: schema.ElementMap{
			"data": schema.Object{Properties: schema.ElementMap{
				"links": schema.Object{Properties: schema.ElementMap{"href": leaf}},
			}},
		}},
		pathToSchema("data.links.href", leaf))

	// An empty path still wraps the element once, under an empty name
	require.Equal(t,
		schema.Object{Properties: schema.ElementMap{"": leaf}},
		pathToSchema("", leaf))

	// Empty segments are kept as empty names
	require.Equal(t,
		schema.Object{Properties: schema.ElementMap{
			"a": schema.Object{Properties: schema.ElementMap{
				"": schema.Object{Properties: schema.ElementMap{"b": leaf}},
			}},
		}},
		pathToSchema("a..b", leaf))

	// A nil element is wrapped like any other
	require.Equal(t,
		schema.Object{Properties: schema.ElementMap{"x": nil}},
		pathToSchema("x", nil))
}

// FuzzPathToSchema confirms any path nests to a depth of one object per dot-separated segment.
func FuzzPathToSchema(f *testing.F) {

	f.Add("label")
	f.Add("data.links.href")
	f.Add("")
	f.Add("a..b")
	f.Add("...")
	f.Add("\xff.\x00")

	f.Fuzz(func(t *testing.T, path string) {

		leaf := schema.String{MaxLength: 5}
		current := pathToSchema(path, leaf)

		// Walk down one object per segment; the leaf must be at the bottom
		for _, segment := range strings.Split(path, ".") {
			object, isObject := current.(schema.Object)

			if !isObject {
				t.Fatalf("pathToSchema(%q) is missing an object at segment %q", path, segment)
			}

			if len(object.Properties) != 1 {
				t.Fatalf("pathToSchema(%q) has %d properties at segment %q", path, len(object.Properties), segment)
			}

			next, found := object.Properties[segment]

			if !found {
				t.Fatalf("pathToSchema(%q) has no property %q", path, segment)
			}

			current = next
		}

		if !reflect.DeepEqual(current, schema.Element(leaf)) {
			t.Fatalf("pathToSchema(%q) does not end in the original element", path)
		}
	})
}

// TestCompareTemplate confirms Templates order by Sort first and by ID second.
func TestCompareTemplate(t *testing.T) {

	// check defines one pair of Templates and the comparison expected
	check := func(name string, a Template, b Template, want int) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, CompareTemplate(a, b))
			require.Equal(t, -want, CompareTemplate(b, a), "the comparison is antisymmetric")
		})
	}

	check("a lower sort comes first", Template{Sort: 1, TemplateID: "z"}, Template{Sort: 2, TemplateID: "a"}, -1)
	check("a negative sort comes before zero", Template{Sort: -1}, Template{Sort: 0}, -1)
	check("equal sorts fall back to the ID", Template{Sort: 5, TemplateID: "apple"}, Template{Sort: 5, TemplateID: "banana"}, -1)
	check("IDs compare by byte, so upper case comes first", Template{TemplateID: "Zebra"}, Template{TemplateID: "apple"}, -1)
	check("an empty ID comes before any other", Template{TemplateID: ""}, Template{TemplateID: "a"}, -1)
	check("identical sort and ID are equal", Template{Sort: 3, TemplateID: "same", Label: "one"}, Template{Sort: 3, TemplateID: "same", Label: "two"}, 0)
	check("two zero values are equal", Template{}, Template{}, 0)

	// It sorts a slice the way slices.SortFunc expects
	templates := []Template{
		{Sort: 2, TemplateID: "b"},
		{Sort: 1, TemplateID: "z"},
		{Sort: 2, TemplateID: "a"},
		{Sort: 0, TemplateID: "m"},
	}
	slices.SortFunc(templates, CompareTemplate)

	ids := make([]string, 0, len(templates))
	for _, template := range templates {
		ids = append(ids, template.TemplateID)
	}

	require.Equal(t, []string{"m", "z", "a", "b"}, ids)
}

package model

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/translate"
	"github.com/hjson/hjson-go/v4"
	"github.com/stretchr/testify/require"
)

// TestTemplate_ParseTagFields confirms the hjson keys "tagPaths" and "tagUrl" map to the Template fields.
func TestTemplate_ParseTagFields(t *testing.T) {
	template := NewTemplate("test", nil)

	err := hjson.Unmarshal([]byte(`{tagPaths:["content.html"], tagUrl:"/search?q="}`), &template)

	require.Nil(t, err)
	require.Equal(t, []string{"content.html"}, template.TagPaths)
	require.Equal(t, "/search?q=", template.TagURL)
}

// TestTemplate_Inherit_TagURL confirms that an empty child inherits the parent's TagURL.
func TestTemplate_Inherit_TagURL(t *testing.T) {
	parent := NewTemplate("parent", nil)
	parent.TagURL = "/search?q="

	child := NewTemplate("child", nil)
	child.Inherit(&parent)

	require.Equal(t, "/search?q=", child.TagURL)
}

// TestTemplate_Inherit_TagURL_ChildOverride confirms that a child's own TagURL is not overwritten.
func TestTemplate_Inherit_TagURL_ChildOverride(t *testing.T) {
	parent := NewTemplate("parent", nil)
	parent.TagURL = "/search?q="

	child := NewTemplate("child", nil)
	child.TagURL = "/home?q="
	child.Inherit(&parent)

	require.Equal(t, "/home?q=", child.TagURL)
}

// TestTemplate_Inherit_TagPathsNotInherited confirms that TagPaths deliberately does NOT inherit.
// External template packages depend on this: each concrete template must declare its own tagPaths.
func TestTemplate_Inherit_TagPathsNotInherited(t *testing.T) {
	parent := NewTemplate("parent", nil)
	parent.TagPaths = []string{"data.tags"}

	child := NewTemplate("child", nil)
	child.Inherit(&parent)

	require.Empty(t, child.TagPaths)
}

// TestTemplate_ParseDefaultChildren confirms that each entry's quoted, dotted keys and values reach DefaultChildren unchanged.
func TestTemplate_ParseDefaultChildren(t *testing.T) {
	template := NewTemplate("test", nil)

	err := hjson.Unmarshal([]byte(`{defaultChildren:[
		{templateId:"qwerty-collection", label:"Articles", "data.layout":"column-3"}
		{templateId:"qwerty-collection", label:"Notes", "data.zoom":"11", "groups.viewer.0":"000000000000000000000000"}
	]}`), &template)

	require.Nil(t, err)
	require.Len(t, template.DefaultChildren, 2)
	require.Equal(t, "Articles", template.DefaultChildren[0]["label"])
	require.Equal(t, "column-3", template.DefaultChildren[0]["data.layout"])
	require.Equal(t, "Notes", template.DefaultChildren[1]["label"])
	require.Equal(t, "11", template.DefaultChildren[1]["data.zoom"])
	require.Equal(t, "000000000000000000000000", template.DefaultChildren[1]["groups.viewer.0"])
}

// TestTemplate_Inherit_DefaultChildren confirms that an empty child inherits the parent's DefaultChildren.
func TestTemplate_Inherit_DefaultChildren(t *testing.T) {
	parent := NewTemplate("parent", nil)
	parent.DefaultChildren = []mapof.Any{{"templateId": "from-parent"}}

	child := NewTemplate("child", nil)
	child.Inherit(&parent)

	require.Equal(t, []mapof.Any{{"templateId": "from-parent"}}, child.DefaultChildren)
}

// TestTemplate_Inherit_DefaultChildren_ChildOverride confirms that a child's own DefaultChildren replace the
// parent's whole list, rather than adding to it.
func TestTemplate_Inherit_DefaultChildren_ChildOverride(t *testing.T) {
	parent := NewTemplate("parent", nil)
	parent.DefaultChildren = []mapof.Any{{"templateId": "from-parent"}, {"templateId": "also-from-parent"}}

	child := NewTemplate("child", nil)
	child.DefaultChildren = []mapof.Any{{"templateId": "from-child"}}
	child.Inherit(&parent)

	require.Equal(t, []mapof.Any{{"templateId": "from-child"}}, child.DefaultChildren)
}

// TestTemplate_Inherit_HTMLTemplate confirms a child receives the parent's named templates.
// This is what lets base-widget-editor ship a shared canvas.
func TestTemplate_Inherit_HTMLTemplate(t *testing.T) {

	parent := NewTemplate("parent", nil)
	_, err := parent.HTMLTemplate.New("layout-controls").Parse(`FROM-PARENT`)
	require.Nil(t, err)

	child := NewTemplate("child", nil)
	child.Inherit(&parent)

	require.NotNil(t, child.HTMLTemplate.Lookup("layout-controls"))
	require.Equal(t, "FROM-PARENT", executeNamed(t, &child, "layout-controls"))
}

// TestTemplate_Inherit_HTMLTemplate_ChildWins confirms that a child's own definition of a
// named template is NOT replaced by the parent's.  The "layout-controls" slot depends on
// this: base-widget-editor ships an empty default, and any template that wants controls
// simply defines its own and has it win.
func TestTemplate_Inherit_HTMLTemplate_ChildWins(t *testing.T) {

	parent := NewTemplate("parent", nil)
	_, err := parent.HTMLTemplate.New("layout-controls").Parse(`FROM-PARENT`)
	require.Nil(t, err)

	child := NewTemplate("child", nil)
	_, err = child.HTMLTemplate.New("layout-controls").Parse(`FROM-CHILD`)
	require.Nil(t, err)

	child.Inherit(&parent)

	require.Equal(t, "FROM-CHILD", executeNamed(t, &child, "layout-controls"))
}

// executeNamed renders one named template from a Template's parse tree
func executeNamed(t *testing.T, template *Template, name string) string {
	t.Helper()
	var buffer strings.Builder
	require.Nil(t, template.HTMLTemplate.ExecuteTemplate(&buffer, name, nil))
	return buffer.String()
}

// TestTemplate_Inherit_SocialRules_SiblingsDoNotShare confirms that two children of one parent
// each keep their own rules, when the parent's list has room to grow in place
func TestTemplate_Inherit_SocialRules_SiblingsDoNotShare(t *testing.T) {

	// A parent that has itself inherited rules can hold spare capacity
	parent := NewTemplate("parent", nil)
	parent.SocialRules = make(translate.Pipeline, 1, 8)
	parent.SocialRules[0] = testSocialRule(t, "parent")

	first := NewTemplate("first", nil)
	first.SocialRules = translate.Pipeline{testSocialRule(t, "first")}

	second := NewTemplate("second", nil)
	second.SocialRules = translate.Pipeline{testSocialRule(t, "second")}

	first.Inherit(&parent)
	second.Inherit(&parent)

	require.Equal(t, []any{"parent", "first"}, testRuleTargets(first.SocialRules))
	require.Equal(t, []any{"parent", "second"}, testRuleTargets(second.SocialRules))
	require.Equal(t, []any{"parent"}, testRuleTargets(parent.SocialRules))
}

// testSocialRule returns a social rule that copies "label" into the named target
func testSocialRule(t *testing.T, target string) translate.Rule {
	t.Helper()
	pipeline, err := translate.NewFromMap(map[string]any{"path": "label", "target": target})
	require.NoError(t, err)
	return pipeline[0]
}

// testRuleTargets returns the target of each rule, in order
func testRuleTargets(pipeline translate.Pipeline) []any {
	result := make([]any, 0, len(pipeline))
	for _, rule := range pipeline.MarshalSliceOfMap() {
		result = append(result, rule["target"])
	}
	return result
}

// TestTemplate_Inherit_NullMaps fills maps that a child's JSON sets to null, instead of panicking
func TestTemplate_Inherit_NullMaps(t *testing.T) {

	parent := newInheritMapsParent()

	child := NewTemplate("child", nil)
	require.NoError(t, json.Unmarshal([]byte(`{"datasets":null, "search":null, "roles":null, "states":null, "actions":null}`), &child))
	require.Nil(t, child.States, "the test needs the child's maps to really be nil")

	require.NotPanics(t, func() { child.Inherit(&parent) })
	requireInheritedMaps(t, child)
}

// TestTemplate_Inherit_ZeroValue inherits into, and from, Templates that were never initialized
func TestTemplate_Inherit_ZeroValue(t *testing.T) {

	// A zero-value child takes the parent's maps
	parent := newInheritMapsParent()
	child := Template{}

	require.NotPanics(t, func() { child.Inherit(&parent) })
	requireInheritedMaps(t, child)

	// A zero-value parent has nothing to give, and no compiled HTML to copy
	child = NewTemplate("child", nil)
	require.NotPanics(t, func() { child.Inherit(&Template{}) })
}

// newInheritMapsParent returns a parent Template with one entry in each map that Inherit merges
func newInheritMapsParent() Template {

	parent := NewTemplate("parent", nil)
	parent.Datasets["colors"] = nil
	parent.SearchOptions["title"] = nil
	parent.AccessRoles["editor"] = Role{}
	parent.States["draft"] = State{}
	parent.Actions["view"] = Action{}

	return parent
}

// requireInheritedMaps confirms a child received each entry from newInheritMapsParent
func requireInheritedMaps(t *testing.T, child Template) {

	require.Contains(t, child.Datasets, "colors")
	require.Contains(t, child.SearchOptions, "title")
	require.Contains(t, child.AccessRoles, "editor")
	require.Contains(t, child.States, "draft")
	require.Contains(t, child.Actions, "view")
}

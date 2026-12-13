package service

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/model/step"
	"github.com/EmissarySocial/emissary/tools/set"
	emissarytemplates "github.com/EmissarySocial/emissary/tools/templates"
	"github.com/stretchr/testify/require"
)

// TestEmbeddedTemplates_MenubarActions confirms that Promote is the single control that takes an
// article live, on every variant, and that its `promote-draft` really does publish.
//
// RULE: promoting is the only path to `save-and-publish` that the menu bar offers, and
// `save-and-publish` is what moves an article into the state its viewers may see, which
// Common.Navigation filters on for everyone but a domain owner.  A variant that overrides
// `promote-draft` away therefore drops out of auto-generated navigation, and nothing else reports that.
func TestEmbeddedTemplates_MenubarActions(t *testing.T) {

	const root = "../_embed/templates"

	entries, err := os.ReadDir(root)
	require.NoError(t, err)

	emailService := testServerEmail()

	templateService := &Template{
		templatePrep: make(set.Map[model.Template]),
		funcMap:      emissarytemplates.FuncMap(nullIconProvider{}),
		emailService: &emailService,
	}

	for _, entry := range entries {

		if !entry.IsDir() {
			continue
		}

		filesystem := os.DirFS(filepath.Join(root, entry.Name()))

		if definitionType, definition := findDefinition(filesystem); definitionType == DefinitionTemplate {
			require.NoError(t, templateService.Add(entry.Name(), filesystem, definition), "template %q does not load", entry.Name())
		}
	}

	require.NoError(t, templateService.calculateAllInheritance())

	// menubar returns the source of the `edit-menubar` that the named Template actually renders,
	// after inheritance has chosen between its own copy and its parent's
	menubar := func(templateID string) string {

		template, exists := templateService.templatePrep[templateID]
		require.True(t, exists, "template %q is not loaded", templateID)

		partial := template.HTMLTemplate.Lookup("edit-menubar")
		require.NotNil(t, partial, "template %q has no edit-menubar", templateID)

		return partial.Tree.Root.String()
	}

	for _, templateID := range []string{"article-base", "article-editorjs", "article-html", "article-markdown", "article-remote", "article-two-column"} {

		source := menubar(templateID)

		// The chrome must still be able to report an inline failure, and Delete must survive
		require.Contains(t, source, "htmx-response-message", "%s must keep the inline error target", templateID)
		require.Contains(t, source, "delete", "%s must still offer Delete", templateID)

		// One button takes an article live, and it is this one
		require.Contains(t, source, "saveAndPromote()", "%s must offer Promote", templateID)
		require.Contains(t, source, "discard-draft", "%s must offer Discard Draft", templateID)

		// Publish is the split button's primary action, and the other draft actions sit in its menu
		require.Contains(t, source, "install SplitButton", "%s must draw the split button", templateID)
		require.Regexp(t, publishButtonLabel, source, "%s must label Promote as Publish", templateID)
		require.Contains(t, source, "split-button-toggle", "%s must offer the split button's menu", templateID)
		require.NotContains(t, source, "three-dots", "%s must not keep the old menu", templateID)

		// The draft workflow is what Promote drives, so the action behind it has to publish
		require.True(t, promotePublishes(t, templateService, templateID),
			"%s: promote-draft must run save-and-publish, or Promote cannot take the article live", templateID)

		// Info saves into the draft, so its button says so
		require.Contains(t, editOptions(t, templateService, templateID, "properties"), "submit-label:Update Draft",
			"%s: the Info modal's button must say Update Draft", templateID)
	}
}

// publishButtonLabel matches a button whose only text is "Publish", padded with spaces or &nbsp;
var publishButtonLabel = regexp.MustCompile(`>(\s|&nbsp;)*Publish(\s|&nbsp;)*</button>`)

// TestThemeGlobal_SplitButton confirms that the global bundles define the behavior and styles
// that the article menu bar's split button installs
func TestThemeGlobal_SplitButton(t *testing.T) {

	const root = "../_embed/templates/theme-global"

	behavior, err := os.ReadFile(filepath.Join(root, "hyperscript", "splitButton._hs"))
	require.NoError(t, err)
	require.Contains(t, string(behavior), "behavior SplitButton")
	require.Contains(t, string(behavior), "on click from elsewhere", "an outside click must close the menu")
	require.Contains(t, string(behavior), "key is 'Escape'", "Escape must close the menu")
	require.Contains(t, string(behavior), "pointerenter[pointerType is 'mouse']", "only a mouse may open the menu by hovering")
	require.Contains(t, string(behavior), "wait 500ms", "a hovered menu must wait 500ms before closing")

	stylesheet, err := os.ReadFile(filepath.Join(root, "stylesheet", "03-widgets-splitButton.css"))
	require.NoError(t, err)
	require.Contains(t, string(stylesheet), ".split-button-menu[hidden]", "the menu's display must not outrank [hidden]")
	require.Contains(t, string(stylesheet), ".split-button-menu::before", "the gap above the menu must not end a hover")
}

// promotePublishes reports whether the named Template's `promote-draft` action, as inheritance
// resolved it, still contains the save-and-publish step that takes a Stream live.
func promotePublishes(t *testing.T, templateService *Template, templateID string) bool {

	t.Helper()

	template, exists := templateService.templatePrep[templateID]
	require.True(t, exists, "template %q is not loaded", templateID)

	action, exists := template.Actions["promote-draft"]
	require.True(t, exists, "template %q has no promote-draft action", templateID)

	for _, item := range action.Steps {
		if _, ok := item.(step.SaveAndPublish); ok {
			return true
		}
	}

	return false
}

// editOptions returns the source of every option on the `edit` steps inside the named action,
// searching through with-draft and as-modal wrappers
func editOptions(t *testing.T, templateService *Template, templateID string, actionID string) []string {

	t.Helper()

	template, exists := templateService.templatePrep[templateID]
	require.True(t, exists, "template %q is not loaded", templateID)

	action, exists := template.Actions[actionID]
	require.True(t, exists, "template %q has no %s action", templateID, actionID)

	result := make([]string, 0)
	pending := action.Steps

	for len(pending) > 0 {

		item := pending[0]
		pending = pending[1:]

		switch typed := item.(type) {
		case step.WithDraft:
			pending = append(pending, typed.SubSteps...)
		case step.AsModal:
			pending = append(pending, typed.SubSteps...)
		case step.EditModelObject:
			for _, option := range typed.Options {
				result = append(result, option.Root.String())
			}
		}
	}

	return result
}

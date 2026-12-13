package tests

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// knownDeadLinks lists the page-head links, as folder/file: action, that name an action no
// Template serves, with the bug each waits on. A fixed one must leave the list.
var knownDeadLinks = map[string]string{
	"atlas-outbox/liked.html: websub":   "BUG-005903",
	"atlas-outbox/outbox.html: websub":  "BUG-005903",
	"atlas-outbox/replied.html: websub": "BUG-005903",
	"bandwagon-search/view.html: feed":  "BUG-005903",
}

// linkHref matches the href of every <link> element
var linkHref = regexp.MustCompile(`<link\b[^>]*\bhref="([^"]+)"`)

// actionLink matches a link to an action on a profile, a Stream, or a search, and captures the scope and the action
var actionLink = regexp.MustCompile(`^(?:\{\{\s*\.Host\s*\}\})?/(@\{\{\s*\.UserID\s*\}\}|\{\{\s*\.StreamID\s*\}\}|\{\{\s*\.Token\s*\}\})/([A-Za-z0-9_-]+)(?:[?#]|$)`)

// templateIDPattern matches the templateId of a template.hjson
var templateIDPattern = regexp.MustCompile(`(?m)^\s*"?templateId"?\s*:\s*"?([A-Za-z0-9_-]+)"?`)

// TestLinks_NameAnAction verifies that every <link> to an action of a profile, Stream, or
// search names an action that a Template serves, so that no page head advertises a 400
func TestLinks_NameAnAction(t *testing.T) {

	for _, group := range templateGroups {
		t.Run(group.Name, func(t *testing.T) {

			loaded := loadGroup(t, group)
			location := group.Locations[len(group.Locations)-1]
			dead := map[string]bool{}
			scanned := map[string]bool{}

			// Collect every outbox, because a profile link reaches the outbox its User chose
			outboxIDs := make([]string, 0)

			for _, templateID := range loaded.templateIDs() {
				template, err := loaded.Templates.Load(templateID)
				require.NoError(t, err)

				if template.TemplateRole == "user-outbox" {
					outboxIDs = append(outboxIDs, templateID)
				}
			}

			// Check every HTML file of every Template that this group's own location defines
			definitions, err := filepath.Glob(filepath.Join(location, "*", "template.hjson"))
			require.NoError(t, err)

			for _, definition := range definitions {

				folder := filepath.Dir(definition)
				folderName := filepath.Base(folder)
				scanned[folderName] = true

				templateID := readTemplateID(t, definition)
				files, err := filepath.Glob(filepath.Join(folder, "*.html"))
				require.NoError(t, err)

				for _, file := range files {
					for _, link := range actionLinks(t, file) {

						// A profile link must reach every outbox, and any other link the folder's own Template
						owners := []string{templateID}

						if strings.HasPrefix(link.scope, "@") {
							owners = outboxIDs
						}

						for _, ownerID := range owners {

							template, err := loaded.Templates.Load(ownerID)
							require.NoError(t, err, "%s: loading %s", file, ownerID)

							if _, exists := template.Actions[link.action]; !exists {
								dead[folderName+"/"+filepath.Base(file)+": "+link.action] = true
							}
						}
					}
				}
			}

			// RULE: A link outside the known list must name an action, and one on it must still fail, so the list stays true
			for _, where := range sortedKeys(dead) {
				_, known := knownDeadLinks[where]
				assert.True(t, known, "%s: a <link> names an action that no Template serves", where)
			}

			for _, where := range sortedKeys(knownDeadLinks) {
				if folderName, _, _ := strings.Cut(where, "/"); scanned[folderName] {
					assert.True(t, dead[where], "%s resolves now, so remove it from knownDeadLinks (%s)", where, knownDeadLinks[where])
				}
			}
		})
	}
}

// actionLinkMatch is one <link> to an action: its scope (the profile, Stream, or search) and the action's name
type actionLinkMatch struct {
	scope  string
	action string
}

// actionLinks returns every <link> in an HTML file whose href names an action
func actionLinks(t *testing.T, filename string) []actionLinkMatch {

	t.Helper()

	content, err := os.ReadFile(filename) // #nosec G304 -- the path comes from a Glob over this repository's template folders
	require.NoError(t, err)

	result := make([]actionLinkMatch, 0)

	for _, href := range linkHref.FindAllStringSubmatch(string(content), -1) {
		if match := actionLink.FindStringSubmatch(href[1]); match != nil {
			result = append(result, actionLinkMatch{scope: match[1], action: match[2]})
		}
	}

	return result
}

// readTemplateID returns the templateId that a template.hjson declares
func readTemplateID(t *testing.T, filename string) string {

	t.Helper()

	content, err := os.ReadFile(filename) // #nosec G304 -- the path comes from a Glob over this repository's template folders
	require.NoError(t, err)

	match := templateIDPattern.FindSubmatch(content)
	require.NotNil(t, match, "%s declares no templateId", filename)

	return string(match[1])
}

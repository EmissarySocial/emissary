package tests

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
)

// formButton is one <button> that submits the form around it although it does not say so
type formButton struct {
	Line  int    // Line of the button's start tag, counted from 1
	Label string // Text inside the button, trimmed
}

// TestFormButtons_DeclareType verifies that no template has a clickable button inside a form
// that submits the form only because it declares no type (BUG-006202).
func TestFormButtons_DeclareType(t *testing.T) {

	for _, location := range formButtonLocations() {
		t.Run(location, func(t *testing.T) {

			if _, err := os.Stat(location); err != nil {
				t.Skipf("template location %q is not checked out", location)
			}

			scanned := 0

			err := filepath.WalkDir(location, func(path string, entry fs.DirEntry, err error) error {

				if err != nil {
					return err
				}

				if entry.IsDir() || filepath.Ext(path) != ".html" {
					return nil
				}

				source, err := os.ReadFile(path)
				if err != nil {
					return err
				}

				scanned++

				// RULE: A bare <button> inside a <form> submits it; see "htmx and clicks" in _embed/templates/AGENTS.md
				for _, button := range untypedFormButtons(source) {
					assert.Fail(t, "untyped button inside a form",
						"%s:%d: button %q has no type, so a click submits the form around it; add type=\"button\" or, if it is meant to submit, type=\"submit\"",
						path, button.Line, button.Label)
				}

				return nil
			})

			require.NoError(t, err)
			require.Positive(t, scanned, "no .html files under %s -- this test is watching nothing", location)
		})
	}
}

// formButtonLocations returns every distinct template location in templateGroups, plus the setup pages
func formButtonLocations() []string {

	result := []string{"../_embed/setup"}
	seen := map[string]bool{}

	for _, group := range templateGroups {
		for _, location := range group.Locations {
			if !seen[location] {
				seen[location] = true
				result = append(result, location)
			}
		}
	}

	return result
}

// untypedFormButtons returns each button inside a form that submits it only because it declares no type.
// Disabled buttons, htmx buttons, and buttons whose script halts the event cannot submit and are skipped.
func untypedFormButtons(source []byte) []formButton {

	// open is the index in result of the button whose label is being read, or -1
	for result, open, formDepth, line, tokenizer := []formButton{}, -1, 0, 1, html.NewTokenizer(bytes.NewReader(source)); ; line += bytes.Count(tokenizer.Raw(), []byte("\n")) {

		switch tokenType, token := tokenizer.Next(), tokenizer.Token(); tokenType {

		case html.ErrorToken:
			for index := range result {
				result[index].Label = strings.Join(strings.Fields(result[index].Label), " ")
			}
			return result

		case html.TextToken:
			if open >= 0 {
				result[open].Label += token.Data
			}

		case html.StartTagToken, html.SelfClosingTagToken:
			switch {
			case token.Data == "form":
				formDepth++
			case token.Data != "button":
			case formDepth == 0:
			case !submitsByDefault(token.Attr):
			default:
				result = append(result, formButton{Line: line})
				open = len(result) - 1
			}

		case html.EndTagToken:
			switch token.Data {
			case "form":
				formDepth = max(formDepth-1, 0)
			case "button":
				open = -1
			}
		}
	}
}

// submitsByDefault reports whether a button with these attributes submits its form only because it has no type
func submitsByDefault(attributes []html.Attribute) bool {

	for _, attribute := range attributes {

		switch strings.TrimPrefix(attribute.Key, "data-") {

		case "type", "disabled", "hx-get", "hx-post", "hx-put", "hx-patch", "hx-delete":
			return false

		case "script", "_":
			if strings.Contains(attribute.Val, "halt") {
				return false
			}
		}
	}

	return true
}

// TestUntypedFormButtons pins which buttons the scanner reports, and on which line
func TestUntypedFormButtons(t *testing.T) {

	found := func(name string, source string, want ...formButton) {
		t.Run(name, func(t *testing.T) {
			if want == nil {
				want = []formButton{}
			}
			assert.Equal(t, want, untypedFormButtons([]byte(source)))
		})
	}

	none := func(name string, source string) {
		found(name, source)
	}

	// Reported: these submit the form around them
	found("cancel with script", `<form method="post"><button script="on click trigger closeModal">Cancel</button></form>`, formButton{Line: 1, Label: "Cancel"})
	found("plain button", "<form>\n\n<button class=\"primary\">\n  Go  <b>now</b>\n</button></form>", formButton{Line: 3, Label: "Go now"})
	found("nested element inside form", "<form>\n<div><div>\n<button>One</button></div></div>\n</form>", formButton{Line: 3, Label: "One"})
	found("script that does not halt", `<form><button _="on click send closeModal">Close</button></form>`, formButton{Line: 1, Label: "Close"})
	found("uppercase tag", `<FORM><BUTTON>Upper</BUTTON></FORM>`, formButton{Line: 1, Label: "Upper"})
	found("template action in label", `<form><button>{{icon "x"}} Close</button></form>`, formButton{Line: 1, Label: `{{icon "x"}} Close`})
	found("two forms", "<form><button>A</button></form>\n<form><button>B</button></form>", formButton{Line: 1, Label: "A"}, formButton{Line: 2, Label: "B"})
	found("unclosed form", `<form><button>Open</button>`, formButton{Line: 1, Label: "Open"})
	found("unclosed button", `<form><button>Dangling`, formButton{Line: 1, Label: "Dangling"})

	// Not reported: these cannot submit, or are outside every form
	none("empty source", "")
	none("type button", `<form><button type="button">Cancel</button></form>`)
	none("type submit", `<form><button type="submit">Save</button></form>`)
	none("uppercase type", `<form><button TYPE="button">Cancel</button></form>`)
	none("empty type", `<form><button type>Cancel</button></form>`)
	none("disabled spinner", `<form><button class="htmx-request-show" disabled>Saving</button></form>`)
	none("htmx get", `<form><button hx-get="/x">Edit</button></form>`)
	none("htmx post with data prefix", `<form><button data-hx-post="/x">Edit</button></form>`)
	none("script halts the event", `<form><button script="on click halt the event then trigger closeModal">Cancel</button></form>`)
	none("data-script halts", `<form><button data-script="on click halt">Cancel</button></form>`)
	none("outside any form", `<button script="on click send closeModal">Close Window</button>`)
	none("after the form closes", `<form></form><button>Close</button>`)
	none("stray close before form", `</form></form><button>Close</button>`)
	none("button text inside script", `<form><script>var b = "<button>x</button>";</script></form>`)
	none("button in a comment", `<form><!-- <button>x</button> --></form>`)
	none("input type submit", `<form><input type="submit"></form>`)
	none("invalid utf8", "<form>\xff\xfe<butt")

	// A button opened inside another keeps the first one's label
	found("nested buttons", "<form><button>A<button>B</button>C</button></form>", formButton{Line: 1, Label: "A"}, formButton{Line: 1, Label: "B"})
}

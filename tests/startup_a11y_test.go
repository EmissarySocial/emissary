package tests

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
)

// TestStartupChecklist_IsAccessible verifies that the first-run checklist reaches a keyboard and a screen reader (BUG-004246)
func TestStartupChecklist_IsAccessible(t *testing.T) {

	path := filepath.Join(emissaryTemplates, "admin-startup", "page.html")
	content, err := os.ReadFile(path) // #nosec G304 -- a fixed path inside this repository
	require.NoError(t, err)

	statusIcons := 0

	for tokenizer := html.NewTokenizer(bytes.NewReader(content)); ; {
		tokenType := tokenizer.Next()

		if tokenType == html.ErrorToken {
			require.ErrorIs(t, tokenizer.Err(), io.EOF)
			break
		}

		if tokenType != html.StartTagToken && tokenType != html.SelfClosingTagToken {
			continue
		}

		token := tokenizer.Token()
		attrs := attributeMap(token)

		switch token.Data {

		case "img":
			_, hasAlt := attrs["alt"]
			assert.True(t, hasAlt, "an <img> has no alt: %s", token.String())

		case "i":
			if strings.Contains(attrs["class"], "circle") {
				statusIcons++
				assert.Equal(t, "img", attrs["role"], "a status icon is not announced: %s", token.String())
				assert.NotEmpty(t, attrs["aria-label"], "a status icon has no spoken label: %s", token.String())
				continue
			}
			assert.Equal(t, "true", attrs["aria-hidden"], "a decorative icon is not hidden: %s", token.String())
		}

		// RULE: Anything that loads on a click is a button or a link
		if loadsOnClick(attrs) {
			assert.Contains(t, []string{"a", "button"}, token.Data, "a clickable <%s> cannot be reached by keyboard: %s", token.Data, token.String())
		}
	}

	assert.Equal(t, 2, statusIcons, "the page should label both the done and the not-done icon")
}

// loadsOnClick returns true when htmx loads on a click, its default trigger for any element but a form or input
func loadsOnClick(attrs map[string]string) bool {
	_, hasGet := attrs["hx-get"]
	_, hasTrigger := attrs["hx-trigger"]
	return hasGet && !hasTrigger
}

// attributeMap returns a token's attributes by name
func attributeMap(token html.Token) map[string]string {
	result := make(map[string]string, len(token.Attr))

	for _, attr := range token.Attr {
		result[attr.Key] = attr.Val
	}

	return result
}

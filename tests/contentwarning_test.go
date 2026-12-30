package tests

import (
	"strings"
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// TestContentWarning_Text checks the text the inbox shows in place of a sensitive post
func TestContentWarning_Text(t *testing.T) {

	// Each case is a post as another server sent it, and the warning it should show
	cases := []struct {
		name     string
		document mapof.Any
		expected string
	}{
		{"plain warning", mapof.Any{"summary": "Spoilers ahead", "sensitive": true}, "Spoilers ahead"},
		{"markup is removed", mapof.Any{"summary": "<p>Spoilers <b>ahead</b></p>", "sensitive": true}, "Spoilers ahead"},
		{"text is escaped", mapof.Any{"summary": `Fish & "chips"`, "sensitive": true}, "Fish &amp; &#34;chips&#34;"},
		{"no warning text", mapof.Any{"sensitive": true}, "Sensitive content"},
	}

	// Load the inbox with the same template functions the server uses
	inbox, err := loadGroup(t, templateGroups[0]).Templates.Load("user-inbox")
	require.NoError(t, err)

	// Render each post's warning the way the inbox does
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {

			var result strings.Builder
			err := inbox.HTMLTemplate.ExecuteTemplate(&result, "content-warning", streams.NewDocument(testCase.document))
			require.NoError(t, err)
			require.Equal(t, testCase.expected, strings.TrimSpace(result.String()))
		})
	}
}

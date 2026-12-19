package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestParseOAuthScopes verifies that every spelling of a scope string yields the same scopes
func TestParseOAuthScopes(t *testing.T) {

	check := func(value string, expected ...string) {
		t.Helper()
		t.Run(value, func(t *testing.T) {
			require.Equal(t, expected, ParseOAuthScopes(value))
		})
	}

	empty := []string{}

	check("", empty...)
	check(" ", empty...)
	check(" , ,, ", empty...)
	check("read", "read")
	check("read write", "read", "write")
	check("read  write", "read", "write")
	check(" read write ", "read", "write")
	check("read,write", "read", "write")
	check("read, write", "read", "write")
	check("read ,, write", "read", "write")
	check("read\twrite\nfollow", "read", "write", "follow")
	check("read write read", "read", "write")
	check("read:statuses write:statuses", "read:statuses", "write:statuses")
	check("Read read", "Read", "read")
}

// TestParseOAuthScopes_Fallback verifies that the fallback is used only when no scopes are named
func TestParseOAuthScopes_Fallback(t *testing.T) {

	require.Equal(t, []string{"read"}, ParseOAuthScopes("", "read"), "no scopes means the fallback")
	require.Equal(t, []string{"read"}, ParseOAuthScopes(" , ", "read"), "only separators means the fallback")
	require.Equal(t, []string{"read", "write"}, ParseOAuthScopes("", "read", "write"), "every fallback scope")
	require.Equal(t, []string{"write", "follow"}, ParseOAuthScopes("write,follow", "read"), "named scopes replace the fallback")
	require.Equal(t, []string{}, ParseOAuthScopes(""), "no fallback means no scopes")

	// The fallback is a copy, so editing the result leaves the caller's slice alone
	fallback := []string{"read", "write"}
	result := ParseOAuthScopes("", fallback...)
	result[0] = "changed"
	require.Equal(t, []string{"read", "write"}, fallback)

	// A client's scope list may be nil or empty when spread as the fallback
	var nilScopes []string
	require.Equal(t, []string{}, ParseOAuthScopes("", nilScopes...), "a nil fallback means no scopes")
	require.Equal(t, []string{}, ParseOAuthScopes("", []string{}...), "an empty fallback means no scopes")

	// The fallback is returned as given, without parsing
	require.Equal(t, []string{"read read", "read read"}, ParseOAuthScopes("", "read read", "read read"))
}

// FuzzParseOAuthScopes_Fallback confirms that the fallback is used only when the value names no scopes, and is always a copy
func FuzzParseOAuthScopes_Fallback(f *testing.F) {

	f.Add("", "read")
	f.Add(" , ", "read write")
	f.Add("write", "read")
	f.Add("read", "")

	f.Fuzz(func(t *testing.T, value, fallbackScope string) {

		parsed := ParseOAuthScopes(value)
		fallback := []string{fallbackScope}
		result := ParseOAuthScopes(value, fallback...)

		require.NotNil(t, result)

		// Named scopes always win
		if len(parsed) > 0 {
			require.Equal(t, parsed, result)
			return
		}

		// Otherwise the result is a copy of the fallback
		require.Equal(t, fallback, result)
		result[0] = fallbackScope + "x"
		require.Equal(t, []string{fallbackScope}, fallback)
	})
}

// FuzzParseOAuthScopes confirms that no input yields an empty scope, a repeat, or a scope holding a separator
func FuzzParseOAuthScopes(f *testing.F) {

	for _, seed := range []string{"", "read write", "read,,write", " \t\n", "read read", "a,b c\td"} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, value string) {

		scopes := ParseOAuthScopes(value)
		seen := map[string]bool{}

		for _, scope := range scopes {
			require.NotEmpty(t, scope)
			require.NotContains(t, scope, ",")
			require.Equal(t, []string{scope}, ParseOAuthScopes(scope))
			require.False(t, seen[scope])
			seen[scope] = true
		}

		// Parsing what was parsed changes nothing
		require.Equal(t, scopes, ParseOAuthScopes(joinScopes(scopes)))
	})
}

// joinScopes writes scopes the way a token response does
func joinScopes(scopes []string) string {

	result := ""

	for index, scope := range scopes {
		if index > 0 {
			result += " "
		}
		result += scope
	}

	return result
}

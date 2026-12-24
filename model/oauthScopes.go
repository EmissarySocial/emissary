package model

import (
	"slices"
	"strings"
)

// ParseOAuthScopes splits a scope string into its scopes.  It is the one parser for every scope string:
// scopes may be separated by spaces, commas, or any other whitespace, in any amount, and repeats are dropped.
// When the string names no scopes, it returns a copy of the optional fallback scopes.
func ParseOAuthScopes(value string, fallback ...string) []string {

	// Try to parse the value string
	// Mastodon clients send commas where RFC 6749 §3.3 asks for spaces
	fields := strings.Fields(strings.ReplaceAll(value, ",", " "))
	result := make([]string, 0, len(fields))

	// Remove duplicates
	for _, field := range fields {
		if !slices.Contains(result, field) {
			result = append(result, field)
		}
	}

	if len(result) > 0 {
		return result
	}

	// RULE: If we have a fallback, then copy it so a caller's edit never reaches the slice it came from
	if fallback != nil {
		return slices.Clone(fallback)
	}

	// Otherwise, you just get nothing
	return make([]string, 0)
}

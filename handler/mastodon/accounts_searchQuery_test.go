package mastodon

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestAccountSearchQuery trims spaces before the leading "@", so either order finds the account
func TestAccountSearchQuery(t *testing.T) {

	for q, want := range map[string]string{
		"ann":                 "ann",
		"@ann":                "ann",
		" @ann":               "ann",
		"@ann ":               "ann",
		"  @ann@example.com ": "ann@example.com",
		"   ":                 "",
		" @ ":                 "",
	} {
		require.Equal(t, want, accountSearchQuery(q), "query %q", q)
	}
}

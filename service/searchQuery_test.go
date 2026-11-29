package service

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestSearchQuery_HasSearchValues covers which query strings describe a search, and that the
// answer always matches the one LoadOrCreate acts on.
func TestSearchQuery_HasSearchValues(t *testing.T) {

	tests := []struct {
		name  string
		query string
		want  bool
	}{
		{"empty", "", false},
		{"tracking parameter only", "utm_source=newsletter", false},
		{"empty q", "q=", false},
		{"empty types", "types=", false},
		{"location only", "location=1,2,3,4", false},
		{"q", "q=jazz", true},
		{"types", "types=Album", true},
		{"tags", "tags=punk", true},
		{"q with tracking parameter", "q=jazz&utm_source=newsletter", true},
	}

	searchQueryService := NewSearchQuery()

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {

			queryValues, err := url.ParseQuery(test.query)
			require.Nil(t, err)

			require.Equal(t, test.want, searchQueryService.HasSearchValues(queryValues))

			// The predicate and the parser LoadOrCreate uses can never disagree
			_, isPopulated := searchQueryService.parseQueryValues(queryValues)
			require.Equal(t, isPopulated, searchQueryService.HasSearchValues(queryValues))
		})
	}
}

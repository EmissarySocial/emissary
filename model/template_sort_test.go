package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestTemplate_IsChildSortDescending confirms that the child sort direction is read without regard to case (BUG-233)
func TestTemplate_IsChildSortDescending(t *testing.T) {

	tests := map[string]bool{
		"DESC": true,
		"desc": true,
		"Desc": true,
		"ASC":  false,
		"asc":  false,
		"":     false,
	}

	for direction, expected := range tests {
		template := NewTemplate("test-sort", nil)
		template.ChildSortDirection = direction
		require.Equal(t, expected, template.IsChildSortDescending(), "direction %q", direction)
	}
}

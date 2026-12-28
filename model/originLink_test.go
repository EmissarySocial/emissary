package model

import (
	"testing"

	"github.com/benpate/rosetta/schema"
	"github.com/stretchr/testify/require"
)

// TestOriginLink verifies that every OriginLink property round-trips through the schema
func TestOriginLink(t *testing.T) {

	origin := NewOriginLink()

	s := schema.New(OriginLinkSchema())

	table := []tableTestItem{
		{"type", "PRIMARY", nil},
		{"followingId", "123412341234123412341234", nil},
		{"label", "TEST-LABEL", nil},
		{"url", "https://test.url", nil},
		{"iconUrl", "https://test.image.url", nil},
	}

	tableTest_Schema(t, &s, &origin, table)
}

// TestOriginLink_LabelKeepsAngleBrackets confirms that a feed title with a bare `>` is stored and validates as written
func TestOriginLink_LabelKeepsAngleBrackets(t *testing.T) {

	s := schema.New(OriginLinkSchema())
	origin := NewOriginLink()

	require.NoError(t, s.Set(&origin, "label", "NYT > Top Stories"))
	require.Equal(t, "NYT > Top Stories", origin.Label)
	require.NoError(t, s.Validate(&origin))
}

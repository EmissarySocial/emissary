package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
)

// TestSearchTag_NormalizeTags_Duplicates returns each tag once, and leaves the caller's slice in its order
func TestSearchTag_NormalizeTags_Duplicates(t *testing.T) {

	database := newDomainTestDatabase(t)
	session := newOAuthClientSession(t, database)
	service := &SearchTag{}

	// "Gardening" is stored under its canonical name
	stored := model.NewSearchTag()
	stored.Name = "Gardening"
	stored.Value = model.ToToken("Gardening")
	stored.StateID = model.SearchTagStateAllowed
	require.NoError(t, service.collection(session).Save(&stored, "test"))

	input := []string{"dogs", "Cats", "gardening", "cats", "GARDENING"}
	names, values, err := service.NormalizeTags(session, input...)
	require.NoError(t, err)

	require.Equal(t, []string{"Cats", "Gardening", "dogs"}, []string(names))
	require.Equal(t, []string{model.ToToken("Cats"), model.ToToken("dogs"), model.ToToken("Gardening")}, []string(values), "values are sorted")

	// The caller's own slice keeps its order
	require.Equal(t, []string{"dogs", "Cats", "gardening", "cats", "GARDENING"}, input)
}

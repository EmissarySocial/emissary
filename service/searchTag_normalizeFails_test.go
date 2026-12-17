package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
)

// TestSearchTag_NormalizeTags_LookupFails keeps the names as written when the tags cannot be looked up
func TestSearchTag_NormalizeTags_LookupFails(t *testing.T) {

	service := &SearchTag{}

	names, values, err := service.NormalizeTags(unreadableSession{}, "Gardening", "Cooking")
	require.Error(t, err)
	require.Equal(t, []string{"Cooking", "Gardening"}, []string(names))
	require.Equal(t, []string{model.ToToken("Cooking"), model.ToToken("Gardening")}, []string(values))
}

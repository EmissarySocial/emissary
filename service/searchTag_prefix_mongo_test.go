package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
)

// TestSearchTag_QueryAllowedByPrefix finds tags by prefix, and none for a prefix of only punctuation, against a real MongoDB
func TestSearchTag_QueryAllowedByPrefix(t *testing.T) {

	database := newDomainTestDatabase(t)
	session := newOAuthClientSession(t, database)
	service := &SearchTag{}

	for _, value := range []string{"gardening", "garlic", "painting"} {
		tag := model.NewSearchTag()
		tag.Name = value
		tag.Value = value
		tag.StateID = model.SearchTagStateAllowed
		require.NoError(t, service.collection(session).Save(&tag, "test"))
	}

	for prefix, want := range map[string]int{"gar": 2, "#gar": 2, "p": 1, "!!!": 0, "#": 0, "...": 0} {
		tags, err := service.QueryAllowedByPrefix(session, prefix, 10)
		require.NoError(t, err)
		require.Len(t, tags, want, "prefix %q", prefix)
	}
}

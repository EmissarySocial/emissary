package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
)

// TestSearchTag_QueryByValue_NoValues finds no tags for an empty list of values, against a real MongoDB
func TestSearchTag_QueryByValue_NoValues(t *testing.T) {

	database := newDomainTestDatabase(t)
	session := newOAuthClientSession(t, database)
	service := &SearchTag{}

	for name, values := range map[string][]string{"Nil": nil, "Empty": {}} {
		t.Run(name, func(t *testing.T) {
			tags, err := service.QueryByValue(session, values)
			require.NoError(t, err)
			require.Empty(t, tags)
		})
	}
}

// TestSearchTag_ListGroups lists the groups of live tags only, against a real MongoDB
func TestSearchTag_ListGroups(t *testing.T) {

	database := newDomainTestDatabase(t)
	session := newOAuthClientSession(t, database)
	service := &SearchTag{}

	save := func(value string, group string, deleted bool) {
		tag := model.NewSearchTag()
		tag.Name = value
		tag.Value = value
		tag.Group = group
		if deleted {
			tag.DeleteDate = 1
		}
		require.NoError(t, service.collection(session).Save(&tag, "test"))
	}

	save("painting", "Art", false)
	save("sculpture", "Art", false)
	save("disco", "Retired", true) // Deleted: its group is not offered
	save("misc", "", false)        // No group: not offered

	groups := []string{}
	for _, group := range service.ListGroups(session) {
		groups = append(groups, group.Value)
	}

	require.Equal(t, []string{"Art"}, groups)
}

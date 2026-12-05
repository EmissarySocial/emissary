package mastodon

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/toot"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
)

// TestGetTrends_AlwaysEmpty confirms the endpoints that never have data answer with empty lists
func TestGetTrends_AlwaysEmpty(t *testing.T) {

	// None of these paths reads the server factory, so nil is enough
	auth := model.Authorization{}

	t.Run("trending statuses", func(t *testing.T) {
		statuses, pageInfo, err := GetTrends_Statuses(nil)(auth, txn.GetTrends_Statuses{Limit: 40})
		require.NoError(t, err)
		require.Equal(t, []object.Status{}, statuses)
		require.Equal(t, toot.PageInfo{}, pageInfo)
	})

	t.Run("trending links", func(t *testing.T) {
		links, pageInfo, err := GetTrends_Links(nil)(auth, txn.GetTrends_Links{Limit: 40})
		require.NoError(t, err)
		require.Equal(t, []object.PreviewCard{}, links)
		require.Equal(t, toot.PageInfo{}, pageInfo)
	})

	t.Run("a later page of trending tags, before the domain is even looked up", func(t *testing.T) {
		tags, pageInfo, err := GetTrends(nil)(auth, txn.GetTrends{Host: "unknown.example", Offset: 1})
		require.NoError(t, err)
		require.Equal(t, []object.Tag{}, tags)
		require.Equal(t, toot.PageInfo{}, pageInfo)
	})
}

// TestGetTrends lists the featured tags as the first, and only, page of trends
func TestGetTrends(t *testing.T) {

	site := m1NewSite(t)
	session := site.session(t)

	t.Run("a server with no featured tags has no trends", func(t *testing.T) {
		tags, pageInfo, err := GetTrends(site.server)(model.Authorization{}, txn.GetTrends{Host: site.host})
		require.NoError(t, err)
		require.Equal(t, []object.Tag{}, tags)
		require.Equal(t, toot.PageInfo{}, pageInfo)
	})

	// Twenty-five featured tags in rank order, one with no value, and one that is not featured
	for index := range 25 {
		tag := model.NewSearchTag()
		tag.Name = "Tag " + string(rune('A'+index))
		tag.Value = "tag" + string(rune('a'+index))
		tag.Rank = index
		tag.StateID = model.SearchTagStateFeatured
		m1Save(t, session, "SearchTag", &tag)
	}

	blank := model.NewSearchTag()
	blank.Name = "No value"
	blank.Rank = -1
	blank.StateID = model.SearchTagStateFeatured
	m1Save(t, session, "SearchTag", &blank)

	waiting := model.NewSearchTag()
	waiting.Name = "Waiting"
	waiting.Value = "waiting"
	waiting.Rank = -2
	m1Save(t, session, "SearchTag", &waiting)

	names := func(tags []object.Tag) []string {
		result := make([]string, len(tags))
		for index, tag := range tags {
			result[index] = tag.Name
		}
		return result
	}

	t.Run("the default is ten tags, and the one with no value takes a place without being listed", func(t *testing.T) {
		tags, pageInfo, err := GetTrends(site.server)(model.Authorization{}, txn.GetTrends{Host: site.host})
		require.NoError(t, err)
		require.Equal(t, []string{"taga", "tagb", "tagc", "tagd", "tage", "tagf", "tagg", "tagh", "tagi"}, names(tags))
		require.Equal(t, "http://"+site.host+"/tags/taga", tags[0].URL)
		require.Equal(t, toot.PageInfo{}, pageInfo)
	})

	t.Run("the limit is honoured up to twenty", func(t *testing.T) {
		tags, _, err := GetTrends(site.server)(model.Authorization{}, txn.GetTrends{Host: site.host, Limit: 3})
		require.NoError(t, err)
		require.Equal(t, []string{"taga", "tagb"}, names(tags))

		tags, _, err = GetTrends(site.server)(model.Authorization{}, txn.GetTrends{Host: site.host, Limit: 500})
		require.NoError(t, err)
		require.Len(t, tags, 19)

		tags, _, err = GetTrends(site.server)(model.Authorization{}, txn.GetTrends{Host: site.host, Limit: -3})
		require.NoError(t, err)
		require.Len(t, tags, 9, "a negative limit means the default")
	})

	t.Run("a negative offset is treated as the first page", func(t *testing.T) {
		tags, _, err := GetTrends(site.server)(model.Authorization{}, txn.GetTrends{Host: site.host, Offset: -1, Limit: 1})
		require.NoError(t, err)
		require.Empty(t, tags, "the one row read is the tag with no value")
	})

	t.Run("an unknown host is refused", func(t *testing.T) {
		tags, _, err := GetTrends(site.server)(model.Authorization{}, txn.GetTrends{Host: "unknown.example"})
		m1RequireFailure(t, err, "Unrecognized Domain")
		require.Nil(t, tags)
	})

	t.Run("a closed database fails the listing", func(t *testing.T) {
		closed := m1ClosedSite(t)
		tags, _, err := GetTrends(closed.server)(model.Authorization{}, txn.GetTrends{Host: closed.host})
		m1RequireFailure(t, err, "Listing trending tags")
		require.Nil(t, tags)
	})
}

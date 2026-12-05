package mastodon

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/toot"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestFeaturedTag_Details confirms a profile hashtag carries the ID, name, link and counts clients need
func TestFeaturedTag_Details(t *testing.T) {

	user := model.User{ProfileURL: "https://example.com/@alice", TagURL: "/search?q="}

	tag := featuredTag(&user, "Gardening", 3, 1789000000)

	require.Equal(t, "Gardening", tag.ID)
	require.Equal(t, "Gardening", tag.Name)
	require.Equal(t, "https://example.com/search?q=%23Gardening", tag.URL)
	require.Equal(t, "3", tag.StatusesCount)
	require.Equal(t, "2026-09-10", tag.LastStatusAt)
}

// TestFeaturedTag_NoTagLinks confirms the profile stands in for the link when the template has none
func TestFeaturedTag_NoTagLinks(t *testing.T) {

	user := model.User{ProfileURL: "https://example.com/@alice"}

	tag := featuredTag(&user, "Gardening", 0, 0)

	require.Equal(t, "https://example.com/@alice", tag.URL)
	require.Equal(t, "0", tag.StatusesCount)
	require.Empty(t, tag.LastStatusAt)
}

// TestFeaturedTag_JSON confirms the count is sent as a string and an unknown date is left out, as Mastodon does
func TestFeaturedTag_JSON(t *testing.T) {

	user := model.User{ProfileURL: "https://example.com/@alice"}

	result, err := json.Marshal(featuredTag(&user, "Gardening", 0, 0))

	require.NoError(t, err)
	require.JSONEq(t, `{"id":"Gardening","name":"Gardening","url":"https://example.com/@alice","statuses_count":"0"}`, string(result))
}

// TestFeaturedTags_NeverSupported confirms the endpoints that have nothing behind them, which need no server
func TestFeaturedTags_NeverSupported(t *testing.T) {

	auth := model.Authorization{}

	tag, err := PostFeaturedTag(nil)(auth, txn.PostFeaturedTag{Name: "Gardening"})
	require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
	require.Equal(t, "handler.mastodon.PostFeaturedTag", derp.Location(err))
	require.Equal(t, object.FeaturedTag{}, tag)

	_, err = DeleteFeaturedTag(nil)(auth, txn.DeleteFeaturedTag{ID: "Gardening"})
	require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))
	require.Equal(t, "Featured tag not found", derp.Message(err))

	suggestions, err := GetFeaturedTags_Suggestions(nil)(auth, txn.GetFeaturedTags_Suggestions{})
	require.NoError(t, err)
	require.Equal(t, []object.FeaturedTag{}, suggestions)
}

// TestFeaturedTag_OddInputs confirms the tag is built from whatever name and dates it is given
func TestFeaturedTag_OddInputs(t *testing.T) {

	user := model.User{ProfileURL: "https://example.com/@alice", TagURL: "https://tags.example/?t="}

	tag := featuredTag(&user, "café au lait", -5, -1)
	require.Equal(t, "café au lait", tag.ID)
	require.Equal(t, "https://tags.example/?t=%23caf%C3%A9+au+lait", tag.URL, "an absolute TagURL is used as-is")
	require.Equal(t, "-5", tag.StatusesCount, "a negative count is written as given")
	require.Empty(t, tag.LastStatusAt, "a date before 1970 counts as none")

	// A User with no profile address and no tag links has nothing to link to
	blank := featuredTag(&model.User{}, "", 0, 1)
	require.Equal(t, object.FeaturedTag{StatusesCount: "0", LastStatusAt: "1970-01-01"}, blank)
}

// TestFeaturedTags lists a User's profile hashtags, with the posts the caller may see
func TestFeaturedTags(t *testing.T) {

	site := m1NewSite(t)
	session := site.session(t)
	alice := site.user(t, "alice")
	bob := site.user(t, "bob")

	alice.Hashtags = []string{"#Gardening", "Unused", "", "#", "gardening"}
	m1Save(t, session, "User", &alice)

	site.post(t, alice, "Planting #Gardening today", "")
	site.post(t, alice, "More #gardening tomorrow", "")
	site.post(t, bob, "Bob likes #Gardening too", "")

	today := time.Now().UTC().Format("2006-01-02")

	t.Run("each usable hashtag is listed in profile order, counting every spelling", func(t *testing.T) {
		tags, err := GetFeaturedTags(site.server)(m1Auth(alice), txn.GetFeaturedTags{Host: site.host})
		require.NoError(t, err)
		require.Len(t, tags, 3, "the blank names are skipped")

		require.Equal(t, "Gardening", tags[0].ID)
		require.Equal(t, "Gardening", tags[0].Name)
		require.Equal(t, "2", tags[0].StatusesCount, "only alice's own posts, in either letter case")
		require.Equal(t, today, tags[0].LastStatusAt)
		require.NotEmpty(t, tags[0].URL)

		require.Equal(t, "Unused", tags[1].Name)
		require.Equal(t, "0", tags[1].StatusesCount)
		require.Empty(t, tags[1].LastStatusAt)

		require.Equal(t, "gardening", tags[2].Name, "a repeat in another letter case is listed again")
		require.Equal(t, "1", tags[2].StatusesCount, "and a lower-case name counts only the lower-case spelling")
	})

	t.Run("another account's tags are read by its ID, profile address, or not at all", func(t *testing.T) {
		tags, pageInfo, err := GetAccount_FeaturedTags(site.server)(m1Auth(bob), txn.GetAccount_FeaturedTags{Host: site.host, ID: alice.UserID.Hex()})
		require.NoError(t, err)
		require.Equal(t, toot.PageInfo{}, pageInfo)
		require.Len(t, tags, 3)
		require.Equal(t, "2", tags[0].StatusesCount, "a stranger sees the same public posts")

		tags, _, err = GetAccount_FeaturedTags(site.server)(model.Authorization{}, txn.GetAccount_FeaturedTags{Host: site.host, ID: alice.ProfileURL})
		require.NoError(t, err)
		require.Len(t, tags, 3)

		for _, id := range []string{"", "not-an-id", primitive.NewObjectID().Hex(), model.EncodeRemoteAccountID("https://remote.example/users/x"), "https://remote.example/users/x"} {
			tags, _, err = GetAccount_FeaturedTags(site.server)(m1Auth(bob), txn.GetAccount_FeaturedTags{Host: site.host, ID: id})
			require.NoError(t, err, id)
			require.Equal(t, []object.FeaturedTag{}, tags, "an account that is not a local User has no tags")
		}
	})

	t.Run("a User with no hashtags has an empty list", func(t *testing.T) {
		tags, err := GetFeaturedTags(site.server)(m1Auth(bob), txn.GetFeaturedTags{Host: site.host})
		require.NoError(t, err)
		require.Equal(t, []object.FeaturedTag{}, tags)
	})

	t.Run("a failed count is reported and leaves the count at zero", func(t *testing.T) {
		tags := featuredTags(site.factory, site.deadSession(t), m1Auth(alice), &alice)
		require.Len(t, tags, 3)
		require.Equal(t, "0", tags[0].StatusesCount)
		require.Empty(t, tags[0].LastStatusAt)
	})

	t.Run("an anonymous or unknown caller is not a User", func(t *testing.T) {
		for _, auth := range []model.Authorization{{}, {UserID: primitive.NewObjectID()}} {
			tags, err := GetFeaturedTags(site.server)(auth, txn.GetFeaturedTags{Host: site.host})
			m1RequireFailure(t, err, "Loading user")
			require.True(t, derp.IsNotFound(err))
			require.Nil(t, tags)
		}
	})

	t.Run("an unknown host is refused", func(t *testing.T) {
		_, err := GetFeaturedTags(site.server)(m1Auth(alice), txn.GetFeaturedTags{Host: "unknown.example"})
		m1RequireFailure(t, err, "Unrecognized Domain")

		_, _, err = GetAccount_FeaturedTags(site.server)(m1Auth(alice), txn.GetAccount_FeaturedTags{Host: "unknown.example", ID: alice.UserID.Hex()})
		m1RequireFailure(t, err, "Unrecognized Domain")
	})

	t.Run("a closed database fails the User load, and reads as no tags for an account", func(t *testing.T) {
		closed := m1ClosedSite(t)

		_, err := GetFeaturedTags(closed.server)(m1Auth(alice), txn.GetFeaturedTags{Host: closed.host})
		m1RequireFailure(t, err, "Loading user")
		require.False(t, derp.IsNotFound(err))

		// This looks wrong: a database failure is answered as an account with no featured tags
		tags, _, err := GetAccount_FeaturedTags(closed.server)(m1Auth(alice), txn.GetAccount_FeaturedTags{Host: closed.host, ID: alice.UserID.Hex()})
		require.NoError(t, err)
		require.Equal(t, []object.FeaturedTag{}, tags)
	})
}

// FuzzFeaturedTag confirms any name and numbers build a tag that always has its count
func FuzzFeaturedTag(f *testing.F) {

	f.Add("Gardening", "https://example.com/@alice", "/search?q=", int64(3), int64(1789000000))
	f.Add("", "", "", int64(0), int64(0))
	f.Add("\xff", "http://[::1", "relative", int64(-1), int64(-1))
	f.Add("a b", "https://example.com", "https://tags.example/", int64(1<<62), int64(1<<40))

	f.Fuzz(func(t *testing.T, name string, profileURL string, tagURL string, count int64, newest int64) {

		// Dates past the year 9999 cannot be formatted meaningfully, and no Stream has one
		if newest > 253402300799 {
			t.Skip()
		}

		tag := featuredTag(&model.User{ProfileURL: profileURL, TagURL: tagURL}, name, count, newest)

		require.Equal(t, name, tag.ID)
		require.Equal(t, name, tag.Name)
		require.Equal(t, strconv.FormatInt(count, 10), tag.StatusesCount)
		require.Equal(t, newest > 0, tag.LastStatusAt != "")

		if profileURL != "" {
			require.NotEmpty(t, tag.URL, "the profile stands in when there are no tag links")
		}
	})
}

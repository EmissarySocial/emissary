package mastodon

import (
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/toot"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// m0Response inserts one of a User's responses to a post, a few milliseconds after the last
func (site *m0Site) m0Response(t *testing.T, userID primitive.ObjectID, responseType string, postURL string) model.Response {

	t.Helper()

	time.Sleep(3 * time.Millisecond)

	response := model.NewResponse()
	response.UserID = userID
	response.Actor = site.factory.Host() + "/@" + userID.Hex()
	response.Object = postURL
	response.Type = responseType

	site.insert(t, "Response", &response)
	return response
}

// TestGetFavourites runs the favourites list against one site
func TestGetFavourites(t *testing.T) {

	site := m0NewSite(t)
	broken := m0BrokenSite(t)
	handler := GetFavourites(site.server)

	_, alice := site.user(t, "alice")
	_, bob := site.user(t, "bob")

	t.Run("a host this server does not serve", func(t *testing.T) {
		statuses, pageInfo, err := handler(alice, txn.GetFavourites{Host: m0UnknownHost})
		m0RequireMisdirected(t, err)
		require.Nil(t, statuses)
		require.Equal(t, toot.PageInfo{}, pageInfo)
	})

	t.Run("a failing database", func(t *testing.T) {
		statuses, _, err := GetFavourites(broken.server)(alice, txn.GetFavourites{Host: broken.host})
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
		require.Equal(t, "Querying favourites", derp.Message(err))
		require.Nil(t, statuses)
	})

	t.Run("nothing liked yet", func(t *testing.T) {
		statuses, pageInfo, err := handler(alice, txn.GetFavourites{Host: site.host})
		require.NoError(t, err)
		require.Empty(t, statuses)
		require.Equal(t, toot.PageInfo{}, pageInfo)
	})

	// Alice likes four posts, oldest first. The third is no longer in her feed, and its server no longer has it.
	ada := site.actor(t, "ada")

	items := make([]model.NewsItem, 4)
	likes := make([]model.Response, 4)

	for index := range items {
		note := "https://other.test/notes/liked" + strconv.Itoa(index)

		if index != 2 {
			site.note(t, "liked"+strconv.Itoa(index), ada, "<p>liked "+strconv.Itoa(index)+"</p>", nil)
			items[index] = site.newsItem(t, alice.UserID, note, ada, int64(100+index), nil)
		}

		likes[index] = site.m0Response(t, alice.UserID, vocab.ActivityTypeLike, note)
	}

	// Responses that are not Alice's likes
	site.m0Response(t, alice.UserID, vocab.ActivityTypeAnnounce, "https://other.test/notes/liked0")
	site.m0Response(t, alice.UserID, vocab.ActivityTypeDislike, "https://other.test/notes/liked1")
	site.m0Response(t, bob.UserID, vocab.ActivityTypeLike, "https://other.test/notes/liked0")

	// date returns one like's create date, as a cursor
	date := func(index int) string {
		return strconv.FormatInt(likes[index].CreateDate, 10)
	}

	// check asks for one page of Alice's favourites, and confirms the items and cursors that come back
	check := func(name string, transaction txn.GetFavourites, wantPage toot.PageInfo, want ...int) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			transaction.Host = site.host
			statuses, pageInfo, err := handler(alice, transaction)
			require.NoError(t, err)

			wantIDs := make([]string, len(want))
			for index, item := range want {
				wantIDs[index] = items[item].NewsItemID.Hex()
			}

			require.Equal(t, wantIDs, m0StatusIDs(statuses))
			require.Equal(t, wantPage, pageInfo)
		})
	}

	check("every like, newest first, without the post that is gone", txn.GetFavourites{}, toot.PageInfo{MinID: date(3)}, 3, 1, 0)
	check("a full page offers the next one", txn.GetFavourites{Limit: 4}, toot.PageInfo{MinID: date(3), MaxID: date(0)}, 3, 1, 0)
	check("a page counts the like whose post is gone", txn.GetFavourites{Limit: 2}, toot.PageInfo{MinID: date(3), MaxID: date(2)}, 3)
	check("a negative limit means twenty", txn.GetFavourites{Limit: -5}, toot.PageInfo{MinID: date(3)}, 3, 1, 0)
	check("older than a cursor", txn.GetFavourites{MaxID: date(2)}, toot.PageInfo{MinID: date(1)}, 1, 0)
	check("a page made only of a like whose post is gone", txn.GetFavourites{MaxID: date(3), Limit: 1}, toot.PageInfo{MinID: date(2), MaxID: date(2)})
	check("a cursor that is not a number is ignored", txn.GetFavourites{MaxID: "garbage"}, toot.PageInfo{MinID: date(3)}, 3, 1, 0)
	check("a cursor that is a post ID is ignored", txn.GetFavourites{MaxID: items[1].NewsItemID.Hex()}, toot.PageInfo{MinID: date(3)}, 3, 1, 0)
	check("a cursor too large for a number is ignored", txn.GetFavourites{MaxID: "99999999999999999999"}, toot.PageInfo{MinID: date(3)}, 3, 1, 0)
	check("a cursor before every like", txn.GetFavourites{MaxID: "1"}, toot.PageInfo{})
	check("a negative cursor", txn.GetFavourites{MaxID: "-1"}, toot.PageInfo{})
	check("the newer-than cursors are not read", txn.GetFavourites{MinID: date(3), SinceID: date(3)}, toot.PageInfo{MinID: date(3)}, 3, 1, 0)

	t.Run("each favourite is the post itself", func(t *testing.T) {
		statuses, _, err := handler(alice, txn.GetFavourites{Host: site.host, Limit: 1})
		require.NoError(t, err)
		require.Len(t, statuses, 1)
		require.Equal(t, "https://other.test/notes/liked3", statuses[0].URI)
		require.Equal(t, "<p>liked 3</p>", statuses[0].Content)
		require.Equal(t, model.EncodeRemoteAccountID(ada), statuses[0].Account.ID)
		require.Nil(t, statuses[0].Reblog)

		// The flag is read from the NewsItem's own record of the like, which these fixtures leave empty
		require.False(t, statuses[0].Favourited)
	})

	t.Run("another User sees only their own likes", func(t *testing.T) {

		// Bob's like is for a post that was never in his feed
		statuses, pageInfo, err := handler(bob, txn.GetFavourites{Host: site.host})
		require.NoError(t, err)
		require.Len(t, statuses, 1)
		require.Equal(t, "https://other.test/notes/liked0", statuses[0].URI)
		require.NotEmpty(t, pageInfo.MinID)
		require.Equal(t, "", pageInfo.MaxID)
	})

	t.Run("an anonymous caller has no favourites", func(t *testing.T) {
		statuses, pageInfo, err := handler(model.Authorization{}, txn.GetFavourites{Host: site.host})
		require.NoError(t, err)
		require.Empty(t, statuses)
		require.Equal(t, toot.PageInfo{}, pageInfo)
	})
}

// TestGetFavourites_PurgedFromFeed confirms that a like outlives its NewsItem, which the daily purge removes
func TestGetFavourites_PurgedFromFeed(t *testing.T) {

	site := m0NewSite(t)
	_, alice := site.user(t, "alice")
	ada := site.actor(t, "ada")

	// Alice likes three posts from her feed, oldest first
	urls := make([]string, 3)
	items := make([]model.NewsItem, 3)

	for index := range urls {
		name := "kept" + strconv.Itoa(index)
		urls[index] = site.note(t, name, ada, "<p>"+name+"</p>", nil)
		items[index] = site.newsItem(t, alice.UserID, urls[index], ada, int64(100+index), nil)
		site.m0Response(t, alice.UserID, vocab.ActivityTypeLike, urls[index])
	}

	// The purge removes the middle one, as if it were the only one old enough
	require.NoError(t, site.session(t).Collection("NewsFeed").HardDelete(exp.Equal("_id", items[1].NewsItemID)))

	statuses, _, err := GetFavourites(site.server)(alice, txn.GetFavourites{Host: site.host})
	require.NoError(t, err)
	require.Len(t, statuses, 3)

	// Every post is there, in the order it was liked
	require.Equal(t, urls[2], statuses[0].URI)
	require.Equal(t, urls[1], statuses[1].URI)
	require.Equal(t, urls[0], statuses[2].URI)

	// The purged post is complete, and shows the like
	require.Equal(t, "<p>kept1</p>", statuses[1].Content)
	require.Equal(t, model.EncodeRemoteAccountID(ada), statuses[1].Account.ID)
	require.True(t, statuses[1].Favourited)

	// A post still in the feed keeps the ID that apps already hold
	require.Equal(t, items[2].NewsItemID.Hex(), statuses[0].ID)
}

package service

import (
	"math"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/realtime"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/hannibal/vocab"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// These tests pin the NewsFeed service against a throwaway database in the local replica set,
// and skip without one.  They mirror newsfeed_.go.

// svcbNewsFeedTest is a NewsFeed service wired to a Folder service, and one User's stored Folder
type svcbNewsFeedTest struct {
	service  *NewsFeed
	session  data.Session
	tasks    *postcommit.Tasks
	userID   primitive.ObjectID
	folderID primitive.ObjectID
}

// svcbNewNewsFeedTest returns a NewsFeed service on a new database that contains one Folder for one User
func svcbNewNewsFeedTest(t *testing.T) svcbNewsFeedTest {

	t.Helper()

	_, session, tasks := svcbNewSession(t)

	newsFeedService := NewNewsFeed()
	folderService := NewFolder()
	newsFeedService.folderService = &folderService
	newsFeedService.host = "https://example.com"
	folderService.newsFeedService = &newsFeedService

	test := svcbNewsFeedTest{
		service: &newsFeedService,
		session: session,
		tasks:   tasks,
		userID:  primitive.NewObjectID(),
	}

	test.folderID = test.newFolder(t, test.userID)
	return test
}

// newFolder stores a Folder for the User, and returns its ID
func (test svcbNewsFeedTest) newFolder(t *testing.T, userID primitive.ObjectID) primitive.ObjectID {

	t.Helper()

	folder := model.NewFolder()
	folder.UserID = userID
	require.NoError(t, test.session.Collection("Folder").Save(&folder, "test"))

	return folder.FolderID
}

// unreadCount returns the unread count stored on a Folder
func (test svcbNewsFeedTest) unreadCount(t *testing.T, folderID primitive.ObjectID) int {

	t.Helper()

	folder := model.NewFolder()
	require.NoError(t, test.session.Collection("Folder").Load(exp.Equal("_id", folderID), &folder))

	return folder.UnreadCount
}

// newItem returns an unsaved, unread NewsItem in this test's Folder
func (test svcbNewsFeedTest) newItem(url string, publishDate int64) model.NewsItem {

	newsItem := model.NewNewsItem()
	newsItem.UserID = test.userID
	newsItem.FolderID = test.folderID
	newsItem.URL = url
	newsItem.PublishDate = publishDate

	return newsItem
}

// saveItem saves and returns an unread NewsItem in this test's Folder
func (test svcbNewsFeedTest) saveItem(t *testing.T, url string, publishDate int64) model.NewsItem {

	t.Helper()

	newsItem := test.newItem(url, publishDate)
	require.NoError(t, test.service.Save(test.session, &newsItem, "test"))

	return newsItem
}

// reload returns the stored copy of a NewsItem, deleted or not
func (test svcbNewsFeedTest) reload(t *testing.T, newsItemID primitive.ObjectID) model.NewsItem {

	t.Helper()

	result := model.NewNewsItem()
	require.NoError(t, test.session.Collection("NewsFeed").Load(exp.Equal("_id", newsItemID), &result))

	return result
}

// svcbItemURLs returns the URLs of a list of NewsItems, in order
func svcbItemURLs(newsItems []model.NewsItem) []string {

	result := make([]string, 0, len(newsItems))

	for _, newsItem := range newsItems {
		result = append(result, newsItem.URL)
	}

	return result
}

/******************************************
 * Lifecycle Methods
 ******************************************/

// TestNewsFeed_Lifecycle pins what the constructor, Refresh, Close, and New each do
func TestNewsFeed_Lifecycle(t *testing.T) {

	service := NewNewsFeed()
	require.NotNil(t, service.mutex)
	require.Zero(t, service.counter)

	factory := &Factory{serverFactory: &lifecycleServerFactory{}}
	factory.config.Hostname = "example.com"

	service.Refresh(factory)
	require.Same(t, factory.ImportItem(), service.importItemService)
	require.Same(t, factory.Folder(), service.folderService)
	require.Same(t, factory.Rule(), service.ruleService)
	require.Nil(t, service.queue)
	require.Equal(t, "https://example.com", service.host)

	service.Close()
	require.Equal(t, "https://example.com", service.host)

	// New returns an unread item with an ID of its own
	first := service.New()
	second := service.New()
	require.NotEqual(t, first.NewsItemID, second.NewsItemID)
	require.Equal(t, model.NewsItemStateUnread, first.StateID)
	require.Equal(t, int64(math.MaxInt64), first.ReadDate)
	require.NotNil(t, first.Response)
}

/******************************************
 * Common Data Methods
 ******************************************/

// TestNewsFeed_Save pins what a save writes, counts, and announces
func TestNewsFeed_Save(t *testing.T) {

	test := svcbNewNewsFeedTest(t)

	t.Run("a new item is stored, ranked, counted, and announced", func(t *testing.T) {

		newsItem := test.newItem("https://example.org/notes/1", 1700000000)
		require.NoError(t, test.service.Save(test.session, &newsItem, "test"))

		stored := test.reload(t, newsItem.NewsItemID)
		require.Equal(t, "https://example.org/notes/1", stored.URL)
		require.Equal(t, test.userID, stored.UserID)
		require.Equal(t, model.NewsItemStateUnread, stored.StateID)
		require.Equal(t, int64(1700000000), stored.Rank/1000)
		require.Equal(t, 1, test.unreadCount(t, test.folderID))

		queued := test.tasks.Drain()
		require.Len(t, queued, 1)
		require.Equal(t, "PublishRealtimeMessage", queued[0].Name)
		require.Equal(t, mapof.Any{
			"hostname": "example.com",
			"objectId": test.userID.Hex(),
			"recordId": newsItem.NewsItemID.Hex(),
			"topic":    realtime.TopicNewsItem,
		}, queued[0].Arguments)
	})

	t.Run("a second save keeps the rank and announces nothing", func(t *testing.T) {

		newsItem := test.saveItem(t, "https://example.org/notes/2", 1700000001)
		test.tasks.Reset()
		rank := newsItem.Rank

		newsItem.PublishDate = 42
		require.NoError(t, test.service.Save(test.session, &newsItem, "again"))

		require.Equal(t, rank, test.reload(t, newsItem.NewsItemID).Rank)
		require.Empty(t, test.tasks.Drain())
	})

	// checkErr confirms that Save refuses the item, and stores nothing
	checkErr := func(name string, mutate func(*model.NewsItem)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			newsItem := test.newItem("https://example.org/notes/refused", 1)
			mutate(&newsItem)
			require.Error(t, test.service.Save(test.session, &newsItem, "test"))
			require.Zero(t, newsItem.Rank, "a refused item is never ranked")

			count, err := test.service.Count(test.session, exp.Equal("_id", newsItem.NewsItemID))
			require.NoError(t, err)
			require.Zero(t, count)
		})
	}

	checkErr("a URL that is not a URL is refused", func(newsItem *model.NewsItem) { newsItem.URL = "not a url" })
	checkErr("an inReplyTo that is not a URL is refused", func(newsItem *model.NewsItem) { newsItem.InReplyTo = "javascript:alert(1)" })
	checkErr("an unknown state is refused", func(newsItem *model.NewsItem) { newsItem.StateID = "NOT-A-STATE" })
	checkErr("the UNMUTED state is refused", func(newsItem *model.NewsItem) { newsItem.StateID = model.NewsItemStateUnmuted })
	checkErr("an unknown origin type is refused", func(newsItem *model.NewsItem) { newsItem.Origin.Type = "NOT-A-TYPE" })

	t.Run("an item with no state is stored", func(t *testing.T) {
		newsItem := test.newItem("https://example.org/notes/stateless", 1)
		newsItem.StateID = ""
		require.NoError(t, test.service.Save(test.session, &newsItem, "test"))
		require.Equal(t, "", test.reload(t, newsItem.NewsItemID).StateID)
	})

	t.Run("an item with no URL is stored", func(t *testing.T) {
		newsItem := test.newItem("", 1)
		require.NoError(t, test.service.Save(test.session, &newsItem, "test"))
	})

	t.Run("an item with no User and no Folder is stored, and counts nowhere", func(t *testing.T) {
		newsItem := model.NewNewsItem()
		require.NoError(t, test.service.Save(test.session, &newsItem, "test"))
		require.Equal(t, primitive.NilObjectID, test.reload(t, newsItem.NewsItemID).UserID)
	})

	t.Run("a failed write is returned", func(t *testing.T) {
		newsItem := test.newItem("https://example.org/notes/3", 1)
		svcbRequireFault(t, test.service.Save(svcbFailing(test.session, "NewsFeed.Save"), &newsItem, "test"))
	})

	t.Run("a failed unread count is returned after the item is stored", func(t *testing.T) {
		newsItem := test.newItem("https://example.org/notes/4", 1)
		svcbRequireFault(t, test.service.Save(svcbFailing(test.session, "NewsFeed.Count"), &newsItem, "test"))

		count, err := test.service.Count(test.session, exp.Equal("_id", newsItem.NewsItemID))
		require.NoError(t, err)
		require.Equal(t, int64(1), count)
	})
}

// TestNewsFeed_CalculateRank pins the rank: the publish date in milliseconds plus a counter that wraps at 1000
func TestNewsFeed_CalculateRank(t *testing.T) {

	t.Run("each item gets the next counter", func(t *testing.T) {
		service := NewNewsFeed()

		first := model.NewsItem{PublishDate: 1700000000}
		second := model.NewsItem{PublishDate: 1700000000}
		service.CalculateRank(&first)
		service.CalculateRank(&second)

		require.Equal(t, int64(1700000000001), first.Rank)
		require.Equal(t, int64(1700000000002), second.Rank)
	})

	t.Run("an existing rank is kept, and uses no counter", func(t *testing.T) {
		service := NewNewsFeed()

		newsItem := model.NewsItem{PublishDate: 1700000000, Rank: 5}
		service.CalculateRank(&newsItem)

		require.Equal(t, int64(5), newsItem.Rank)
		require.Zero(t, service.counter)
	})

	t.Run("the counter wraps to zero after 999", func(t *testing.T) {
		service := NewNewsFeed()
		service.counter = 998

		first := model.NewsItem{PublishDate: 10}
		second := model.NewsItem{PublishDate: 10}
		service.CalculateRank(&first)
		service.CalculateRank(&second)

		require.Equal(t, int64(10999), first.Rank)
		require.Equal(t, int64(10000), second.Rank, "the thousandth item ranks below the one before it")
	})

	t.Run("an item with no publish date ranks by the counter alone", func(t *testing.T) {
		service := NewNewsFeed()

		newsItem := model.NewsItem{}
		service.CalculateRank(&newsItem)
		require.Equal(t, int64(1), newsItem.Rank)
	})

	// The wrapped counter and a zero publish date give a rank of zero, which the next save replaces
	t.Run("a rank of zero is calculated again", func(t *testing.T) {
		service := NewNewsFeed()
		service.counter = 999

		newsItem := model.NewsItem{}
		service.CalculateRank(&newsItem)
		require.Zero(t, newsItem.Rank)

		service.CalculateRank(&newsItem)
		require.Equal(t, int64(1), newsItem.Rank)
	})

	t.Run("a negative publish date gives a negative rank, which is calculated again", func(t *testing.T) {
		service := NewNewsFeed()

		newsItem := model.NewsItem{PublishDate: -5}
		service.CalculateRank(&newsItem)
		require.Equal(t, int64(-4999), newsItem.Rank)

		service.CalculateRank(&newsItem)
		require.Equal(t, int64(-4998), newsItem.Rank)
	})

	// A publish date in milliseconds overflows int64 when it is multiplied.  This looks wrong.
	t.Run("a huge publish date overflows", func(t *testing.T) {
		service := NewNewsFeed()

		newsItem := model.NewsItem{PublishDate: math.MaxInt64}
		service.CalculateRank(&newsItem)
		require.Equal(t, int64(-999), newsItem.Rank)
	})

	t.Run("concurrent callers each get a rank of their own", func(t *testing.T) {
		service := NewNewsFeed()
		newsItems := make([]model.NewsItem, 500)

		var waitGroup sync.WaitGroup
		for index := range newsItems {
			waitGroup.Add(1)
			go func() {
				defer waitGroup.Done()
				service.CalculateRank(&newsItems[index])
			}()
		}
		waitGroup.Wait()

		ranks := make([]int64, 0, len(newsItems))
		for _, newsItem := range newsItems {
			ranks = append(ranks, newsItem.Rank)
		}

		slices.Sort(ranks)
		require.Equal(t, int64(1), ranks[0])
		require.Equal(t, int64(500), ranks[499])
		require.Len(t, slices.Compact(ranks), 500)
	})
}

// TestNewsFeed_Reads pins the reads: each is scoped as its name says, and none returns a deleted item
func TestNewsFeed_Reads(t *testing.T) {

	test := svcbNewNewsFeedTest(t)
	followingID := primitive.NewObjectID()

	first := test.saveItem(t, "https://example.org/notes/1", 100)
	second := test.newItem("https://example.org/notes/2", 200)
	second.Origin.FollowingID = followingID
	second.Context = "https://example.org/contexts/1"
	require.NoError(t, test.service.Save(test.session, &second, "test"))
	third := test.saveItem(t, "https://example.org/notes/3", 300)

	deleted := test.saveItem(t, "https://example.org/notes/deleted", 400)
	require.NoError(t, test.service.Delete(test.session, &deleted, "test"))

	// Another User's item, in a Folder of their own
	otherUserID := primitive.NewObjectID()
	other := model.NewNewsItem()
	other.UserID = otherUserID
	other.FolderID = test.newFolder(t, otherUserID)
	other.URL = "https://example.org/notes/1"
	other.PublishDate = 150
	require.NoError(t, test.service.Save(test.session, &other, "test"))

	// collect returns the URLs that a range yields, sorted
	collect := func(t *testing.T, newsItems func(func(model.NewsItem) bool), err error) []string {
		t.Helper()
		require.NoError(t, err)
		result := svcbItemURLs(slices.Collect(newsItems))
		slices.Sort(result)
		return result
	}

	mine := []string{"https://example.org/notes/1", "https://example.org/notes/2", "https://example.org/notes/3"}

	t.Run("Count", func(t *testing.T) {
		count, err := test.service.Count(test.session, exp.All())
		require.NoError(t, err)
		require.Equal(t, int64(4), count)
	})

	t.Run("Query", func(t *testing.T) {
		newsItems, err := test.service.Query(test.session, exp.Equal("userId", test.userID), option.SortDesc("rank"))
		require.NoError(t, err)
		require.Equal(t, []string{"https://example.org/notes/3", "https://example.org/notes/2", "https://example.org/notes/1"}, svcbItemURLs(newsItems))
	})

	t.Run("QueryByUserID adds the User to the criteria", func(t *testing.T) {
		newsItems, err := test.service.QueryByUserID(test.session, test.userID, exp.Equal("url", "https://example.org/notes/1"))
		require.NoError(t, err)
		require.Len(t, newsItems, 1)
		require.Equal(t, first.NewsItemID, newsItems[0].NewsItemID)

		newsItems, err = test.service.QueryByUserID(test.session, primitive.NewObjectID(), exp.All())
		require.NoError(t, err)
		require.Empty(t, newsItems)
	})

	t.Run("QueryIDOnly", func(t *testing.T) {
		ids, err := test.service.QueryIDOnly(test.session, exp.Equal("userId", test.userID), option.SortAsc("rank"))
		require.NoError(t, err)
		require.Len(t, ids, 3)
		require.Equal(t, first.NewsItemID, ids[0].ID)
		require.Equal(t, second.NewsItemID, ids[1].ID)
		require.Equal(t, third.NewsItemID, ids[2].ID)
	})

	t.Run("List", func(t *testing.T) {
		iterator, err := test.service.List(test.session, exp.Equal("userId", otherUserID))
		require.NoError(t, err)

		newsItem := model.NewNewsItem()
		require.True(t, iterator.Next(&newsItem))
		require.Equal(t, other.NewsItemID, newsItem.NewsItemID)
		require.False(t, iterator.Next(&newsItem))
		require.NoError(t, iterator.Close())
	})

	t.Run("Range", func(t *testing.T) {
		newsItems, err := test.service.Range(test.session, exp.Equal("userId", test.userID))
		require.Equal(t, mine, collect(t, newsItems, err))
	})

	t.Run("RangeByUserID", func(t *testing.T) {
		newsItems, err := test.service.RangeByUserID(test.session, test.userID)
		require.Equal(t, mine, collect(t, newsItems, err))

		newsItems, err = test.service.RangeByUserID(test.session, primitive.NilObjectID)
		require.Empty(t, collect(t, newsItems, err))
	})

	t.Run("RangeByFolder", func(t *testing.T) {
		newsItems, err := test.service.RangeByFolder(test.session, test.userID, test.folderID)
		require.Equal(t, mine, collect(t, newsItems, err))

		newsItems, err = test.service.RangeByFolder(test.session, otherUserID, test.folderID)
		require.Empty(t, collect(t, newsItems, err), "a Folder is read only for its own User")
	})

	t.Run("RangeByFollowingID reads the origin's Following", func(t *testing.T) {
		newsItems, err := test.service.RangeByFollowingID(test.session, test.userID, followingID)
		require.Equal(t, []string{"https://example.org/notes/2"}, collect(t, newsItems, err))

		newsItems, err = test.service.RangeByFollowingID(test.session, otherUserID, followingID)
		require.Empty(t, collect(t, newsItems, err))
	})

	t.Run("RangeByContext", func(t *testing.T) {
		newsItems, err := test.service.RangeByContext(test.session, "https://example.org/contexts/1")
		require.Equal(t, []string{"https://example.org/notes/2"}, collect(t, newsItems, err))

		newsItems, err = test.service.RangeByContext(test.session, "https://example.org/contexts/none")
		require.Empty(t, collect(t, newsItems, err))
	})

	t.Run("Load and ObjectLoad", func(t *testing.T) {
		loaded := model.NewNewsItem()
		require.NoError(t, test.service.Load(test.session, exp.Equal("_id", third.NewsItemID), &loaded))
		require.Equal(t, "https://example.org/notes/3", loaded.URL)

		object, err := test.service.ObjectLoad(test.session, exp.Equal("_id", third.NewsItemID))
		require.NoError(t, err)
		require.Equal(t, third.ID(), object.ID())

		object, err = test.service.ObjectLoad(test.session, exp.Equal("_id", deleted.NewsItemID))
		require.True(t, derp.IsNotFound(err))
		require.NotNil(t, object)
	})

	t.Run("LoadByID", func(t *testing.T) {
		loaded := model.NewNewsItem()
		require.NoError(t, test.service.LoadByID(test.session, test.userID, first.NewsItemID, &loaded))
		require.Equal(t, first.NewsItemID, loaded.NewsItemID)

		require.True(t, derp.IsNotFound(test.service.LoadByID(test.session, otherUserID, first.NewsItemID, &loaded)))
		require.True(t, derp.IsNotFound(test.service.LoadByID(test.session, test.userID, deleted.NewsItemID, &loaded)))
	})

	t.Run("LoadByURL", func(t *testing.T) {
		loaded := model.NewNewsItem()
		require.NoError(t, test.service.LoadByURL(test.session, test.userID, "https://example.org/notes/1", &loaded))
		require.Equal(t, first.NewsItemID, loaded.NewsItemID)

		require.NoError(t, test.service.LoadByURL(test.session, otherUserID, "https://example.org/notes/1", &loaded))
		require.Equal(t, other.NewsItemID, loaded.NewsItemID)

		require.True(t, derp.IsNotFound(test.service.LoadByURL(test.session, test.userID, "https://example.org/notes/deleted", &loaded)))
		require.True(t, derp.IsNotFound(test.service.LoadByURL(test.session, test.userID, "", &loaded)))
	})

	t.Run("ObjectQuery", func(t *testing.T) {
		result := make([]model.NewsItem, 0)
		require.NoError(t, test.service.ObjectQuery(test.session, &result, exp.Equal("userId", test.userID), option.SortAsc("rank")))
		require.Equal(t, mine, svcbItemURLs(result))
	})

	t.Run("CountUnreadNewsItems", func(t *testing.T) {
		count, err := test.service.CountUnreadNewsItems(test.session, test.userID, test.folderID)
		require.NoError(t, err)
		require.Equal(t, 3, count)

		count, err = test.service.CountUnreadNewsItems(test.session, otherUserID, test.folderID)
		require.NoError(t, err)
		require.Zero(t, count)
	})
}

// TestNewsFeed_LoadSibling pins the previous and next item by rank, within a Folder
func TestNewsFeed_LoadSibling(t *testing.T) {

	test := svcbNewNewsFeedTest(t)
	followingID := primitive.NewObjectID()

	// Ranks are assigned by hand, so the siblings are known
	save := func(url string, rank int64, following primitive.ObjectID) model.NewsItem {
		newsItem := test.newItem(url, 0)
		newsItem.Rank = rank
		newsItem.Origin.FollowingID = following
		require.NoError(t, test.service.Save(test.session, &newsItem, "test"))
		return newsItem
	}

	save("https://example.org/notes/10", 10, followingID)
	save("https://example.org/notes/20", 20, primitive.NilObjectID)
	save("https://example.org/notes/30", 30, followingID)
	save("https://example.org/notes/40", 40, primitive.NilObjectID)

	// check loads one sibling and compares its URL
	check := func(name string, rank int64, following string, direction string, expected string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			newsItem, err := test.service.LoadSibling(test.session, test.folderID, rank, following, direction)
			require.NoError(t, err)
			require.Equal(t, expected, newsItem.URL)
		})
	}

	// checkNone confirms that no sibling exists
	checkNone := func(name string, folderID primitive.ObjectID, rank int64, following string, direction string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			newsItem, err := test.service.LoadSibling(test.session, folderID, rank, following, direction)
			require.True(t, derp.IsNotFound(err), "%v", err)
			require.Equal(t, model.NewsItem{}, newsItem)
		})
	}

	check("next is the lowest rank above", 20, "", "next", "https://example.org/notes/30")
	check("prev is the highest rank below", 30, "", "prev", "https://example.org/notes/20")
	check("a rank between two items finds its neighbors", 25, "", "next", "https://example.org/notes/30")
	check("the lowest possible rank finds the first item", math.MinInt64, "", "next", "https://example.org/notes/10")
	check("the highest possible rank finds the last item", math.MaxInt64, "", "prev", "https://example.org/notes/40")
	check("a Following limits the siblings", 10, followingID.Hex(), "next", "https://example.org/notes/30")
	check("a Following limits the previous sibling", 40, followingID.Hex(), "prev", "https://example.org/notes/30")
	check("a Following that is not an ObjectID is ignored", 10, "not-an-id", "next", "https://example.org/notes/20")
	check("any direction but prev means next", 20, "", "", "https://example.org/notes/30")
	check("PREV in upper case means next", 20, "", "PREV", "https://example.org/notes/30")

	checkNone("nothing follows the last item", test.folderID, 40, "", "next")
	checkNone("nothing precedes the first item", test.folderID, 10, "", "prev")
	checkNone("another Folder has no siblings", primitive.NewObjectID(), 20, "", "next")
	checkNone("an unknown Following has no siblings", test.folderID, 10, primitive.NewObjectID().Hex(), "next")
	checkNone("the zero Following matches no item", test.folderID, 10, primitive.NilObjectID.Hex(), "next")

	t.Run("a database failure is returned", func(t *testing.T) {
		newsItem, err := test.service.LoadSibling(svcbFailing(test.session, "NewsFeed.Iterator"), test.folderID, 20, "", "next")
		svcbRequireFault(t, err)
		require.Equal(t, model.NewsItem{}, newsItem)
	})
}

// TestNewsFeed_LoadOldestUnread pins that the oldest item is returned whether or not it has been read
func TestNewsFeed_LoadOldestUnread(t *testing.T) {

	test := svcbNewNewsFeedTest(t)

	t.Run("a User with no items gets NotFound", func(t *testing.T) {
		newsItem := model.NewNewsItem()
		require.True(t, derp.IsNotFound(test.service.LoadOldestUnread(test.session, test.userID, &newsItem)))
	})

	oldest := test.saveItem(t, "https://example.org/notes/1", 100)
	test.saveItem(t, "https://example.org/notes/2", 50)
	require.NoError(t, test.service.MarkRead(test.session, &oldest))

	// The query has no test for "unread", so a read item is returned.  This looks wrong.
	t.Run("the first item created is returned, read or not", func(t *testing.T) {
		newsItem := model.NewNewsItem()
		require.NoError(t, test.service.LoadOldestUnread(test.session, test.userID, &newsItem))
		require.Equal(t, oldest.NewsItemID, newsItem.NewsItemID)
		require.Equal(t, model.NewsItemStateRead, newsItem.StateID)
	})

	t.Run("a database failure is returned", func(t *testing.T) {
		newsItem := model.NewNewsItem()
		svcbRequireFault(t, test.service.LoadOldestUnread(svcbFailing(test.session, "NewsFeed.Iterator"), test.userID, &newsItem))
	})
}

/******************************************
 * Deletes
 ******************************************/

// TestNewsFeed_Deletes pins each delete: the soft ones keep the row, and the hard one removes it
func TestNewsFeed_Deletes(t *testing.T) {

	// liveURLs returns the URLs of every item that is not deleted, sorted
	liveURLs := func(t *testing.T, test svcbNewsFeedTest) []string {
		t.Helper()
		newsItems, err := test.service.Query(test.session, exp.All())
		require.NoError(t, err)
		result := svcbItemURLs(newsItems)
		slices.Sort(result)
		return result
	}

	t.Run("Delete keeps the row, marked as deleted", func(t *testing.T) {
		test := svcbNewNewsFeedTest(t)
		newsItem := test.saveItem(t, "https://example.org/notes/1", 1)

		require.NoError(t, test.service.Delete(test.session, &newsItem, "test"))
		require.Empty(t, liveURLs(t, test))
		require.NotZero(t, test.reload(t, newsItem.NewsItemID).DeleteDate)

		// The Folder's unread count is not recalculated by a delete
		require.Equal(t, 1, test.unreadCount(t, test.folderID))
	})

	t.Run("ObjectDelete deletes a NewsItem", func(t *testing.T) {
		test := svcbNewNewsFeedTest(t)
		newsItem := test.saveItem(t, "https://example.org/notes/1", 1)

		require.NoError(t, test.service.ObjectDelete(test.session, &newsItem, "test"))
		require.Empty(t, liveURLs(t, test))
	})

	t.Run("HardDeleteByID removes the row, for its own User only", func(t *testing.T) {
		test := svcbNewNewsFeedTest(t)
		newsItem := test.saveItem(t, "https://example.org/notes/1", 1)

		require.NoError(t, test.service.HardDeleteByID(test.session, primitive.NewObjectID(), newsItem.NewsItemID))
		require.Equal(t, []string{"https://example.org/notes/1"}, liveURLs(t, test))

		require.NoError(t, test.service.HardDeleteByID(test.session, test.userID, newsItem.NewsItemID))
		count, err := test.session.Collection("NewsFeed").Count(exp.All())
		require.NoError(t, err)
		require.Zero(t, count)

		// Removing a row that is already gone is not an error
		require.NoError(t, test.service.HardDeleteByID(test.session, test.userID, newsItem.NewsItemID))
	})

	t.Run("DeleteMany deletes what the criteria match", func(t *testing.T) {
		test := svcbNewNewsFeedTest(t)
		test.saveItem(t, "https://example.org/notes/1", 1)
		test.saveItem(t, "https://example.org/notes/2", 2)

		require.NoError(t, test.service.DeleteMany(test.session, exp.Equal("url", "https://example.org/notes/1"), "test"))
		require.Equal(t, []string{"https://example.org/notes/2"}, liveURLs(t, test))

		require.NoError(t, test.service.DeleteMany(test.session, exp.Equal("url", "https://example.org/notes/none"), "test"))
		require.Equal(t, []string{"https://example.org/notes/2"}, liveURLs(t, test))
	})

	t.Run("DeleteByUserID deletes one User's items", func(t *testing.T) {
		test := svcbNewNewsFeedTest(t)
		test.saveItem(t, "https://example.org/notes/1", 1)

		other := model.NewNewsItem()
		other.UserID = primitive.NewObjectID()
		other.URL = "https://example.org/notes/other"
		require.NoError(t, test.service.Save(test.session, &other, "test"))

		require.NoError(t, test.service.DeleteByUserID(test.session, test.userID, "test"))
		require.Equal(t, []string{"https://example.org/notes/other"}, liveURLs(t, test))
	})

	t.Run("DeleteByOrigin deletes the items of one Following, for every User", func(t *testing.T) {
		test := svcbNewNewsFeedTest(t)
		followingID := primitive.NewObjectID()

		fromFollowing := test.newItem("https://example.org/notes/1", 1)
		fromFollowing.Origin.FollowingID = followingID
		require.NoError(t, test.service.Save(test.session, &fromFollowing, "test"))

		// FollowingID on the item itself is a different field, and is not matched
		topLevel := test.newItem("https://example.org/notes/2", 2)
		topLevel.FollowingID = followingID
		require.NoError(t, test.service.Save(test.session, &topLevel, "test"))

		require.NoError(t, test.service.DeleteByOrigin(test.session, followingID, "test"))
		require.Equal(t, []string{"https://example.org/notes/2"}, liveURLs(t, test))
	})

	t.Run("DeleteByFolder deletes one Folder's items", func(t *testing.T) {
		test := svcbNewNewsFeedTest(t)
		test.saveItem(t, "https://example.org/notes/1", 1)

		elsewhere := test.newItem("https://example.org/notes/2", 2)
		elsewhere.FolderID = test.newFolder(t, test.userID)
		require.NoError(t, test.service.Save(test.session, &elsewhere, "test"))

		require.NoError(t, test.service.DeleteByFolder(test.session, primitive.NewObjectID(), test.folderID))
		require.Len(t, liveURLs(t, test), 2, "another User cannot empty this Folder")

		require.NoError(t, test.service.DeleteByFolder(test.session, test.userID, test.folderID))
		require.Equal(t, []string{"https://example.org/notes/2"}, liveURLs(t, test))
	})

	t.Run("each delete returns the failure of its collection", func(t *testing.T) {
		test := svcbNewNewsFeedTest(t)
		followingID := primitive.NewObjectID()
		newsItem := test.newItem("https://example.org/notes/1", 1)
		newsItem.Origin.FollowingID = followingID
		require.NoError(t, test.service.Save(test.session, &newsItem, "test"))

		listFails := svcbFailing(test.session, "NewsFeed.Iterator")
		deleteFails := svcbFailing(test.session, "NewsFeed.Delete")

		svcbRequireFault(t, test.service.Delete(deleteFails, &newsItem, "test"))
		svcbRequireFault(t, test.service.HardDeleteByID(svcbFailing(test.session, "NewsFeed.HardDelete"), test.userID, newsItem.NewsItemID))

		svcbRequireFault(t, test.service.DeleteMany(listFails, exp.All(), "test"))
		svcbRequireFault(t, test.service.DeleteMany(deleteFails, exp.All(), "test"))
		svcbRequireFault(t, test.service.DeleteByUserID(listFails, test.userID, "test"))
		svcbRequireFault(t, test.service.DeleteByOrigin(deleteFails, followingID, "test"))
		svcbRequireFault(t, test.service.DeleteByFolder(listFails, test.userID, test.folderID))
		svcbRequireFault(t, test.service.DeleteByFolder(deleteFails, test.userID, test.folderID))

		require.Equal(t, []string{"https://example.org/notes/1"}, liveURLs(t, test))
	})
}

/******************************************
 * Generic Data Methods
 ******************************************/

// TestNewsFeed_ModelService pins the fixed answers of the ModelService methods
func TestNewsFeed_ModelService(t *testing.T) {

	test := svcbNewNewsFeedTest(t)

	t.Run("ObjectType keeps the collection's name", func(t *testing.T) {
		require.Equal(t, "NewsFeed", test.service.ObjectType())
	})

	t.Run("ObjectNew returns an unread NewsItem", func(t *testing.T) {
		newsItem, ok := test.service.ObjectNew().(*model.NewsItem)
		require.True(t, ok)
		require.False(t, newsItem.NewsItemID.IsZero())
		require.Equal(t, model.NewsItemStateUnread, newsItem.StateID)
	})

	t.Run("ObjectID reads a NewsItem's ID, and is zero for anything else", func(t *testing.T) {
		newsItem := model.NewNewsItem()
		user := model.NewUser()
		require.Equal(t, newsItem.NewsItemID, test.service.ObjectID(&newsItem))
		require.Equal(t, primitive.NilObjectID, test.service.ObjectID(&user))
		require.Equal(t, primitive.NilObjectID, test.service.ObjectID(nil))
	})

	t.Run("ObjectSave stores a NewsItem, and refuses anything else", func(t *testing.T) {
		newsItem := test.newItem("https://example.org/notes/1", 1)
		user := model.NewUser()

		require.NoError(t, test.service.ObjectSave(test.session, &newsItem, "test"))
		require.Equal(t, "https://example.org/notes/1", test.reload(t, newsItem.NewsItemID).URL)

		require.True(t, derp.IsInternalServerError(test.service.ObjectSave(test.session, &user, "test")))
		require.True(t, derp.IsInternalServerError(test.service.ObjectSave(test.session, nil, "test")))
	})

	t.Run("ObjectDelete refuses anything but a NewsItem", func(t *testing.T) {
		user := model.NewUser()
		require.True(t, derp.IsInternalServerError(test.service.ObjectDelete(test.session, &user, "test")))
		require.True(t, derp.IsInternalServerError(test.service.ObjectDelete(test.session, nil, "test")))
	})

	t.Run("ObjectUserCan refuses everyone", func(t *testing.T) {
		newsItem := model.NewNewsItem()
		owner := model.Authorization{DomainOwner: true, UserID: newsItem.UserID}
		require.True(t, derp.IsUnauthorized(test.service.ObjectUserCan(&newsItem, owner, "view")))
		require.True(t, derp.IsUnauthorized(test.service.ObjectUserCan(nil, model.NewAuthorization(), "")))
	})

	t.Run("Schema accepts a new NewsItem", func(t *testing.T) {
		newsItem := model.NewNewsItem()
		_, err := test.service.Schema().Validate(&newsItem)
		require.NoError(t, err)
	})
}

/******************************************
 * Custom Behaviors
 ******************************************/

// TestNewsFeed_MarkRead pins the state changes, and the Folder's unread count after each
func TestNewsFeed_MarkRead(t *testing.T) {

	test := svcbNewNewsFeedTest(t)
	newsItem := test.saveItem(t, "https://example.org/notes/1", 1)
	require.Equal(t, 1, test.unreadCount(t, test.folderID))

	t.Run("an unread item becomes read, dated now", func(t *testing.T) {
		before := time.Now().Unix()
		require.NoError(t, test.service.MarkRead(test.session, &newsItem))

		stored := test.reload(t, newsItem.NewsItemID)
		require.Equal(t, model.NewsItemStateRead, stored.StateID)
		require.GreaterOrEqual(t, stored.ReadDate, before)
		require.LessOrEqual(t, stored.ReadDate, time.Now().Unix())
		require.Zero(t, test.unreadCount(t, test.folderID))
	})

	t.Run("an item that is already read is not written again", func(t *testing.T) {
		require.NoError(t, test.service.MarkRead(svcbFailing(test.session, "NewsFeed.Save"), &newsItem))
	})

	t.Run("a read item becomes unread, with no read date", func(t *testing.T) {
		require.NoError(t, test.service.MarkUnread(test.session, &newsItem))

		stored := test.reload(t, newsItem.NewsItemID)
		require.Equal(t, model.NewsItemStateUnread, stored.StateID)
		require.Equal(t, int64(math.MaxInt64), stored.ReadDate)
		require.Equal(t, 1, test.unreadCount(t, test.folderID))
	})

	t.Run("an item that is already unread is not written again", func(t *testing.T) {
		require.NoError(t, test.service.MarkUnread(svcbFailing(test.session, "NewsFeed.Save"), &newsItem))
	})

	t.Run("a failed write is returned", func(t *testing.T) {
		unread := test.newItem("https://example.org/notes/2", 2)
		svcbRequireFault(t, test.service.MarkRead(svcbFailing(test.session, "NewsFeed.Save"), &unread))

		read := test.newItem("https://example.org/notes/3", 3)
		read.MarkRead()
		svcbRequireFault(t, test.service.MarkUnread(svcbFailing(test.session, "NewsFeed.Save"), &read))
	})

	t.Run("a failed unread count after the save is returned", func(t *testing.T) {

		// Save counts once, so the second count is the one MarkRead makes for itself
		unread := test.newItem("https://example.org/notes/4", 4)
		svcbRequireFault(t, test.service.MarkRead(svcbFailingAfter(test.session, "NewsFeed.Count", 1), &unread))
		require.Equal(t, model.NewsItemStateRead, test.reload(t, unread.NewsItemID).StateID)

		read := test.newItem("https://example.org/notes/5", 5)
		read.MarkRead()
		svcbRequireFault(t, test.service.MarkUnread(svcbFailingAfter(test.session, "NewsFeed.Count", 1), &read))
		require.Equal(t, model.NewsItemStateUnread, test.reload(t, read.NewsItemID).StateID)
	})
}

// TestNewsFeed_MarkMuted pins muting, and that the service's MarkUnmuted leaves a muted item muted
func TestNewsFeed_MarkMuted(t *testing.T) {

	test := svcbNewNewsFeedTest(t)
	newsItem := test.saveItem(t, "https://example.org/notes/1", 1)

	t.Run("an unread item becomes muted, and stays unread by date", func(t *testing.T) {
		require.NoError(t, test.service.MarkMuted(test.session, &newsItem))

		stored := test.reload(t, newsItem.NewsItemID)
		require.Equal(t, model.NewsItemStateMuted, stored.StateID)
		require.Equal(t, int64(math.MaxInt64), stored.ReadDate)
		require.Equal(t, 1, test.unreadCount(t, test.folderID), "a muted item still counts as unread, because the count reads the date")
	})

	t.Run("an item that is already muted is not written again", func(t *testing.T) {
		require.NoError(t, test.service.MarkMuted(svcbFailing(test.session, "NewsFeed.Save"), &newsItem))
	})

	// MarkUnmuted calls the model's MarkRead, which refuses a muted item, where the model's own
	// MarkUnmuted would accept it.  So a muted item can never be unmuted here.  This looks wrong.
	t.Run("a muted item is not unmuted", func(t *testing.T) {
		require.NoError(t, test.service.MarkUnmuted(test.session, &newsItem))
		require.Equal(t, model.NewsItemStateMuted, newsItem.StateID)
		require.Equal(t, model.NewsItemStateMuted, test.reload(t, newsItem.NewsItemID).StateID)
	})

	t.Run("MarkUnmuted marks an unread item as read", func(t *testing.T) {
		unread := test.saveItem(t, "https://example.org/notes/2", 2)
		require.NoError(t, test.service.MarkUnmuted(test.session, &unread))
		require.Equal(t, model.NewsItemStateRead, test.reload(t, unread.NewsItemID).StateID)
	})

	t.Run("a failed write is returned", func(t *testing.T) {
		unread := test.newItem("https://example.org/notes/3", 3)
		svcbRequireFault(t, test.service.MarkMuted(svcbFailing(test.session, "NewsFeed.Save"), &unread))

		unread = test.newItem("https://example.org/notes/4", 4)
		svcbRequireFault(t, test.service.MarkUnmuted(svcbFailing(test.session, "NewsFeed.Save"), &unread))
	})
}

// TestNewsFeed_MarkAllReadByFolder pins that every unread item in one User's Folder becomes read
func TestNewsFeed_MarkAllReadByFolder(t *testing.T) {

	test := svcbNewNewsFeedTest(t)

	first := test.saveItem(t, "https://example.org/notes/1", 1)
	second := test.saveItem(t, "https://example.org/notes/2", 2)

	muted := test.saveItem(t, "https://example.org/notes/muted", 3)
	require.NoError(t, test.service.MarkMuted(test.session, &muted))

	elsewhere := test.newItem("https://example.org/notes/elsewhere", 4)
	elsewhere.FolderID = test.newFolder(t, test.userID)
	require.NoError(t, test.service.Save(test.session, &elsewhere, "test"))

	t.Run("another User changes nothing", func(t *testing.T) {
		require.NoError(t, test.service.MarkAllReadByFolder(test.session, primitive.NewObjectID(), test.folderID))
		require.Equal(t, 3, test.unreadCount(t, test.folderID))
	})

	t.Run("a failed list is returned", func(t *testing.T) {
		svcbRequireFault(t, test.service.MarkAllReadByFolder(svcbFailing(test.session, "NewsFeed.Iterator"), test.userID, test.folderID))
	})

	t.Run("a failed write is returned", func(t *testing.T) {
		svcbRequireFault(t, test.service.MarkAllReadByFolder(svcbFailing(test.session, "NewsFeed.Save"), test.userID, test.folderID))
	})

	t.Run("every unread item in the Folder becomes read", func(t *testing.T) {
		require.NoError(t, test.service.MarkAllReadByFolder(test.session, test.userID, test.folderID))

		require.Equal(t, model.NewsItemStateRead, test.reload(t, first.NewsItemID).StateID)
		require.Equal(t, model.NewsItemStateRead, test.reload(t, second.NewsItemID).StateID)
		require.Equal(t, model.NewsItemStateUnread, test.reload(t, elsewhere.NewsItemID).StateID)

		// A muted item keeps its state and its empty read date, so the Folder never reaches zero
		require.Equal(t, model.NewsItemStateMuted, test.reload(t, muted.NewsItemID).StateID)
		require.Equal(t, 1, test.unreadCount(t, test.folderID))
	})
}

// TestNewsFeed_MarkReadByDate pins that every item ranked below the cutoff becomes read, in any Folder
func TestNewsFeed_MarkReadByDate(t *testing.T) {

	test := svcbNewNewsFeedTest(t)

	older := test.saveItem(t, "https://example.org/notes/1", 100)
	newer := test.saveItem(t, "https://example.org/notes/2", 200)

	otherUser := model.NewNewsItem()
	otherUser.UserID = primitive.NewObjectID()
	otherUser.PublishDate = 50
	require.NoError(t, test.service.Save(test.session, &otherUser, "test"))

	t.Run("a failed list is returned", func(t *testing.T) {
		svcbRequireFault(t, test.service.MarkReadByDate(svcbFailing(test.session, "NewsFeed.Iterator"), test.userID, math.MaxInt64))
	})

	t.Run("a failed write is returned", func(t *testing.T) {
		svcbRequireFault(t, test.service.MarkReadByDate(svcbFailing(test.session, "NewsFeed.Save"), test.userID, math.MaxInt64))
	})

	t.Run("a cutoff at an item's own rank leaves it unread", func(t *testing.T) {
		require.NoError(t, test.service.MarkReadByDate(test.session, test.userID, older.Rank))
		require.Equal(t, model.NewsItemStateUnread, test.reload(t, older.NewsItemID).StateID)
	})

	t.Run("items ranked below the cutoff become read", func(t *testing.T) {
		require.NoError(t, test.service.MarkReadByDate(test.session, test.userID, newer.Rank))
		require.Equal(t, model.NewsItemStateRead, test.reload(t, older.NewsItemID).StateID)
		require.Equal(t, model.NewsItemStateUnread, test.reload(t, newer.NewsItemID).StateID)
		require.Equal(t, model.NewsItemStateUnread, test.reload(t, otherUser.NewsItemID).StateID)
		require.Equal(t, 1, test.unreadCount(t, test.folderID))
	})
}

// TestNewsFeed_SetResponse pins that a reaction is written to every copy of a URL in one User's feed
func TestNewsFeed_SetResponse(t *testing.T) {

	test := svcbNewNewsFeedTest(t)
	responseID := primitive.NewObjectID()

	first := test.saveItem(t, "https://example.org/notes/1", 1)
	second := test.saveItem(t, "https://example.org/notes/1", 2)
	unrelated := test.saveItem(t, "https://example.org/notes/2", 3)

	otherUser := model.NewNewsItem()
	otherUser.UserID = primitive.NewObjectID()
	otherUser.URL = "https://example.org/notes/1"
	require.NoError(t, test.service.Save(test.session, &otherUser, "test"))

	t.Run("every copy of the URL gets the reaction", func(t *testing.T) {
		require.NoError(t, test.service.setResponse(test.session, test.userID, "https://example.org/notes/1", vocab.ActivityTypeLike, responseID))

		require.Equal(t, responseID, test.reload(t, first.NewsItemID).Response[vocab.ActivityTypeLike])
		require.Equal(t, responseID, test.reload(t, second.NewsItemID).Response[vocab.ActivityTypeLike])
		require.True(t, test.reload(t, first.NewsItemID).IsLiked())
		require.False(t, test.reload(t, unrelated.NewsItemID).IsLiked())
		require.False(t, test.reload(t, otherUser.NewsItemID).IsLiked())
	})

	t.Run("an unchanged reaction is not written again", func(t *testing.T) {
		require.NoError(t, test.service.setResponse(svcbFailing(test.session, "NewsFeed.Save"), test.userID, "https://example.org/notes/1", vocab.ActivityTypeLike, responseID))
	})

	t.Run("a second type is kept beside the first", func(t *testing.T) {
		announceID := primitive.NewObjectID()
		require.NoError(t, test.service.setResponse(test.session, test.userID, "https://example.org/notes/1", vocab.ActivityTypeAnnounce, announceID))

		stored := test.reload(t, first.NewsItemID)
		require.Equal(t, responseID, stored.Response[vocab.ActivityTypeLike])
		require.Equal(t, announceID, stored.Response[vocab.ActivityTypeAnnounce])
	})

	t.Run("the zero ID clears the reaction", func(t *testing.T) {
		require.NoError(t, test.service.setResponse(test.session, test.userID, "https://example.org/notes/1", vocab.ActivityTypeLike, primitive.NilObjectID))
		require.False(t, test.reload(t, first.NewsItemID).IsLiked())
		require.False(t, test.reload(t, second.NewsItemID).IsLiked())
		require.True(t, test.reload(t, first.NewsItemID).IsAnnounced())
	})

	t.Run("a URL that is not in the feed changes nothing", func(t *testing.T) {
		require.NoError(t, test.service.setResponse(svcbFailing(test.session, "NewsFeed.Save"), test.userID, "https://example.org/notes/none", vocab.ActivityTypeLike, responseID))
	})

	// The schema names only Announce, Like, and Dislike, and still lets any other type through
	t.Run("a type the schema does not name is stored", func(t *testing.T) {
		require.NoError(t, test.service.setResponse(test.session, test.userID, "https://example.org/notes/2", "Flag", responseID))
		require.Equal(t, responseID, test.reload(t, unrelated.NewsItemID).Response["Flag"])
	})

	t.Run("an empty type is stored", func(t *testing.T) {
		require.NoError(t, test.service.setResponse(test.session, test.userID, "https://example.org/notes/2", "", responseID))
		require.Equal(t, responseID, test.reload(t, unrelated.NewsItemID).Response[""])
	})

	t.Run("a failed query is returned", func(t *testing.T) {
		svcbRequireFault(t, test.service.setResponse(svcbFailing(test.session, "NewsFeed.Query"), test.userID, "https://example.org/notes/1", vocab.ActivityTypeDislike, responseID))
	})

	t.Run("a failed write is returned", func(t *testing.T) {
		svcbRequireFault(t, test.service.setResponse(svcbFailing(test.session, "NewsFeed.Save"), test.userID, "https://example.org/notes/1", vocab.ActivityTypeDislike, responseID))
	})
}

// TestNewsFeed_UpdateNewsFeedFolders pins that a Following's items move to another Folder, which is then counted
func TestNewsFeed_UpdateNewsFeedFolders(t *testing.T) {

	test := svcbNewNewsFeedTest(t)
	followingID := primitive.NewObjectID()
	newFolderID := test.newFolder(t, test.userID)

	moved := test.newItem("https://example.org/notes/1", 1)
	moved.Origin.FollowingID = followingID
	require.NoError(t, test.service.Save(test.session, &moved, "test"))

	kept := test.saveItem(t, "https://example.org/notes/2", 2)

	t.Run("a failed list is returned", func(t *testing.T) {
		svcbRequireFault(t, test.service.UpdateNewsFeedFolders(svcbFailing(test.session, "NewsFeed.Iterator"), test.userID, followingID, newFolderID))
	})

	t.Run("a failed write is returned", func(t *testing.T) {
		svcbRequireFault(t, test.service.UpdateNewsFeedFolders(svcbFailing(test.session, "NewsFeed.Save"), test.userID, followingID, newFolderID))
	})

	t.Run("a failed final count is returned", func(t *testing.T) {

		// A Following with no items saves nothing, so the only count is the last one
		svcbRequireFault(t, test.service.UpdateNewsFeedFolders(svcbFailing(test.session, "NewsFeed.Count"), test.userID, primitive.NewObjectID(), newFolderID))
	})

	t.Run("the Following's items move, and the new Folder is counted", func(t *testing.T) {
		require.NoError(t, test.service.UpdateNewsFeedFolders(test.session, test.userID, followingID, newFolderID))

		require.Equal(t, newFolderID, test.reload(t, moved.NewsItemID).FolderID)
		require.Equal(t, test.folderID, test.reload(t, kept.NewsItemID).FolderID)
		require.Equal(t, 1, test.unreadCount(t, newFolderID))

		// The Folder the items left is not counted again, so it still includes the item that moved
		require.Equal(t, 2, test.unreadCount(t, test.folderID))
	})
}

// TestNewsFeed_RangePurgeable pins which items a Following's purge would remove
func TestNewsFeed_RangePurgeable(t *testing.T) {

	test := svcbNewNewsFeedTest(t)

	following := model.NewFollowing()
	following.PurgeDuration = 14

	longAgo := time.Now().Add(-30 * 24 * time.Hour).Unix()
	yesterday := time.Now().Add(-24 * time.Hour).Unix()

	// save stores one item with the given Following fields and read date
	save := func(url string, followingID primitive.ObjectID, originID primitive.ObjectID, readDate int64) {
		newsItem := test.newItem(url, 1)
		newsItem.FollowingID = followingID
		newsItem.Origin.FollowingID = originID
		newsItem.ReadDate = readDate
		newsItem.StateID = model.NewsItemStateRead
		require.NoError(t, test.service.Save(test.session, &newsItem, "test"))
	}

	save("https://example.org/notes/old", following.FollowingID, primitive.NilObjectID, longAgo)
	save("https://example.org/notes/recent", following.FollowingID, primitive.NilObjectID, yesterday)
	save("https://example.org/notes/unread", following.FollowingID, primitive.NilObjectID, math.MaxInt64)
	save("https://example.org/notes/other", primitive.NewObjectID(), primitive.NilObjectID, longAgo)

	// The purge reads the item's own followingId, where RangeByFollowingID and DeleteByOrigin read
	// origin.followingId, so an item that names its Following only in its origin is never purged
	save("https://example.org/notes/origin", primitive.NilObjectID, following.FollowingID, longAgo)

	t.Run("only items read before the purge date, with the Following on the item itself, are yielded", func(t *testing.T) {
		newsItems, err := test.service.RangePurgeable(test.session, &following)
		require.NoError(t, err)
		require.Equal(t, []string{"https://example.org/notes/old"}, svcbItemURLs(slices.Collect(newsItems)))
	})

	t.Run("a purge duration of zero yields everything that has been read", func(t *testing.T) {
		immediate := following
		immediate.PurgeDuration = 0

		newsItems, err := test.service.RangePurgeable(test.session, &immediate)
		require.NoError(t, err)

		urls := svcbItemURLs(slices.Collect(newsItems))
		slices.Sort(urls)
		require.Equal(t, []string{"https://example.org/notes/old", "https://example.org/notes/recent"}, urls)
	})

	t.Run("a negative purge duration puts the purge date in the future", func(t *testing.T) {
		negative := following
		negative.PurgeDuration = -1

		newsItems, err := test.service.RangePurgeable(test.session, &negative)
		require.NoError(t, err)
		require.Len(t, slices.Collect(newsItems), 2)
	})

	t.Run("a failed list is returned", func(t *testing.T) {
		newsItems, err := test.service.RangePurgeable(svcbFailing(test.session, "NewsFeed.Iterator"), &following)
		svcbRequireFault(t, err)
		require.Nil(t, newsItems)
	})
}

// TestNewsFeed_DatabaseErrors pins that each read returns the error its collection returns
func TestNewsFeed_DatabaseErrors(t *testing.T) {

	test := svcbNewNewsFeedTest(t)

	countFails := svcbFailing(test.session, "NewsFeed.Count")
	queryFails := svcbFailing(test.session, "NewsFeed.Query")
	listFails := svcbFailing(test.session, "NewsFeed.Iterator")
	loadFails := svcbFailing(test.session, "NewsFeed.Load")

	t.Run("Count", func(t *testing.T) {
		_, err := test.service.Count(countFails, exp.All())
		svcbRequireFault(t, err)
	})

	t.Run("CountUnreadNewsItems", func(t *testing.T) {
		count, err := test.service.CountUnreadNewsItems(countFails, test.userID, test.folderID)
		svcbRequireFault(t, err)
		require.Zero(t, count)
	})

	t.Run("Query still returns an empty slice", func(t *testing.T) {
		newsItems, err := test.service.Query(queryFails, exp.All())
		svcbRequireFault(t, err)
		require.NotNil(t, newsItems)
		require.Empty(t, newsItems)
	})

	t.Run("QueryIDOnly", func(t *testing.T) {
		_, err := test.service.QueryIDOnly(queryFails, exp.All())
		svcbRequireFault(t, err)
	})

	t.Run("ObjectQuery", func(t *testing.T) {
		result := make([]model.NewsItem, 0)
		svcbRequireFault(t, test.service.ObjectQuery(queryFails, &result, exp.All()))
	})

	t.Run("List and Range", func(t *testing.T) {
		_, err := test.service.List(listFails, exp.All())
		svcbRequireFault(t, err)

		newsItems, err := test.service.Range(listFails, exp.All())
		svcbRequireFault(t, err)
		require.Nil(t, newsItems)
	})

	t.Run("Load", func(t *testing.T) {
		newsItem := model.NewNewsItem()
		svcbRequireFault(t, test.service.Load(loadFails, exp.All(), &newsItem))
		svcbRequireFault(t, test.service.LoadByID(loadFails, test.userID, primitive.NewObjectID(), &newsItem))
		svcbRequireFault(t, test.service.LoadByURL(loadFails, test.userID, "https://example.org", &newsItem))
		svcbRequireFault(t, test.service.LoadUnreadByURL(loadFails, test.userID, "https://example.org", &newsItem))
	})
}

// TestNewsFeed_LoadUnreadByURL pins that only an item with no read date is found
func TestNewsFeed_LoadUnreadByURL(t *testing.T) {

	test := svcbNewNewsFeedTest(t)
	newsItem := test.saveItem(t, "https://example.org/notes/1", 1)

	loaded := model.NewNewsItem()
	require.NoError(t, test.service.LoadUnreadByURL(test.session, test.userID, "https://example.org/notes/1", &loaded))
	require.Equal(t, newsItem.NewsItemID, loaded.NewsItemID)

	require.True(t, derp.IsNotFound(test.service.LoadUnreadByURL(test.session, primitive.NewObjectID(), "https://example.org/notes/1", &loaded)))

	require.NoError(t, test.service.MarkRead(test.session, &newsItem))
	require.True(t, derp.IsNotFound(test.service.LoadUnreadByURL(test.session, test.userID, "https://example.org/notes/1", &loaded)))
}

// FuzzNewsFeed_LoadSibling checks that any Following token and direction build a query without a panic
func FuzzNewsFeed_LoadSibling(f *testing.F) {

	f.Add(int64(0), "", "next")
	f.Add(int64(math.MaxInt64), "not-an-id", "prev")
	f.Add(int64(math.MinInt64), "5f43a1b2c3d4e5f6a7b8c9d0", "")
	f.Add(int64(-1), "\xff\xfe", "PREV")

	service := NewNewsFeed()

	f.Fuzz(func(t *testing.T, rank int64, following string, direction string) {

		// The broken session lists no records, so every query ends in NotFound
		newsItem, err := service.LoadSibling(brokenSession{}, primitive.NilObjectID, rank, following, direction)
		require.True(t, derp.IsNotFound(err), "%v", err)
		require.Equal(t, model.NewsItem{}, newsItem)
	})
}

// FuzzNewsFeed_CalculateRank checks that a rank is assigned only to an item that has none
func FuzzNewsFeed_CalculateRank(f *testing.F) {

	f.Add(int64(0), int64(0), 0)
	f.Add(int64(1700000000), int64(0), 998)
	f.Add(int64(1700000000), int64(7), 999)
	f.Add(int64(math.MaxInt64), int64(-1), 5)
	f.Add(int64(math.MinInt64), int64(math.MinInt64), -3)

	f.Fuzz(func(t *testing.T, publishDate int64, rank int64, counter int) {

		service := NewNewsFeed()
		service.counter = counter

		newsItem := model.NewsItem{PublishDate: publishDate, Rank: rank}
		service.CalculateRank(&newsItem)

		if rank > 0 {
			require.Equal(t, rank, newsItem.Rank)
			require.Equal(t, counter, service.counter)
			return
		}

		require.Equal(t, (counter+1)%1000, service.counter)
		require.Equal(t, (publishDate*1000)+int64(service.counter), newsItem.Rank)
	})
}

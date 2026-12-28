package mastodon

import (
	"math"
	"strconv"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/toot"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// m1Ranked is a ranked record that renders itself as a string, for the generic paging helpers
type m1Ranked struct {
	rank int64
	name string
}

// Toot returns the record's name
func (ranked m1Ranked) Toot() string { return ranked.name }

// GetRank returns the record's rank
func (ranked m1Ranked) GetRank() int64 { return ranked.rank }

// TestGetSliceOfToots confirms every record is converted, in order, and an empty list stays empty
func TestGetSliceOfToots(t *testing.T) {

	require.Equal(t, []string{"a", "b", "c"}, getSliceOfToots[m1Ranked, string]([]m1Ranked{{1, "a"}, {2, "b"}, {3, "c"}}))
	require.Equal(t, []string{}, getSliceOfToots[m1Ranked, string](nil), "a nil list becomes an empty, non-nil list")
	require.Equal(t, []string{}, getSliceOfToots[m1Ranked, string]([]m1Ranked{}))
}

// TestPageLimit confirms a client's limit is held to Mastodon's default and maximum
func TestPageLimit(t *testing.T) {

	check := func(name string, limit int64, expected int64) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, expected, pageLimit(limit))
		})
	}

	check("zero means the default", 0, 20)
	check("a negative limit means the default", -1, 20)
	check("the smallest negative limit means the default", math.MinInt64, 20)
	check("one is kept", 1, 1)
	check("twenty is kept", 20, 20)
	check("thirty nine is kept", 39, 39)
	check("forty is kept", 40, 40)
	check("forty one is cut to the maximum", 41, 40)
	check("the largest limit is cut to the maximum", math.MaxInt64, 40)
}

// TestGetPageInfo confirms the cursors come from the first and last records' ranks
func TestGetPageInfo(t *testing.T) {

	require.Equal(t, toot.PageInfo{}, getPageInfo[m1Ranked](nil), "an empty page has no cursors")
	require.Equal(t, toot.PageInfo{}, getPageInfo([]m1Ranked{}))
	require.Equal(t, toot.PageInfo{MaxID: "7", MinID: "7"}, getPageInfo([]m1Ranked{{rank: 7}}), "one record is both ends")
	require.Equal(t, toot.PageInfo{MaxID: "3", MinID: "9"}, getPageInfo([]m1Ranked{{rank: 9}, {rank: 5}, {rank: 3}}))

	extremes := getPageInfo([]m1Ranked{{rank: math.MaxInt64}, {rank: math.MinInt64}})
	require.Equal(t, toot.PageInfo{MaxID: "-9223372036854775808", MinID: "9223372036854775807"}, extremes)
}

// TestDatePageInfo confirms the next page is offered only when the page came back full
func TestDatePageInfo(t *testing.T) {

	check := func(name string, dates []int64, limit int64, expected toot.PageInfo) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, expected, datePageInfo(dates, limit))
		})
	}

	check("an empty page has no cursors", nil, 20, toot.PageInfo{})
	check("a short page offers only newer records", []int64{30, 20}, 20, toot.PageInfo{MinID: "30"})
	check("a full page offers older records too", []int64{30, 20, 10}, 3, toot.PageInfo{MinID: "30", MaxID: "10"})
	check("an overfull page offers older records too", []int64{30, 20, 10}, 2, toot.PageInfo{MinID: "30", MaxID: "10"})
	check("a zero limit counts any page as full", []int64{5}, 0, toot.PageInfo{MinID: "5", MaxID: "5"})
	check("a negative limit counts any page as full", []int64{5}, -4, toot.PageInfo{MinID: "5", MaxID: "5"})
	check("negative dates are kept as written", []int64{-1, -2}, 2, toot.PageInfo{MinID: "-1", MaxID: "-2"})
}

// TestQueryExpression confirms the three cursors filter on createDate, in the direction each one means
func TestQueryExpression(t *testing.T) {

	require.Equal(t, exp.All(), queryExpression(txn.GetBookmarks{}), "no cursor means no filter")

	require.Equal(t,
		exp.All().AndGreaterThan("createDate", int64(10)).AndLessThan("createDate", int64(30)).AndGreaterThan("createDate", int64(20)),
		queryExpression(txn.GetBookmarks{MinID: "10", MaxID: "30", SinceID: "20"}),
	)

	// An ObjectID cursor has no resolver here, so it is dropped rather than compared with a date
	require.Equal(t, exp.All(), queryExpression(txn.GetBookmarks{MaxID: primitive.NewObjectID().Hex()}))
	require.Equal(t, exp.All(), queryExpression(txn.GetBookmarks{MaxID: "9223372036854775808"}), "an overflowing number is dropped")
	require.Equal(t, exp.All().AndLessThan("rank", int64(-5)), queryExpressionByField(txn.GetBookmarks{MaxID: "-5"}, "rank"))
}

// TestUserOwnsStream confirms only the author and a domain owner may modify a Stream
func TestUserOwnsStream(t *testing.T) {

	authorID := primitive.NewObjectID()
	stream := model.NewStream()
	stream.AttributedTo.UserID = authorID

	require.NoError(t, userOwnsStream(&model.Authorization{UserID: authorID}, &stream))
	require.NoError(t, userOwnsStream(&model.Authorization{UserID: primitive.NewObjectID(), DomainOwner: true}, &stream))
	require.NoError(t, userOwnsStream(&model.Authorization{DomainOwner: true}, &stream), "a domain owner needs no UserID")

	err := userOwnsStream(&model.Authorization{UserID: primitive.NewObjectID()}, &stream)
	require.True(t, derp.IsForbidden(err), "a stranger is refused")

	// A zero UserID must never match a Stream that has no author
	orphan := model.NewStream()
	require.True(t, derp.IsForbidden(userOwnsStream(&model.Authorization{}, &orphan)))
}

// TestTagsForStream confirms hashtags get Mastodon-shaped URLs on the Stream's own origin
func TestTagsForStream(t *testing.T) {

	stream := model.NewStream()
	stream.URL = "https://emissary.example:8443/6a0000000000000000000001"
	stream.Tags = model.TagList{
		{Type: vocab.LinkTypeHashtag, Name: "Food"},
		{Type: vocab.LinkTypeMention, Name: "bob@remote.example", Href: "https://remote.example/users/bob"},
		{Type: vocab.LinkTypeHashtag, Name: "café au lait"},
	}

	require.Equal(t, []object.StatusTag{
		{Name: "Food", URL: "https://emissary.example:8443/tags/Food"},
		{Name: "café au lait", URL: "https://emissary.example:8443/tags/caf%C3%A9%20au%20lait"},
	}, tagsForStream(&stream))

	t.Run("a Stream with no tags yields an empty list", func(t *testing.T) {
		empty := model.NewStream()
		empty.URL = "https://emissary.example/1"
		require.Equal(t, []object.StatusTag{}, tagsForStream(&empty))
	})

	// Without an origin there is nowhere to point the tags, so they are all dropped
	for _, address := range []string{"", "/relative/path", "not a url", "://missing-scheme", "http://[::1"} {
		t.Run("no tags for the address "+strconv.Quote(address), func(t *testing.T) {
			stream.URL = address
			require.Equal(t, []object.StatusTag{}, tagsForStream(&stream))
		})
	}
}

// TestReplyIDsFor_EmptyParentAddress confirms an empty address is still encoded, since the caller rules it out first
func TestReplyIDsFor_EmptyParentAddress(t *testing.T) {

	statusID, accountID := replyIDsFor("", nil)
	require.Equal(t, "p_", statusID)
	require.Empty(t, accountID)
}

// TestUtils_NewsItems covers loadNewsItemByStatusID and reloadedStatus against a real news feed
func TestUtils_NewsItems(t *testing.T) {

	site := m1NewSite(t)
	remote := m1NewRemote(t)
	session := site.session(t)
	alice := site.user(t, "alice")
	bob := site.user(t, "bob")

	actorURL := remote.actor("carol")
	noteURL := remote.note("/notes/1", actorURL, "<p>hello</p>", nil)
	newsItem := site.newsItem(t, alice, noteURL, actorURL, 100)

	t.Run("a hex ID loads the NewsItem by ID", func(t *testing.T) {
		loaded := model.NewNewsItem()
		require.NoError(t, loadNewsItemByStatusID(site.factory, session, alice.UserID, newsItem.NewsItemID.Hex(), &loaded))
		require.Equal(t, noteURL, loaded.URL)
	})

	t.Run("an encoded remote ID loads the NewsItem by the post address", func(t *testing.T) {
		loaded := model.NewNewsItem()
		require.NoError(t, loadNewsItemByStatusID(site.factory, session, alice.UserID, model.EncodeRemoteStatusID(noteURL), &loaded))
		require.Equal(t, newsItem.NewsItemID, loaded.NewsItemID)
	})

	t.Run("a bare address loads the NewsItem by that address", func(t *testing.T) {
		loaded := model.NewNewsItem()
		require.NoError(t, loadNewsItemByStatusID(site.factory, session, alice.UserID, noteURL, &loaded))
		require.Equal(t, newsItem.NewsItemID, loaded.NewsItemID)
	})

	t.Run("another User's NewsItem is not found", func(t *testing.T) {
		loaded := model.NewNewsItem()

		for _, statusID := range []string{newsItem.NewsItemID.Hex(), model.EncodeRemoteStatusID(noteURL), noteURL} {
			err := loadNewsItemByStatusID(site.factory, session, bob.UserID, statusID, &loaded)
			require.True(t, derp.IsNotFound(err), statusID)
		}
	})

	t.Run("an unknown, empty or garbled ID is not found", func(t *testing.T) {
		loaded := model.NewNewsItem()

		for _, statusID := range []string{"", "not-an-id", primitive.NewObjectID().Hex(), "p_!!!", "p_", "\xff\xfe"} {
			err := loadNewsItemByStatusID(site.factory, session, alice.UserID, statusID, &loaded)
			require.True(t, derp.IsNotFound(err), "%q", statusID)
		}
	})

	t.Run("reloadedStatus answers with the post behind the NewsItem", func(t *testing.T) {
		status, err := reloadedStatus(site.factory, session, m1Auth(alice), newsItem.NewsItemID, "test.location")
		require.NoError(t, err)
		require.Equal(t, newsItem.NewsItemID.Hex(), status.ID)
		require.Equal(t, noteURL, status.URI)
		require.Equal(t, "<p>hello</p>", status.Content)
		require.Equal(t, "carol", status.Account.Username)
	})

	t.Run("reloadedStatus fails for a NewsItem the caller does not have", func(t *testing.T) {
		status, err := reloadedStatus(site.factory, session, m1Auth(bob), newsItem.NewsItemID, "test.location")
		require.True(t, derp.IsNotFound(err))
		require.Equal(t, "test.location", derp.Location(err))
		require.Equal(t, object.Status{}, status)
	})
}

// TestGetStreamFromURL confirms the domain is taken from the Stream's own address
func TestGetStreamFromURL(t *testing.T) {

	site := m1NewSite(t)
	alice := site.user(t, "alice")
	_, stream := site.post(t, alice, "A post to find", "")

	t.Run("a Stream on a known domain is loaded", func(t *testing.T) {
		factory, streamService, loaded, err := getStreamFromURL(site.server, stream.URL)
		require.NoError(t, err)
		require.Same(t, site.factory, factory)
		require.Same(t, site.factory.Stream(), streamService)
		require.Equal(t, stream.StreamID, loaded.StreamID)
	})

	t.Run("an address that cannot be parsed is refused", func(t *testing.T) {
		factory, streamService, loaded, err := getStreamFromURL(site.server, "http://[::1")
		m1RequireFailure(t, err, "Invalid URI")
		require.Nil(t, factory)
		require.Nil(t, streamService)
		require.Equal(t, model.Stream{}, loaded)
	})

	// A bare hex ID has no host, so it can never name a domain (the gap AGENTS.md describes)
	for _, address := range []string{"", stream.StreamID.Hex(), "/" + stream.StreamID.Hex(), "https://unknown.example/" + stream.StreamID.Hex()} {
		t.Run("no domain answers for "+strconv.Quote(address), func(t *testing.T) {
			_, _, _, err := getStreamFromURL(site.server, address)
			m1RequireFailure(t, err, "Unrecognized Domain")
			require.Equal(t, 421, derp.ErrorCode(err))
		})
	}

	t.Run("a Stream that does not exist is not found", func(t *testing.T) {
		_, _, _, err := getStreamFromURL(site.server, site.factory.Host()+"/"+primitive.NewObjectID().Hex())
		m1RequireFailure(t, err, "Loading stream")
		require.True(t, derp.IsNotFound(err))
	})

	t.Run("an address on the right domain but the wrong port is refused", func(t *testing.T) {
		_, _, _, err := getStreamFromURL(site.server, "http://"+site.host+"/"+stream.StreamID.Hex())
		m1RequireFailure(t, err, "URL must match host")
	})

	t.Run("an address with no Stream token is refused", func(t *testing.T) {
		_, _, _, err := getStreamFromURL(site.server, site.factory.Host())
		m1RequireFailure(t, err, "Loading stream")
	})

	t.Run("a closed database fails the load", func(t *testing.T) {
		closed := m1ClosedSite(t)
		_, _, _, err := getStreamFromURL(closed.server, closed.factory.Host()+"/"+primitive.NewObjectID().Hex())
		m1RequireFailure(t, err, "Loading stream")
		require.False(t, derp.IsNotFound(err), m1ErrorText(err))
	})
}

// TestUserCanStream confirms reads follow the template's visibility policy
func TestUserCanStream(t *testing.T) {

	site := m1NewSite(t)
	session := site.session(t)
	alice := site.user(t, "alice")
	bob := site.user(t, "bob")
	_, stream := site.post(t, alice, "Anyone may read this", "")

	t.Run("a published post is readable by its author, a stranger and an anonymous caller", func(t *testing.T) {
		require.NoError(t, userCanStream(site.factory, session, &model.Authorization{UserID: alice.UserID}, &stream, "view"))
		require.NoError(t, userCanStream(site.factory, session, &model.Authorization{UserID: bob.UserID}, &stream, "view"))
		require.NoError(t, userCanStream(site.factory, session, &model.Authorization{}, &stream, "view"))
	})

	t.Run("an unpublished article is hidden from a stranger", func(t *testing.T) {
		article := stream
		article.TemplateID = "article-markdown"
		article.StateID.Set("default")

		err := userCanStream(site.factory, session, &model.Authorization{UserID: bob.UserID}, &article, "view")
		require.True(t, derp.IsForbidden(err))
		require.Equal(t, "handler.mastodon.userCanStream", derp.Location(err))
	})

	t.Run("an action the template does not define is refused", func(t *testing.T) {
		err := userCanStream(site.factory, session, &model.Authorization{UserID: alice.UserID}, &stream, "no-such-action")
		require.Error(t, err)
	})

	t.Run("an empty action is refused", func(t *testing.T) {
		require.Error(t, userCanStream(site.factory, session, &model.Authorization{UserID: alice.UserID}, &stream, ""))
	})

	t.Run("a Stream with an unknown template fails", func(t *testing.T) {
		orphan := stream
		orphan.TemplateID = "no-such-template"

		err := userCanStream(site.factory, session, &model.Authorization{UserID: alice.UserID}, &orphan, "view")
		m1RequireFailure(t, err, "Loading template")
	})
}

// TestTootStream covers the Stream conversions that read the database: tootStream, replyIDs,
// streamMediaAttachments, reactedStatus and markReacted
func TestTootStream(t *testing.T) {

	site := m1NewSite(t)
	session := site.session(t)
	alice := site.user(t, "alice")
	bob := site.user(t, "bob")

	_, parent := site.post(t, alice, "The first post #One", "")
	replyStatus, reply := site.reply(t, bob, "A reply to it", parent.URL)

	t.Run("a post carries its hashtag, with Mastodon markup", func(t *testing.T) {
		status := tootStream(site.factory, session, &parent)
		require.Equal(t, parent.StreamID.Hex(), status.ID)
		require.EqualValues(t, []object.StatusTag{{Name: "One", URL: site.factory.Host() + "/tags/One"}}, status.Tags)
		require.Contains(t, status.Content, `href="`+site.factory.Host()+`/tags/One"`)
		require.Contains(t, status.Content, `class="mention hashtag"`)
		require.Empty(t, status.InReplyToID)
		require.Empty(t, status.InReplyToAccountID)
		require.Empty(t, status.MediaAttachments)
		require.NotNil(t, status.MediaAttachments)
		require.Empty(t, status.Mentions)
		require.Nil(t, status.Card)
	})

	t.Run("a reply to a local post names the parent and its author", func(t *testing.T) {
		require.Equal(t, parent.URL, reply.InReplyTo)
		require.Equal(t, parent.StreamID.Hex(), replyStatus.InReplyToID)
		require.Equal(t, alice.UserID.Hex(), replyStatus.InReplyToAccountID)

		statusID, accountID := replyIDs(site.factory, session, &reply)
		require.Equal(t, parent.StreamID.Hex(), statusID)
		require.Equal(t, alice.UserID.Hex(), accountID)
	})

	t.Run("a reply to a post that is not here names only the encoded parent", func(t *testing.T) {
		orphan := reply
		orphan.InReplyTo = "https://remote.example/notes/9"

		statusID, accountID := replyIDs(site.factory, session, &orphan)
		require.Equal(t, model.EncodeRemoteStatusID("https://remote.example/notes/9"), statusID)
		require.Empty(t, accountID)
	})

	t.Run("a post that replies to nothing has no reply IDs", func(t *testing.T) {
		statusID, accountID := replyIDs(site.factory, session, &parent)
		require.Empty(t, statusID)
		require.Empty(t, accountID)
	})

	t.Run("an article becomes a link and a card", func(t *testing.T) {
		article := parent
		article.SocialRole = vocab.ObjectTypeArticle
		article.Label = "The Title"
		article.Summary = "The summary"

		status := tootStream(site.factory, session, &article)
		require.NotNil(t, status.Card)
		require.Equal(t, "The Title", status.Card.Title)
		require.Equal(t, "The summary", status.Card.Description)
		require.Contains(t, status.Content, ">The Title</a>")
	})

	t.Run("an unresolved mention is completed from the author's own follow records", func(t *testing.T) {
		site.following(t, alice, "https://remote.example/users/friend", "Friend", "@friend@remote.example")

		mentioning := parent
		mentioning.Tags = append(model.TagList{}, parent.Tags...)
		mentioning.Tags = append(mentioning.Tags,
			model.Tag{Type: vocab.LinkTypeMention, Name: "friend@remote.example"},
			model.Tag{Type: vocab.LinkTypeMention, Name: "stranger@remote.example"},
		)

		status := tootStream(site.factory, session, &mentioning)
		require.Len(t, status.Mentions, 1, "a handle nobody knows is left out")
		require.Equal(t, "friend@remote.example", status.Mentions[0].Acct)
		require.Equal(t, "https://remote.example/users/friend", status.Mentions[0].URL)
	})

	t.Run("uploaded media is listed in rank order", func(t *testing.T) {
		second := model.NewAttachment(model.AttachmentObjectTypeStream, parent.StreamID)
		second.ContentType = "image/png"
		second.URL = "https://emissary.example/second.png"
		second.Rank = 2
		second.Width = 20
		second.Height = 10
		m1Save(t, session, "Attachment", &second)

		first := model.NewAttachment(model.AttachmentObjectTypeStream, parent.StreamID)
		first.ContentType = "video/mp4"
		first.Description = "A film"
		first.Rank = 1
		m1Save(t, session, "Attachment", &first)

		media := streamMediaAttachments(site.factory, session, &parent)
		require.Len(t, media, 2)
		require.Equal(t, first.AttachmentID.Hex(), media[0].ID)
		require.Equal(t, "video", media[0].Type)
		require.Equal(t, "A film", media[0].Description)
		require.Equal(t, second.AttachmentID.Hex(), media[1].ID)
		require.Equal(t, "image", media[1].Type)

		require.Equal(t, []object.MediaAttachment{}, streamMediaAttachments(site.factory, session, &reply), "a post with none gets an empty list")
	})

	t.Run("a failed media lookup yields an empty list", func(t *testing.T) {
		require.Equal(t, []object.MediaAttachment{}, streamMediaAttachments(site.factory, site.deadSession(t), &parent))
	})

	t.Run("the caller's like, boost and bookmark are marked", func(t *testing.T) {

		like := model.NewResponse()
		like.UserID = bob.UserID
		like.Object = parent.URL
		like.Type = vocab.ActivityTypeLike
		m1Save(t, session, "Response", &like)

		boost := model.NewResponse()
		boost.UserID = bob.UserID
		boost.Object = reply.URL
		boost.Type = vocab.ActivityTypeAnnounce
		m1Save(t, session, "Response", &boost)

		dislike := model.NewResponse()
		dislike.UserID = bob.UserID
		dislike.Object = reply.URL
		dislike.Type = vocab.ActivityTypeDislike
		m1Save(t, session, "Response", &dislike)

		require.NoError(t, site.factory.Bookmark().Set(session, bob.UserID, parent.URL))

		statuses := []object.Status{{URI: parent.URL}, {URI: reply.URL}, {URI: ""}, {URI: "https://remote.example/unknown"}}
		markReacted(site.factory, session, bob.UserID, statuses)

		require.True(t, statuses[0].Favourited)
		require.False(t, statuses[0].Reblogged)
		require.False(t, statuses[1].Favourited, "a dislike is not a favourite")
		require.True(t, statuses[1].Reblogged)
		require.False(t, statuses[2].Favourited || statuses[2].Reblogged, "a status with no address matches nothing")
		require.False(t, statuses[3].Favourited || statuses[3].Reblogged)

		// The same statuses show nothing for a User who never reacted
		markReacted(site.factory, session, alice.UserID, statuses)
		require.False(t, statuses[0].Favourited, "an earlier mark is cleared for a User with no reaction")
		require.False(t, statuses[1].Reblogged)

		status := reactedStatus(site.factory, session, m1Auth(bob), &parent)
		require.True(t, status.Favourited)
		require.False(t, status.Reblogged)
		require.True(t, status.Bookmarked)

		status = reactedStatus(site.factory, session, m1Auth(alice), &parent)
		require.False(t, status.Favourited || status.Reblogged || status.Bookmarked)
	})

	t.Run("markReacted leaves the statuses alone when the lookup fails, and accepts none", func(t *testing.T) {
		statuses := []object.Status{{URI: parent.URL, Favourited: true, Reblogged: true}}
		markReacted(site.factory, site.deadSession(t), bob.UserID, statuses)
		require.True(t, statuses[0].Favourited && statuses[0].Reblogged)

		markReacted(site.factory, session, bob.UserID, nil)
		markReacted(site.factory, session, bob.UserID, []object.Status{})
	})
}

// TestTootUser covers the account conversions that count a User's posts
func TestTootUser(t *testing.T) {

	site := m1NewSite(t)
	session := site.session(t)
	alice := site.user(t, "alice")
	bob := site.user(t, "bob")

	t.Run("a User with no posts has no count and no last post date", func(t *testing.T) {
		account := tootUser(site.factory, session, m1Auth(bob), &alice)
		require.Equal(t, alice.UserID.Hex(), account.ID)
		require.Equal(t, "alice", account.Username)
		require.Equal(t, "alice", account.Acct)
		require.Equal(t, alice.ProfileURL, account.URL)
		require.Zero(t, account.StatusesCount)
		require.Empty(t, account.LastStatusAt)
		require.Nil(t, account.Source)
	})

	site.post(t, alice, "One", "")
	site.post(t, alice, "Two", "")

	t.Run("posts are counted for a stranger, the owner and an anonymous caller alike", func(t *testing.T) {
		today := time.Now().UTC().Format("2006-01-02")

		for _, auth := range []model.Authorization{m1Auth(bob), m1Auth(alice), {}} {
			account := tootUser(site.factory, session, auth, &alice)
			require.Equal(t, 2, account.StatusesCount)
			require.Equal(t, today, account.LastStatusAt)
		}
	})

	t.Run("a failed count leaves the account without one", func(t *testing.T) {
		account := tootUser(site.factory, site.deadSession(t), m1Auth(bob), &alice)
		require.Equal(t, alice.UserID.Hex(), account.ID)
		require.Zero(t, account.StatusesCount)
		require.Empty(t, account.LastStatusAt)
	})

	t.Run("the credential account adds the editable source", func(t *testing.T) {
		alice.StatusMessage = "Plain text bio"
		alice.Links = append(alice.Links, model.PersonLink{Name: "Site", ProfileURL: "https://alice.example"})

		account := tootCredentialUser(site.factory, session, m1Auth(alice), &alice)
		require.NotNil(t, account.Source)
		require.Equal(t, "Plain text bio", account.Source.Note)
		require.Equal(t, "public", account.Source.Privacy)
		require.Equal(t, alice.TootSourceFields(), account.Source.Fields)
		require.Len(t, account.Source.Fields, 1)
		require.Equal(t, 2, account.StatusesCount)
	})
}

// FuzzPageLimit confirms every limit lands inside Mastodon's range
func FuzzPageLimit(f *testing.F) {

	for _, seed := range []int64{0, -1, 1, 20, 40, 41, math.MaxInt64, math.MinInt64} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, limit int64) {
		result := pageLimit(limit)
		require.GreaterOrEqual(t, result, int64(1))
		require.LessOrEqual(t, result, int64(40))
		require.Equal(t, result, pageLimit(result), "a clamped limit is already in range")
	})
}

// FuzzCursorValue confirms a cursor is used only when it is a number or a resolvable ObjectID
func FuzzCursorValue(f *testing.F) {

	for _, seed := range []string{"", "0", "-1", "1792993144292", "9223372036854775808", "not-a-cursor", "6a0000000000000000000001", " 12", "0x10", "١٢٣", "\xff"} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, cursor string) {

		value, ok := cursorValue(cursor, nil)

		if number, err := strconv.ParseInt(cursor, 10, 64); err == nil {
			require.True(t, ok)
			require.Equal(t, number, value)
			return
		}

		require.False(t, ok, "without a resolver only a number is a cursor")
		require.Zero(t, value)

		// A resolver is asked only about a well-formed ObjectID
		_, ok = cursorValue(cursor, func(primitive.ObjectID) (int64, bool) { return 7, true })
		_, err := primitive.ObjectIDFromHex(cursor)
		require.Equal(t, err == nil, ok)
	})
}

// FuzzQueryExpression confirms any cursors build a filter without panicking, and none means no filter
func FuzzQueryExpression(f *testing.F) {

	f.Add("", "", "")
	f.Add("10", "30", "20")
	f.Add("6a0000000000000000000001", "-1", "x")

	f.Fuzz(func(t *testing.T, minID string, maxID string, sinceID string) {

		pager := txn.GetBookmarks{MinID: minID, MaxID: maxID, SinceID: sinceID}
		expression := queryExpression(pager)

		require.Equal(t, minID != "" || maxID != "" || sinceID != "", hasPageCursor(pager))

		if !hasPageCursor(pager) {
			require.Equal(t, exp.All(), expression)
		}
	})
}

// FuzzTagsForStream confirms any Stream address yields one tag per hashtag, or none at all
func FuzzTagsForStream(f *testing.F) {

	f.Add("https://emissary.example/1", "Food")
	f.Add("", "")
	f.Add("http://[::1", "x")
	f.Add("/relative", "café au lait")
	f.Add("mailto:someone@example.com", "\xff")

	f.Fuzz(func(t *testing.T, address string, name string) {

		stream := model.NewStream()
		stream.URL = address
		stream.Tags = model.TagList{{Type: vocab.LinkTypeHashtag, Name: name}}

		tags := tagsForStream(&stream)
		require.NotNil(t, tags)
		require.LessOrEqual(t, len(tags), 1)

		if len(tags) == 1 {
			require.Equal(t, name, tags[0].Name)
			require.Contains(t, tags[0].URL, "/tags/")
		}
	})
}

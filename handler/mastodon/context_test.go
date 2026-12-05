package mastodon

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// testPost returns a Stream with the given address that replies to inReplyTo.
func testPost(url string, inReplyTo string) model.Stream {
	stream := model.NewStream()
	stream.URL = url
	stream.InReplyTo = inReplyTo
	return stream
}

// urlsOf returns the address of each Stream, in order.
func urlsOf(streams []model.Stream) []string {

	result := []string{}

	for _, stream := range streams {
		result = append(result, stream.URL)
	}

	return result
}

// TestFlattenReplies confirms replies come back in thread order, with limits and loops respected
func TestFlattenReplies(t *testing.T) {

	children := map[string][]model.Stream{
		"root": {testPost("a", "root"), testPost("b", "root")},
		"a":    {testPost("c", "a")},
		"c":    {testPost("d", "c")},
	}

	repliesOf := func(url string) []model.Stream { return children[url] }

	require.Equal(t, []string{"a", "c", "d", "b"}, urlsOf(flattenReplies("root", repliesOf, 10, 10)), "each reply is followed by its own replies")
	require.Equal(t, []string{"a", "c"}, urlsOf(flattenReplies("root", repliesOf, 2, 10)), "stops at the limit")
	require.Equal(t, []string{"a", "b"}, urlsOf(flattenReplies("root", repliesOf, 10, 1)), "stops at the maximum depth")
	require.Empty(t, flattenReplies("nobody", repliesOf, 10, 10))

	children["d"] = []model.Stream{testPost("a", "d")}
	require.Equal(t, []string{"a", "c", "d", "b"}, urlsOf(flattenReplies("root", repliesOf, 10, 10)), "a loop back to a seen post is ignored")
}

// TestWalkAncestors confirms parents come back root first, stopping at the first one that is missing
func TestWalkAncestors(t *testing.T) {

	posts := map[string]model.Stream{
		"grandparent": testPost("grandparent", "elsewhere"),
		"parent":      testPost("parent", "grandparent"),
	}

	parentOf := func(url string) *model.Stream {
		if post, found := posts[url]; found {
			return &post
		}
		return nil
	}

	start := testPost("child", "parent")

	require.Equal(t, []string{"grandparent", "parent"}, urlsOf(walkAncestors(&start, parentOf, 10)), "root first, stopping at a parent that is not on this server")
	require.Equal(t, []string{"parent"}, urlsOf(walkAncestors(&start, parentOf, 1)), "stops at the limit")

	orphan := testPost("orphan", "")
	require.Empty(t, walkAncestors(&orphan, parentOf, 10))

	posts["grandparent"] = testPost("grandparent", "child")
	require.Equal(t, []string{"grandparent", "parent"}, urlsOf(walkAncestors(&start, parentOf, 10)), "a loop back to the start is ignored")
}

// TestWalkAncestors_EdgeCases covers the limits and loops that the walk guards against
func TestWalkAncestors_EdgeCases(t *testing.T) {

	// A chain where each post replies to the one numbered below it
	chain := map[string]model.Stream{}
	for index := 1; index <= 5; index++ {
		chain[strconv.Itoa(index)] = testPost(strconv.Itoa(index), strconv.Itoa(index-1))
	}
	chain["0"] = testPost("0", "")

	parentOf := func(url string) *model.Stream {
		if parent, ok := chain[url]; ok {
			return &parent
		}
		return nil
	}

	start := testPost("6", "5")

	require.Equal(t, []string{"0", "1", "2", "3", "4", "5"}, urlsOf(walkAncestors(&start, parentOf, 20)))
	require.Equal(t, []string{"3", "4", "5"}, urlsOf(walkAncestors(&start, parentOf, 3)), "the limit keeps the nearest parents")
	require.Empty(t, walkAncestors(&start, parentOf, 0))
	require.Empty(t, walkAncestors(&start, parentOf, -1))

	t.Run("a post that replies to itself", func(t *testing.T) {
		loop := testPost("self", "self")
		require.Empty(t, walkAncestors(&loop, func(string) *model.Stream { return &loop }, 20))
	})

	t.Run("a parent that names a different address than the one asked for", func(t *testing.T) {

		// The walk remembers the address each parent reports, so this chain ends after one step
		moved := testPost("moved", "elsewhere")
		elsewhere := testPost("start", "moved")
		post := testPost("start", "moved")

		result := walkAncestors(&post, func(url string) *model.Stream {
			if url == "moved" {
				return &moved
			}
			return &elsewhere
		}, 20)

		require.Equal(t, []string{"start", "moved"}, urlsOf(result))
	})

	t.Run("an empty result is a list, never nil", func(t *testing.T) {
		alone := testPost("alone", "")
		require.NotNil(t, walkAncestors(&alone, parentOf, 20))
	})
}

// TestFlattenReplies_EdgeCases covers the limits and loops that the walk guards against
func TestFlattenReplies_EdgeCases(t *testing.T) {

	// Each post has two replies, named by adding a letter
	repliesOf := func(url string) []model.Stream {
		return []model.Stream{testPost(url+"a", url), testPost(url+"b", url)}
	}

	require.Equal(t, []string{"ra", "raa", "rab", "rb", "rba", "rbb"}, urlsOf(flattenReplies("r", repliesOf, 100, 2)))
	require.Equal(t, []string{"ra", "raa", "raaa"}, urlsOf(flattenReplies("r", repliesOf, 3, 20)), "the limit stops the walk mid-branch")
	require.Equal(t, []string{"ra", "rb"}, urlsOf(flattenReplies("r", repliesOf, 100, 1)))
	require.Empty(t, flattenReplies("r", repliesOf, 100, 0))
	require.Empty(t, flattenReplies("r", repliesOf, 0, 20))
	require.Empty(t, flattenReplies("r", repliesOf, -1, 20))
	require.NotNil(t, flattenReplies("r", func(string) []model.Stream { return nil }, 100, 20))

	t.Run("a reply that is its own parent, and a reply listed twice", func(t *testing.T) {
		loop := func(string) []model.Stream {
			return []model.Stream{testPost("r", "r"), testPost("x", "r"), testPost("x", "r")}
		}

		require.Equal(t, []string{"x"}, urlsOf(flattenReplies("r", loop, 100, 20)))
	})
}

// TestGetStatus_Context runs the thread endpoint against one site
func TestGetStatus_Context(t *testing.T) {

	site := m0NewSite(t)
	broken := m0BrokenSite(t)
	handler := GetStatus_Context(site.server)

	alice, aliceAuth := site.user(t, "alice")
	_, bobAuth := site.user(t, "bob")

	// requireEmpty confirms both lists are empty arrays, which apps require in place of null
	requireEmpty := func(t *testing.T, context object.Context) {
		t.Helper()
		require.NotNil(t, context.Ancestors)
		require.NotNil(t, context.Descendants)
		require.Empty(t, context.Ancestors)
		require.Empty(t, context.Descendants)
	}

	t.Run("a host this server does not serve", func(t *testing.T) {
		context, err := handler(aliceAuth, txn.GetStatus_Context{Host: m0UnknownHost, ID: primitive.NewObjectID().Hex()})
		m0RequireMisdirected(t, err)
		requireEmpty(t, context)
	})

	t.Run("a failing database finds no thread, and is not an error", func(t *testing.T) {
		context, err := GetStatus_Context(broken.server)(aliceAuth, txn.GetStatus_Context{Host: broken.host, ID: primitive.NewObjectID().Hex()})
		require.NoError(t, err)
		requireEmpty(t, context)
	})

	t.Run("an ID that names nothing has an empty thread", func(t *testing.T) {
		for _, id := range []string{"", "garbage", primitive.NewObjectID().Hex(), "p_!!!", model.EncodeRemoteStatusID(m0Unreachable)} {
			context, err := handler(aliceAuth, txn.GetStatus_Context{Host: site.host, ID: id})
			require.NoError(t, err, "%q", id)
			requireEmpty(t, context)
		}
	})

	// A thread on this server: Alice's root, Bob's reply, and Alice's reply to that
	root := site.post(t, aliceAuth, "the root")
	site.cacheStatus(t, root)

	middle, err := PostStatus(site.server)(bobAuth, txn.PostStatus{Host: site.host, Status: "the middle", InReplyToID: root.ID})
	require.NoError(t, err)
	site.cacheStatus(t, middle)

	leaf, err := PostStatus(site.server)(aliceAuth, txn.PostStatus{Host: site.host, Status: "the leaf", InReplyToID: middle.ID})
	require.NoError(t, err)

	// check asks for one post's thread and confirms the posts above and below it
	check := func(name string, auth model.Authorization, id string, ancestors []string, descendants []string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			context, err := handler(auth, txn.GetStatus_Context{Host: site.host, ID: id})
			require.NoError(t, err)
			require.Equal(t, ancestors, m0StatusIDs(context.Ancestors))
			require.Equal(t, descendants, m0StatusIDs(context.Descendants))
		})
	}

	check("the root has only descendants, each followed by its own replies", bobAuth, root.ID, []string{}, []string{middle.ID, leaf.ID})
	check("the middle has one of each", bobAuth, middle.ID, []string{root.ID}, []string{leaf.ID})
	check("the leaf has only ancestors, root first", aliceAuth, leaf.ID, []string{root.ID, middle.ID}, []string{})
	check("an anonymous caller reads a public thread", model.Authorization{}, middle.ID, []string{root.ID}, []string{leaf.ID})
	check("the post's address names it too", bobAuth, middle.URI, []string{root.ID}, []string{leaf.ID})

	t.Run("each post in the thread is a whole status", func(t *testing.T) {
		context, err := handler(bobAuth, txn.GetStatus_Context{Host: site.host, ID: middle.ID})
		require.NoError(t, err)

		require.Equal(t, "<p>the root</p>", context.Ancestors[0].Content)
		require.Equal(t, alice.UserID.Hex(), context.Ancestors[0].Account.ID)
		require.Equal(t, "<p>the leaf</p>", context.Descendants[0].Content)
		require.Equal(t, middle.ID, context.Descendants[0].InReplyToID)
		require.Equal(t, bobAuth.UserID.Hex(), context.Descendants[0].InReplyToAccountID)
	})

	t.Run("a draft's thread is refused to anyone who cannot view it", func(t *testing.T) {
		draft := site.m0Draft(t, alice, "secret words")

		context, err := handler(bobAuth, txn.GetStatus_Context{Host: site.host, ID: draft.StreamID.Hex()})
		require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))
		require.Equal(t, "Viewing stream", derp.Message(err))
		requireEmpty(t, context)

		context, err = handler(aliceAuth, txn.GetStatus_Context{Host: site.host, ID: draft.StreamID.Hex()})
		require.NoError(t, err)
		requireEmpty(t, context)
	})

	t.Run("a parent the caller cannot view ends the thread", func(t *testing.T) {
		draft := site.m0Draft(t, alice, "a hidden parent")

		// A published reply to the draft, stored directly so that nothing loads the draft's address
		reply := model.NewStream()
		reply.TemplateID = "outbox-message"
		reply.ParentID = alice.UserID
		reply.AttributedTo = alice.PersonLink()
		reply.SocialRole = "Note"
		reply.URL = site.factory.Host() + "/" + reply.StreamID.Hex()
		reply.InReplyTo = draft.URL
		reply.Content = site.factory.Content().New(model.ContentFormatText, "a reply to a draft")
		site.insert(t, "Stream", &reply)

		context, err := handler(bobAuth, txn.GetStatus_Context{Host: site.host, ID: reply.StreamID.Hex()})
		require.NoError(t, err)
		requireEmpty(t, context)

		// The author sees the draft above it
		context, err = handler(aliceAuth, txn.GetStatus_Context{Host: site.host, ID: reply.StreamID.Hex()})
		require.NoError(t, err)
		require.Equal(t, []string{draft.StreamID.Hex()}, m0StatusIDs(context.Ancestors))
	})

	// A thread on another server, read from the cache: a grandparent, a parent, and the post itself
	ada := site.actor(t, "ada")
	grandparent := site.note(t, "grandparent", ada, "<p>remote grandparent</p>", nil)
	parent := site.note(t, "parent", ada, "<p>remote parent</p>", map[string]any{"inReplyTo": grandparent})
	remote := site.note(t, "remote", ada, "<p>remote post</p>", map[string]any{"inReplyTo": parent})

	t.Run("a post on another server shows the posts it replies to", func(t *testing.T) {
		context, err := handler(aliceAuth, txn.GetStatus_Context{Host: site.host, ID: model.EncodeRemoteStatusID(remote)})
		require.NoError(t, err)
		require.Equal(t, []string{model.EncodeRemoteStatusID(grandparent), model.EncodeRemoteStatusID(parent)}, m0StatusIDs(context.Ancestors))
		require.Equal(t, "<p>remote grandparent</p>", context.Ancestors[0].Content)
		require.Equal(t, model.EncodeRemoteAccountID(ada), context.Ancestors[0].Account.ID)
		require.NotNil(t, context.Descendants)
		require.Empty(t, context.Descendants)
	})

	t.Run("a post in the feed, named by its NewsItem", func(t *testing.T) {
		inFeed := site.newsItem(t, aliceAuth.UserID, remote, ada, 8001, nil)

		context, err := handler(aliceAuth, txn.GetStatus_Context{Host: site.host, ID: inFeed.NewsItemID.Hex()})
		require.NoError(t, err)
		require.Equal(t, []string{model.EncodeRemoteStatusID(grandparent), model.EncodeRemoteStatusID(parent)}, m0StatusIDs(context.Ancestors))

		// Another User's NewsItem names nothing
		context, err = handler(bobAuth, txn.GetStatus_Context{Host: site.host, ID: inFeed.NewsItemID.Hex()})
		require.NoError(t, err)
		requireEmpty(t, context)
	})

	t.Run("a thread that climbs out of this server continues upward on the other one", func(t *testing.T) {
		local, err := PostStatus(site.server)(aliceAuth, txn.PostStatus{Host: site.host, Status: "a local reply", InReplyToID: model.EncodeRemoteStatusID(parent)})
		require.NoError(t, err)

		context, err := handler(bobAuth, txn.GetStatus_Context{Host: site.host, ID: local.ID})
		require.NoError(t, err)
		require.Equal(t, []string{model.EncodeRemoteStatusID(grandparent), model.EncodeRemoteStatusID(parent)}, m0StatusIDs(context.Ancestors))
		require.Empty(t, context.Descendants)

		// The remote parent's thread now shows the local reply below it
		context, err = handler(bobAuth, txn.GetStatus_Context{Host: site.host, ID: model.EncodeRemoteStatusID(parent)})
		require.NoError(t, err)
		require.Equal(t, []string{model.EncodeRemoteStatusID(grandparent)}, m0StatusIDs(context.Ancestors))
		require.Equal(t, []string{local.ID}, m0StatusIDs(context.Descendants))
	})

	t.Run("streamsToStatuses", func(t *testing.T) {
		session := site.session(t)

		empty := streamsToStatuses(site.factory, session, aliceAuth, nil)
		require.NotNil(t, empty)
		require.Empty(t, empty)

		statuses := streamsToStatuses(site.factory, session, aliceAuth, []model.Stream{site.stream(t, root.ID), site.stream(t, leaf.ID)})
		require.Equal(t, []string{root.ID, leaf.ID}, m0StatusIDs(statuses))
		require.False(t, statuses[0].Favourited)
		require.False(t, statuses[0].Bookmarked)

		// A failing database still converts the posts, without the caller's own state
		statuses = streamsToStatuses(broken.factory, broken.session(t), aliceAuth, []model.Stream{site.stream(t, root.ID)})
		require.Equal(t, []string{root.ID}, m0StatusIDs(statuses))
	})
}

// FuzzThreadWalks asserts both walks end, stay within their limit, and never repeat a post, whatever the links
func FuzzThreadWalks(f *testing.F) {

	f.Add([]byte{1, 2, 3, 0}, 20, 20)
	f.Add([]byte{0, 0, 0}, 3, 1)
	f.Add([]byte{1, 0}, -1, 0)
	f.Add([]byte{}, 0, -5)
	f.Add([]byte{255, 254, 1, 1, 1, 2}, 60, 20)

	f.Fuzz(func(t *testing.T, links []byte, limit int, maxDepth int) {

		// RULE: Keep the walk small enough to finish quickly
		if len(links) > 64 || limit > 200 || maxDepth > 30 {
			return
		}

		// Post N replies to the post that links[N] names, so loops and shared parents are common
		name := func(index byte) string { return strconv.Itoa(int(index) % (len(links) + 1)) }

		parentOf := func(url string) *model.Stream {
			index, err := strconv.Atoi(url)
			if err != nil || index >= len(links) {
				return nil
			}
			parent := testPost(url, name(links[index]))
			return &parent
		}

		repliesOf := func(url string) []model.Stream {
			replies := []model.Stream{}
			for index, parent := range links {
				if name(parent) == url {
					replies = append(replies, testPost(strconv.Itoa(index), url))
				}
			}
			return replies
		}

		start := testPost("start", name(0))
		ancestors := walkAncestors(&start, parentOf, limit)
		descendants := flattenReplies("0", repliesOf, limit, maxDepth)

		for _, walked := range [][]model.Stream{ancestors, descendants} {
			require.LessOrEqual(t, len(walked), max(limit, 0))

			seen := map[string]bool{}
			for _, post := range walked {
				require.False(t, seen[post.URL], "post %q is listed twice", post.URL)
				seen[post.URL] = true
			}
		}
	})
}

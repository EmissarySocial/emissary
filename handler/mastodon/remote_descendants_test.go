package mastodon

import (
	"strconv"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/toot/object"
	"github.com/stretchr/testify/require"
)

// node returns a thread entry for a post address and publish time.
func node(url string, published int64) threadNode {
	return threadNode{URL: url, Published: published, Build: func() object.Status { return object.Status{URI: url} }}
}

// nodeURLs returns the address of each thread entry, in order.
func nodeURLs(nodes []threadNode) []string {

	result := []string{}

	for _, item := range nodes {
		result = append(result, item.URL)
	}

	return result
}

// TestFlattenThread_OrdersEachBranchByTime confirms replies come oldest first, each followed by its own replies.
func TestFlattenThread_OrdersEachBranchByTime(t *testing.T) {

	tree := map[string][]threadNode{
		"root":  {node("late", 30), node("early", 10)},
		"early": {node("early-b", 22), node("early-a", 21)},
		"late":  {node("late-a", 31)},
	}

	childrenOf := func(url string) []threadNode { return append([]threadNode{}, tree[url]...) }

	require.Equal(t, []string{"early", "early-a", "early-b", "late", "late-a"}, nodeURLs(flattenThread("root", childrenOf, 60, 20)))
}

// TestFlattenThread_StopsAtLimitsAndLoops covers the post limit, the depth limit, a post listed twice, and a loop back to the root.
func TestFlattenThread_StopsAtLimitsAndLoops(t *testing.T) {

	tree := map[string][]threadNode{
		"root": {node("a", 1), node("b", 2), node("c", 3)},
		"a":    {node("a1", 4)},
		"a1":   {node("a2", 5)},
	}

	childrenOf := func(url string) []threadNode { return append([]threadNode{}, tree[url]...) }

	require.Equal(t, []string{"a", "a1"}, nodeURLs(flattenThread("root", childrenOf, 2, 20)), "limit counts every post")
	require.Equal(t, []string{"a", "a1", "b", "c"}, nodeURLs(flattenThread("root", childrenOf, 60, 2)), "depth 2 reaches replies to replies, no deeper")

	repeats := map[string][]threadNode{
		"root": {node("a", 1), node("b", 2)},
		"a":    {node("shared", 3), node("root", 4)},
		"b":    {node("shared", 5)},
	}

	repeatsOf := func(url string) []threadNode { return append([]threadNode{}, repeats[url]...) }

	require.Equal(t, []string{"a", "shared", "b"}, nodeURLs(flattenThread("root", repeatsOf, 60, 20)), "a post is shown once, and the root never reappears")
	require.Empty(t, flattenThread("nobody", repeatsOf, 60, 20))
}

// TestConversationCandidates_ReadsTheContextCollection confirms the posts a server lists for a conversation are all returned.
func TestConversationCandidates_ReadsTheContextCollection(t *testing.T) {

	client := &fakeClient{documents: map[string]map[string]any{
		"https://a.example.com/contexts/1": {
			"id": "https://a.example.com/contexts/1", "type": "Collection",
			"first": map[string]any{"type": "CollectionPage", "items": []any{"https://a.example.com/p/1", "https://a.example.com/p/2"}, "next": "https://a.example.com/contexts/1?page=2"},
		},
		"https://a.example.com/contexts/1?page=2": {
			"id": "https://a.example.com/contexts/1?page=2", "type": "CollectionPage", "items": []any{"https://b.example.com/p/3"},
		},
		"https://a.example.com/p/1": {"id": "https://a.example.com/p/1", "type": "Note", "context": "https://a.example.com/contexts/1"},
	}}

	post, err := client.Load("https://a.example.com/p/1")
	require.NoError(t, err)

	require.Equal(t, []string{"https://a.example.com/p/1", "https://a.example.com/p/2", "https://b.example.com/p/3"}, conversationCandidates(client, post))
}

// TestThreadCandidates_FallsBackToTheRepliesCollection covers a conversation that cannot be read, using
// Mastodon's replies shape: an empty inline first page that points to the page holding the replies.
func TestThreadCandidates_FallsBackToTheRepliesCollection(t *testing.T) {

	client := &fakeClient{documents: map[string]map[string]any{
		"https://a.example.com/p/1": {
			"id": "https://a.example.com/p/1", "type": "Note",
			"context": "tag:a.example,2026-10-01:objectId=1:objectType=Conversation",
			"replies": "https://a.example.com/p/1/replies",
		},
		"https://a.example.com/p/1/replies": {
			"id": "https://a.example.com/p/1/replies", "type": "Collection",
			"first": map[string]any{"type": "CollectionPage", "next": "https://a.example.com/p/1/replies?page=true", "items": []any{}},
		},
		"https://a.example.com/p/1/replies?page=true": {
			"id": "https://a.example.com/p/1/replies?page=true", "type": "CollectionPage",
			"items": []any{map[string]any{"id": "https://b.example.com/p/2", "type": "Note", "inReplyTo": "https://a.example.com/p/1"}},
		},
		"https://b.example.com/p/2": {"id": "https://b.example.com/p/2", "type": "Note", "inReplyTo": "https://a.example.com/p/1", "replies": "https://b.example.com/p/2/replies"},
		"https://b.example.com/p/2/replies": {
			"id": "https://b.example.com/p/2/replies", "type": "Collection",
			"first": map[string]any{"type": "CollectionPage", "items": []any{"https://c.example.com/p/3"}},
		},
		"https://c.example.com/p/3": {"id": "https://c.example.com/p/3", "type": "Note", "inReplyTo": "https://b.example.com/p/2"},
	}}

	post, err := client.Load("https://a.example.com/p/1")
	require.NoError(t, err)

	require.Equal(t, []string{"https://b.example.com/p/2", "https://c.example.com/p/3"}, threadCandidates(client, post), "replies, then the reply's own replies")
}

// TestThreadCandidates_PrefersTheConversationWhenItListsPosts confirms the context collection wins over walking replies.
func TestThreadCandidates_PrefersTheConversationWhenItListsPosts(t *testing.T) {

	client := &fakeClient{documents: map[string]map[string]any{
		"https://a.example.com/p/1": {"id": "https://a.example.com/p/1", "type": "Note", "context": "https://a.example.com/contexts/1", "replies": "https://a.example.com/p/1/replies"},
		"https://a.example.com/contexts/1": {
			"id": "https://a.example.com/contexts/1", "type": "Collection",
			"first": map[string]any{"type": "CollectionPage", "items": []any{"https://a.example.com/p/1", "https://a.example.com/p/2"}},
		},
	}}

	post, err := client.Load("https://a.example.com/p/1")
	require.NoError(t, err)

	require.Equal(t, []string{"https://a.example.com/p/1", "https://a.example.com/p/2"}, threadCandidates(client, post))
}

// TestLoadThreadDocuments_LeavesOutWhatCannotBeRead confirms an unreadable post is dropped and the rest are kept.
func TestLoadThreadDocuments_LeavesOutWhatCannotBeRead(t *testing.T) {

	client := &fakeClient{documents: map[string]map[string]any{
		"https://a.example.com/p/1": {"id": "https://a.example.com/p/1", "type": "Note"},
		"https://a.example.com/p/3": {"id": "https://a.example.com/p/3", "type": "Note"},
	}}

	documents := loadThreadDocuments(client, []string{"https://a.example.com/p/1", "https://a.example.com/p/2", "https://a.example.com/p/3"})

	require.Len(t, documents, 2)
	require.Contains(t, documents, "https://a.example.com/p/1")
	require.Contains(t, documents, "https://a.example.com/p/3")
	require.NotContains(t, documents, "https://a.example.com/p/2")
}

// TestThreadCandidates_NothingToRead covers posts whose conversation and replies cannot be used
func TestThreadCandidates_NothingToRead(t *testing.T) {

	const postURL = "https://a.example.com/p/1"

	// check builds a post from its properties and compares the candidates found for it
	check := func(name string, properties map[string]any, documents map[string]map[string]any, expected []string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {

			client := &fakeClient{documents: documents}
			properties["id"] = postURL
			properties["type"] = "Note"
			post := streams.NewDocument(properties, streams.WithClient(client))

			require.Equal(t, expected, threadCandidates(client, post))
		})
	}

	check("a post with neither has no candidates", map[string]any{}, nil, []string{})

	check("a conversation address that is not a web address is not read",
		map[string]any{"context": "javascript:alert(1)"}, nil, []string{})

	check("a conversation that cannot be loaded falls back to no replies",
		map[string]any{"context": "https://a.example.com/contexts/gone"}, nil, []string{})

	check("a conversation that lists only the post itself falls back to the replies",
		map[string]any{"context": "https://a.example.com/contexts/1", "replies": "https://a.example.com/p/1/replies"},
		map[string]map[string]any{
			"https://a.example.com/contexts/1":  {"id": "https://a.example.com/contexts/1", "type": "Collection", "items": []any{postURL}},
			"https://a.example.com/p/1/replies": {"id": "https://a.example.com/p/1/replies", "type": "Collection", "items": []any{"https://b.example.com/p/2"}},
		},
		[]string{"https://b.example.com/p/2"})

	check("conversation items with no address are skipped",
		map[string]any{"context": "https://a.example.com/contexts/1"},
		map[string]map[string]any{
			"https://a.example.com/contexts/1": {"id": "https://a.example.com/contexts/1", "type": "Collection", "items": []any{
				map[string]any{"type": "Note"}, "https://b.example.com/p/2", "", "https://b.example.com/p/3",
			}},
		},
		[]string{"https://b.example.com/p/2", "https://b.example.com/p/3"})

	check("a replies collection that cannot be loaded gives nothing",
		map[string]any{"replies": "https://a.example.com/p/1/replies"}, nil, []string{})

	check("replies with no address, repeats, and the post itself are skipped",
		map[string]any{"replies": map[string]any{"type": "Collection", "items": []any{
			map[string]any{"type": "Note"}, "https://b.example.com/p/2", "https://b.example.com/p/2", postURL,
		}}},
		nil,
		[]string{"https://b.example.com/p/2"})
}

// TestReplyCandidates_StopsAtItsLimits confirms the walk ends at the depth and candidate limits
func TestReplyCandidates_StopsAtItsLimits(t *testing.T) {

	t.Run("replies are followed four levels deep and no further", func(t *testing.T) {

		documents := map[string]map[string]any{}

		for level := range 8 {
			address := "https://a.example.com/p/" + strconv.Itoa(level)
			documents[address] = map[string]any{"id": address, "type": "Note", "replies": map[string]any{"type": "Collection", "items": []any{"https://a.example.com/p/" + strconv.Itoa(level+1)}}}
		}

		client := &fakeClient{documents: documents}
		post, err := client.Load("https://a.example.com/p/0")
		require.NoError(t, err)

		require.Equal(t, []string{
			"https://a.example.com/p/1", "https://a.example.com/p/2", "https://a.example.com/p/3", "https://a.example.com/p/4",
		}, replyCandidates(client, post))
	})

	t.Run("no more than a hundred candidates are read", func(t *testing.T) {

		wide := func(prefix string, count int) []any {
			items := make([]any, count)
			for index := range items {
				items[index] = "https://a.example.com/" + prefix + "/" + strconv.Itoa(index)
			}
			return items
		}

		client := &fakeClient{documents: map[string]map[string]any{
			"https://a.example.com/p/0":     {"id": "https://a.example.com/p/0", "type": "Note", "replies": map[string]any{"type": "Collection", "items": wide("first", 70)}},
			"https://a.example.com/first/0": {"id": "https://a.example.com/first/0", "type": "Note", "replies": map[string]any{"type": "Collection", "items": wide("second", 70)}},
		}}

		post, err := client.Load("https://a.example.com/p/0")
		require.NoError(t, err)

		candidates := replyCandidates(client, post)
		require.Len(t, candidates, threadMaxCandidates)
		require.Equal(t, "https://a.example.com/first/69", candidates[69])
		require.Equal(t, "https://a.example.com/second/29", candidates[99])
	})

	t.Run("a nil post has no candidates", func(t *testing.T) {
		require.Empty(t, replyCandidates(&fakeClient{}, streams.NilDocument()))
		require.Empty(t, threadCandidates(&fakeClient{}, streams.NilDocument()))
	})
}

// TestLoadThreadDocuments_Many confirms a long list is fetched in full, and an empty one yields nothing
func TestLoadThreadDocuments_Many(t *testing.T) {

	documents := map[string]map[string]any{}
	addresses := []string{}

	for index := range 50 {
		address := "https://a.example.com/p/" + strconv.Itoa(index)
		documents[address] = map[string]any{"id": address, "type": "Note"}
		addresses = append(addresses, address, address+"/missing")
	}

	loaded := loadThreadDocuments(&fakeClient{documents: documents}, addresses)
	require.Len(t, loaded, 50)
	require.Equal(t, "https://a.example.com/p/49", loaded["https://a.example.com/p/49"].ID())

	require.Empty(t, loadThreadDocuments(&fakeClient{}, nil))

	// A client that panics loses that one post, not the request
	require.Empty(t, loadThreadDocuments(&panickingClient{}, []string{"https://a.example.com/p/1"}))
}

// TestRemoteDescendantsOf lists the replies under a remote post, from other servers and from this one
func TestRemoteDescendantsOf(t *testing.T) {

	site := m1NewSite(t)
	session := site.session(t)
	alice := site.user(t, "alice")
	bob := site.user(t, "bob")

	const (
		amyURL   = "https://a.example/users/amy"
		rootURL  = "https://a.example/notes/root"
		firstURL = "https://b.example/notes/first"
		lateURL  = "https://b.example/notes/late"
		deepURL  = "https://c.example/notes/deep"
		strayURL = "https://c.example/notes/stray"
	)

	client := &fakeClient{documents: map[string]map[string]any{
		amyURL:  {"id": amyURL, "type": "Person", "preferredUsername": "amy", "name": "Amy", "url": "https://a.example/@amy"},
		rootURL: {"id": rootURL, "type": "Note", "attributedTo": amyURL, "content": "<p>root</p>", "context": "https://a.example/contexts/1"},
		"https://a.example/contexts/1": {"id": "https://a.example/contexts/1", "type": "Collection", "items": []any{
			rootURL, lateURL, firstURL, deepURL, strayURL, "https://gone.example/notes/unreadable",
		}},
		firstURL: {"id": firstURL, "type": "Note", "attributedTo": amyURL, "content": "<p>first</p>", "inReplyTo": rootURL, "published": "2026-01-01T00:00:00Z"},
		lateURL:  {"id": lateURL, "type": "Note", "attributedTo": "https://gone.example/users/x", "content": "<p>late</p>", "inReplyTo": rootURL, "published": "2026-03-01T00:00:00Z"},
		deepURL:  {"id": deepURL, "type": "Note", "attributedTo": amyURL, "content": "<p>deep</p>", "inReplyTo": firstURL, "published": "2026-02-01T00:00:00Z"},
		strayURL: {"id": strayURL, "type": "Note", "attributedTo": amyURL, "content": "<p>stray</p>", "inReplyTo": "https://elsewhere.example/notes/other", "published": "2026-01-15T00:00:00Z"},
	}}

	root, err := client.Load(rootURL)
	require.NoError(t, err)

	t.Run("remote replies are listed in thread order, and posts outside the thread are left out", func(t *testing.T) {
		statuses := remoteDescendantsOf(client, site.factory, session, m1Auth(bob), root)
		require.Equal(t, []string{firstURL, deepURL, lateURL}, uris(statuses))

		require.Equal(t, "<p>first</p>", statuses[0].Content)
		require.Equal(t, "Amy", statuses[0].Account.DisplayName)
		require.Equal(t, model.EncodeRemoteStatusID(rootURL), statuses[0].InReplyToID)
		require.Equal(t, model.EncodeRemoteAccountID(amyURL), statuses[0].InReplyToAccountID)
		require.Equal(t, model.EncodeRemoteStatusID(firstURL), statuses[1].InReplyToID)
		require.Equal(t, "x", statuses[2].Account.Username, "an author who cannot be read is shown by address")
	})

	// Two replies written on this server: one to the root, one to a remote reply
	_, localReply := site.reply(t, alice, "A local reply to the root", rootURL)
	_, localDeep := site.reply(t, bob, "A local reply to the deep post", deepURL)

	t.Run("replies written here sit alongside the remote ones", func(t *testing.T) {
		statuses := remoteDescendantsOf(client, site.factory, session, m1Auth(bob), root)
		require.Equal(t, []string{firstURL, deepURL, localDeep.URL, lateURL, localReply.URL}, uris(statuses))

		require.Equal(t, localDeep.StreamID.Hex(), statuses[2].ID)
		require.Equal(t, bob.UserID.Hex(), statuses[2].Account.ID)
		require.Equal(t, model.EncodeRemoteStatusID(deepURL), statuses[2].InReplyToID)
	})

	t.Run("the caller's reactions and bookmarks are marked", func(t *testing.T) {
		like := model.NewResponse()
		like.UserID = bob.UserID
		like.Object = deepURL
		like.Type = vocab.ActivityTypeLike
		m1Save(t, session, "Response", &like)
		require.NoError(t, site.factory.Bookmark().Set(session, bob.UserID, localReply.URL))

		statuses := remoteDescendantsOf(client, site.factory, session, m1Auth(bob), root)
		require.True(t, statuses[1].Favourited)
		require.True(t, statuses[4].Bookmarked)
		require.False(t, statuses[0].Favourited || statuses[0].Bookmarked)
	})

	t.Run("a failing database leaves only the remote replies", func(t *testing.T) {
		statuses := remoteDescendantsOf(client, site.factory, site.deadSession(t), m1Auth(bob), root)
		require.Equal(t, []string{firstURL, deepURL, lateURL}, uris(statuses))
	})

	t.Run("a post with no replies anywhere has no descendants", func(t *testing.T) {
		lonely := streams.NewDocument(map[string]any{"id": "https://a.example/notes/lonely", "type": "Note"}, streams.WithClient(client))
		require.Equal(t, []object.Status{}, remoteDescendantsOf(client, site.factory, session, m1Auth(bob), lonely))
		require.Equal(t, []object.Status{}, remoteDescendantsOf(client, site.factory, session, m1Auth(bob), streams.NilDocument()))
	})
}

// FuzzFlattenThread confirms any reply graph flattens without repeats, within its limit, and never lists the root
func FuzzFlattenThread(f *testing.F) {

	f.Add("root>a,root>b,a>c,c>root,b>a", 10, 5)
	f.Add("", 0, 0)
	f.Add("root>root", 5, 5)
	f.Add("root>a,a>b,b>c,c>d", 100, 2)
	f.Add("root>a,root>a,root>a", -1, -1)

	f.Fuzz(func(t *testing.T, edges string, limit int, maxDepth int) {

		// Depth is the recursion depth, so keep it to what the handlers use
		if maxDepth > 64 {
			t.Skip()
		}

		children := map[string][]threadNode{}

		for index, edge := range strings.Split(edges, ",") {
			if parent, child, found := strings.Cut(edge, ">"); found {
				children[parent] = append(children[parent], node(child, int64(index)))
			}
		}

		result := flattenThread("root", func(url string) []threadNode { return append([]threadNode{}, children[url]...) }, limit, maxDepth)

		require.LessOrEqual(t, len(result), max(limit, 0))

		seen := map[string]bool{"root": true}

		for _, entry := range result {
			require.False(t, seen[entry.URL], "a post is listed once, and the root never")
			seen[entry.URL] = true
		}
	})
}

package mastodon

import (
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/toot/object"
	"github.com/stretchr/testify/require"
)

// stepper builds a walkThread step from a table of post -> parent, recording each address it is asked for.
func stepper(parents map[string]string, asked *[]string) func(string) (object.Status, string, bool) {

	return func(url string) (object.Status, string, bool) {

		*asked = append(*asked, url)
		parent, found := parents[url]

		if !found {
			return object.Status{}, "", false
		}

		return object.Status{URI: url}, parent, true
	}
}

// uris returns the address of each Status, in order.
func uris(statuses []object.Status) []string {

	result := []string{}

	for _, status := range statuses {
		result = append(result, status.URI)
	}

	return result
}

// TestWalkThread_ListsAncestorsOldestFirst confirms a chain comes back with the root first.
func TestWalkThread_ListsAncestorsOldestFirst(t *testing.T) {

	asked := []string{}
	parents := map[string]string{"c": "b", "b": "a", "a": ""}

	require.Equal(t, []string{"a", "b", "c"}, uris(walkThread("c", 20, stepper(parents, &asked))))
	require.Equal(t, []string{"c", "b", "a"}, asked, "it climbs one post at a time")
}

// TestWalkThread_StopsWhereItShould covers a depth limit, an unreadable post, a loop, and no starting post.
func TestWalkThread_StopsWhereItShould(t *testing.T) {

	asked := []string{}

	long := map[string]string{"e": "d", "d": "c", "c": "b", "b": "a", "a": ""}
	require.Equal(t, []string{"d", "e"}, uris(walkThread("e", 2, stepper(long, &asked))), "only the nearest posts, still oldest first")

	asked = []string{}
	gap := map[string]string{"c": "b", "b": "missing"}
	require.Equal(t, []string{"b", "c"}, uris(walkThread("c", 20, stepper(gap, &asked))), "an unreadable parent ends the thread without losing what was read")

	asked = []string{}
	loop := map[string]string{"a": "b", "b": "a"}
	require.Equal(t, []string{"b", "a"}, uris(walkThread("a", 20, stepper(loop, &asked))), "a post that replies to itself is visited once")
	require.Len(t, asked, 2)

	asked = []string{}
	require.Empty(t, walkThread("", 20, stepper(nil, &asked)))
	require.Empty(t, asked, "no starting address means nothing is fetched")

	require.Empty(t, walkThread("x", 20, stepper(map[string]string{}, &asked)), "an unreadable first post gives an empty thread, not an error")
}

// TestDocumentAuthorURL covers attributedTo, the actor fallback, and neither.
func TestDocumentAuthorURL(t *testing.T) {

	byAttribution := streams.NewDocument(map[string]any{"type": "Note", "id": "https://example.com/n/1", "attributedTo": "https://example.com/users/ben", "actor": "https://example.com/users/other"})
	require.Equal(t, "https://example.com/users/ben", documentAuthorURL(byAttribution))

	byActor := streams.NewDocument(map[string]any{"type": "Note", "id": "https://example.com/n/2", "actor": "https://example.com/users/amy"})
	require.Equal(t, "https://example.com/users/amy", documentAuthorURL(byActor))

	neither := streams.NewDocument(map[string]any{"type": "Note", "id": "https://example.com/n/3"})
	require.Equal(t, "", documentAuthorURL(neither))
}

// m1CountingClient wraps a fakeClient and counts how often each address is loaded
type m1CountingClient struct {
	fakeClient
	mutex sync.Mutex
	loads map[string]int
}

// Load counts the request, then answers as the fakeClient does
func (client *m1CountingClient) Load(uri string, options ...any) (streams.Document, error) {

	client.mutex.Lock()
	client.loads[uri]++
	client.mutex.Unlock()

	return client.fakeClient.Load(uri, options...)
}

// TestDocumentAuthorURL_OddShapes confirms the author is read from whatever shape the document uses
func TestDocumentAuthorURL_OddShapes(t *testing.T) {

	check := func(name string, value map[string]any, expected string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, expected, documentAuthorURL(streams.NewDocument(value)))
		})
	}

	check("an empty document has no author", map[string]any{}, "")
	check("an embedded author is read by its ID", map[string]any{"attributedTo": map[string]any{"id": "https://a.example/users/amy", "type": "Person"}}, "https://a.example/users/amy")
	check("the first of several authors is used", map[string]any{"attributedTo": []any{"https://a.example/users/amy", "https://b.example/users/bo"}}, "https://a.example/users/amy")
	check("an empty attributedTo falls back to the actor", map[string]any{"attributedTo": "", "actor": "https://a.example/users/amy"}, "https://a.example/users/amy")
	check("a number is not an author", map[string]any{"attributedTo": 42}, "")

	require.Empty(t, documentAuthorURL(streams.NilDocument()))
}

// TestRemoteThread covers the thread helpers that read the database: remoteReplyIDs, applyRemoteReply,
// accountForActor and remoteAncestorsOf
func TestRemoteThread(t *testing.T) {

	site := m1NewSite(t)
	session := site.session(t)
	alice := site.user(t, "alice")
	bob := site.user(t, "bob")

	_, local := site.post(t, alice, "A local post at the top of a thread", "")
	hidden := m1HiddenArticle(t, site, alice)

	const (
		amyURL      = "https://a.example/users/amy"
		rootURL     = "https://a.example/notes/root"
		childURL    = "https://a.example/notes/child"
		orphanURL   = "https://a.example/notes/orphan"
		authorless  = "https://a.example/notes/authorless"
		replyToMiss = "https://a.example/notes/reply-to-missing"
		loopA       = "https://a.example/notes/loop-a"
		loopB       = "https://a.example/notes/loop-b"
	)

	client := &m1CountingClient{loads: map[string]int{}, fakeClient: fakeClient{documents: map[string]map[string]any{
		amyURL:      {"id": amyURL, "type": "Person", "preferredUsername": "amy", "name": "Amy", "url": "https://a.example/@amy"},
		rootURL:     {"id": rootURL, "type": "Note", "attributedTo": amyURL, "content": "<p>root</p>", "inReplyTo": local.URL},
		childURL:    {"id": childURL, "type": "Note", "attributedTo": amyURL, "content": "<p>child</p>", "inReplyTo": rootURL},
		orphanURL:   {"id": orphanURL, "type": "Note", "attributedTo": "https://gone.example/users/x", "content": "<p>orphan</p>"},
		authorless:  {"id": authorless, "type": "Note", "content": "<p>nobody wrote this</p>"},
		replyToMiss: {"id": replyToMiss, "type": "Note", "attributedTo": amyURL, "content": "<p>reply</p>", "inReplyTo": "https://gone.example/notes/1"},
		loopA:       {"id": loopA, "type": "Note", "attributedTo": amyURL, "content": "<p>a</p>", "inReplyTo": loopB},
		loopB:       {"id": loopB, "type": "Note", "attributedTo": amyURL, "content": "<p>b</p>", "inReplyTo": loopA},
	}}}

	// load returns one of the client's documents
	load := func(t *testing.T, address string) streams.Document {
		t.Helper()
		document, err := client.Load(address)
		require.NoError(t, err)
		return document
	}

	// reply returns a document that replies to an address
	reply := func(parentURL any) streams.Document {
		return streams.NewDocument(map[string]any{"id": "https://a.example/notes/x", "type": "Note", "inReplyTo": parentURL}, streams.WithClient(client))
	}

	t.Run("a post that replies to nothing has no reply IDs", func(t *testing.T) {
		statusID, accountID := remoteReplyIDs(client, site.factory, session, load(t, orphanURL))
		require.Empty(t, statusID)
		require.Empty(t, accountID)

		statusID, accountID = remoteReplyIDs(client, site.factory, session, reply(""))
		require.Empty(t, statusID)
		require.Empty(t, accountID)
	})

	t.Run("a reply to a post on this server names the Stream and its author", func(t *testing.T) {
		statusID, accountID := remoteReplyIDs(client, site.factory, session, load(t, rootURL))
		require.Equal(t, local.StreamID.Hex(), statusID)
		require.Equal(t, alice.UserID.Hex(), accountID)
	})

	t.Run("a reply to a post elsewhere names the encoded post and its author's account", func(t *testing.T) {
		statusID, accountID := remoteReplyIDs(client, site.factory, session, load(t, childURL))
		require.Equal(t, model.EncodeRemoteStatusID(rootURL), statusID)
		require.Equal(t, model.EncodeRemoteAccountID(amyURL), accountID)
	})

	t.Run("a reply to a post written by a User here names that User", func(t *testing.T) {
		client.documents["https://a.example/notes/by-bob"] = map[string]any{"id": "https://a.example/notes/by-bob", "type": "Note", "attributedTo": bob.ProfileURL}

		statusID, accountID := remoteReplyIDs(client, site.factory, session, reply("https://a.example/notes/by-bob"))
		require.Equal(t, model.EncodeRemoteStatusID("https://a.example/notes/by-bob"), statusID)
		require.Equal(t, bob.UserID.Hex(), accountID)
	})

	t.Run("a parent that cannot be read, or has no author, gives the status ID alone", func(t *testing.T) {
		statusID, accountID := remoteReplyIDs(client, site.factory, session, load(t, replyToMiss))
		require.Equal(t, model.EncodeRemoteStatusID("https://gone.example/notes/1"), statusID)
		require.Empty(t, accountID)

		statusID, accountID = remoteReplyIDs(client, site.factory, session, reply(authorless))
		require.Equal(t, model.EncodeRemoteStatusID(authorless), statusID)
		require.Empty(t, accountID)
	})

	t.Run("applyRemoteReply writes both IDs onto the status", func(t *testing.T) {
		status := object.Status{InReplyToID: "stale", InReplyToAccountID: "stale"}
		applyRemoteReply(&status, client, site.factory, session, load(t, childURL))
		require.Equal(t, model.EncodeRemoteStatusID(rootURL), status.InReplyToID)
		require.Equal(t, model.EncodeRemoteAccountID(amyURL), status.InReplyToAccountID)

		applyRemoteReply(&status, client, site.factory, session, load(t, orphanURL))
		require.Empty(t, status.InReplyToID, "a post that replies to nothing clears them")
		require.Empty(t, status.InReplyToAccountID)
	})

	t.Run("accountForActor prefers a User here, then the fetched actor, then the bare address", func(t *testing.T) {
		accounts := newAccountMemo()

		account := accountForActor(client, site.factory, session, m1Auth(bob), alice.ProfileURL, accounts)
		require.Equal(t, alice.UserID.Hex(), account.ID)
		require.Equal(t, 1, account.StatusesCount)

		account = accountForActor(client, site.factory, session, m1Auth(bob), amyURL, accounts)
		require.Equal(t, model.EncodeRemoteAccountID(amyURL), account.ID)
		require.Equal(t, "Amy", account.DisplayName)
		require.Equal(t, "amy@a.example", account.Acct)

		account = accountForActor(client, site.factory, session, m1Auth(bob), "https://gone.example/users/x", accounts)
		require.Equal(t, model.EncodeRemoteAccountID("https://gone.example/users/x"), account.ID)
		require.Equal(t, "x", account.Username)

		account = accountForActor(client, site.factory, session, m1Auth(bob), "", accounts)
		require.Equal(t, model.EncodeRemoteAccountID(""), account.ID, "an empty address still yields an account")
	})

	t.Run("accountForActor looks each address up once per request", func(t *testing.T) {
		accounts := newAccountMemo()
		before := client.loads[amyURL]

		for range 5 {
			accountForActor(client, site.factory, session, m1Auth(bob), amyURL, accounts)
		}

		require.Equal(t, before+1, client.loads[amyURL])
	})

	t.Run("ancestors are listed oldest first, across servers, ending at the local post", func(t *testing.T) {
		statuses := remoteAncestorsOf(client, site.factory, session, m1Auth(bob), childURL)
		require.Equal(t, []string{local.URL, rootURL, childURL}, uris(statuses))

		require.Equal(t, local.StreamID.Hex(), statuses[0].ID)
		require.Equal(t, "<p>root</p>", statuses[1].Content)
		require.Equal(t, local.StreamID.Hex(), statuses[1].InReplyToID)
		require.Equal(t, alice.UserID.Hex(), statuses[1].InReplyToAccountID)
		require.Equal(t, "Amy", statuses[2].Account.DisplayName)
		require.Equal(t, model.EncodeRemoteStatusID(rootURL), statuses[2].InReplyToID)
	})

	t.Run("the caller's own reactions and bookmarks are marked on the ancestors", func(t *testing.T) {
		like := model.NewResponse()
		like.UserID = bob.UserID
		like.Object = rootURL
		like.Type = vocab.ActivityTypeLike
		m1Save(t, session, "Response", &like)
		require.NoError(t, site.factory.Bookmark().Set(session, bob.UserID, childURL))

		statuses := remoteAncestorsOf(client, site.factory, session, m1Auth(bob), childURL)
		require.Len(t, statuses, 3)
		require.False(t, statuses[0].Favourited)
		require.True(t, statuses[1].Favourited)
		require.True(t, statuses[2].Bookmarked)

		statuses = remoteAncestorsOf(client, site.factory, session, m1Auth(alice), childURL)
		require.False(t, statuses[1].Favourited, "another caller sees none of them")
		require.False(t, statuses[2].Bookmarked)
	})

	t.Run("the walk stops at a post the caller may not view, one that cannot be read, and a loop", func(t *testing.T) {
		client.documents["https://a.example/notes/under-hidden"] = map[string]any{"id": "https://a.example/notes/under-hidden", "type": "Note", "attributedTo": amyURL, "inReplyTo": hidden.URL}

		statuses := remoteAncestorsOf(client, site.factory, session, m1Auth(bob), "https://a.example/notes/under-hidden")
		require.Equal(t, []string{"https://a.example/notes/under-hidden"}, uris(statuses), "the hidden article is left out")

		statuses = remoteAncestorsOf(client, site.factory, session, m1Auth(alice), "https://a.example/notes/under-hidden")
		require.Equal(t, []string{hidden.URL, "https://a.example/notes/under-hidden"}, uris(statuses), "its author sees it")

		require.Equal(t, []string{replyToMiss}, uris(remoteAncestorsOf(client, site.factory, session, m1Auth(bob), replyToMiss)))
		require.Equal(t, []string{loopB, loopA}, uris(remoteAncestorsOf(client, site.factory, session, m1Auth(bob), loopA)))
	})

	t.Run("an address that names nothing has no ancestors", func(t *testing.T) {
		for _, address := range []string{"", "https://gone.example/notes/1", "not a url", hidden.URL} {
			statuses := remoteAncestorsOf(client, site.factory, session, m1Auth(bob), address)
			require.Equal(t, []object.Status{}, statuses, "%q", address)
		}
	})

	t.Run("the walk stops at the ancestor limit", func(t *testing.T) {
		for index := range 30 {
			address := "https://a.example/chain/" + strconv.Itoa(index)
			client.documents[address] = map[string]any{"id": address, "type": "Note", "attributedTo": amyURL, "inReplyTo": "https://a.example/chain/" + strconv.Itoa(index+1)}
		}

		statuses := remoteAncestorsOf(client, site.factory, session, m1Auth(bob), "https://a.example/chain/0")
		require.Len(t, statuses, contextMaxAncestors)
		require.Equal(t, "https://a.example/chain/0", statuses[contextMaxAncestors-1].URI, "the starting post is last")
		require.Equal(t, "https://a.example/chain/19", statuses[0].URI)
	})
}

// FuzzWalkThread confirms a walk over any parent map ends, stays within its limit, and repeats no post
func FuzzWalkThread(f *testing.F) {

	f.Add("a>b,b>c,c>a", "a", 10)
	f.Add("", "", 0)
	f.Add("a>a", "a", 5)
	f.Add("a>b,b>,x>y", "a", -1)
	f.Add("a>b,b>c,c>d,d>e", "a", 2)

	f.Fuzz(func(t *testing.T, edges string, start string, limit int) {

		parents := map[string]string{}

		for _, edge := range strings.Split(edges, ",") {
			if child, parent, found := strings.Cut(edge, ">"); found {
				parents[child] = parent
			}
		}

		statuses := walkThread(start, limit, func(url string) (object.Status, string, bool) {
			parent, known := parents[url]
			return object.Status{URI: url}, parent, known
		})

		require.LessOrEqual(t, len(statuses), max(limit, 0))

		seen := map[string]bool{}

		for _, status := range statuses {
			require.False(t, seen[status.URI], "no post is visited twice")
			seen[status.URI] = true
		}

		if len(statuses) > 0 {
			require.Equal(t, start, statuses[len(statuses)-1].URI, "the starting post is the newest")
		}
	})
}

package service

import (
	"context"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/ascache"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/channel"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// These tests pin activityStream.go.  The ones that read the cache run against the local replica
// set and skip without it.  No test fetches from a live server: a document is either saved into
// the cache first, or served by a test server on this machine.

// svcbActorURL is an actor that the tests below save into the cache
const svcbActorURL = "https://example.org/users/alice"

// svcbSaveActor saves a Person into the cache, as an inbox would after it had fetched one
func svcbSaveActor(t *testing.T, service *ActivityStream, id string, name string, username string) {

	t.Helper()

	require.NoError(t, service.Save(streams.NewDocument(map[string]any{
		vocab.PropertyID:                id,
		vocab.PropertyType:              vocab.ActorTypePerson,
		vocab.PropertyName:              name,
		vocab.PropertyPreferredUsername: username,
		vocab.PropertyInbox:             id + "/inbox",
		vocab.PropertyIcon:              map[string]any{vocab.PropertyType: "Image", vocab.PropertyHref: id + "/icon.png"},
	})))
}

// svcbSaveNote saves a Note into the cache, with an optional context and parent
func svcbSaveNote(t *testing.T, service *ActivityStream, id string, published string, noteContext string, inReplyTo string) {

	t.Helper()

	value := map[string]any{
		vocab.PropertyID:           id,
		vocab.PropertyType:         vocab.ObjectTypeNote,
		vocab.PropertyAttributedTo: svcbActorURL,
		vocab.PropertyContent:      "hello",
	}

	if published != "" {
		value[vocab.PropertyPublished] = published
	}

	if noteContext != "" {
		value[vocab.PropertyContext] = noteContext
	}

	if inReplyTo != "" {
		value[vocab.PropertyInReplyTo] = inReplyTo
	}

	require.NoError(t, service.Save(streams.NewDocument(value)))
}

// svcbCachedIDs returns the ID of every document in the cache that matches the criteria, sorted
func svcbCachedIDs(t *testing.T, service *ActivityStream, criteria exp.Expression) []string {

	t.Helper()

	result := make([]string, 0)

	for value := range service.Range(t.Context(), criteria) {
		result = append(result, value.AsDocument().ID())
	}

	slices.Sort(result)
	return result
}

// svcbNilCollectionSession is a session that has no collections
type svcbNilCollectionSession struct{}

// Collection returns nil for every name
func (svcbNilCollectionSession) Collection(string) data.Collection { return nil }

// Context returns a background context
func (svcbNilCollectionSession) Context() context.Context { return context.Background() }

// Close does nothing
func (svcbNilCollectionSession) Close() {}

/******************************************
 * Lifecycle Methods
 ******************************************/

// TestActivityStream_New pins that a new service remembers failed fetches, and is wired to nothing else
func TestActivityStream_New(t *testing.T) {

	service := NewActivityStream()

	require.NotNil(t, service.failures)
	require.Nil(t, service.getCommonDatabase)
	require.Nil(t, service.newSession)
	require.Empty(t, service.hostname)
	require.Equal(t, 5*time.Minute, activityStreamFailureWindow)
}

// TestActivityStream_Refresh pins what Refresh reads from the factory
func TestActivityStream_Refresh(t *testing.T) {

	serverFactory := &lifecycleServerFactory{}
	factory := &Factory{serverFactory: serverFactory}
	factory.config.Hostname = "example.com"

	service := NewActivityStream()
	service.Refresh(factory)

	require.Same(t, factory.Locator(), service.locatorService)
	require.Same(t, factory.Rule(), service.ruleService)
	require.NotNil(t, service.carpool)
	require.Equal(t, "example.com", service.hostname)
	require.Equal(t, factory.Version(), service.version)
	require.Nil(t, service.queue)
	require.NotNil(t, service.newSession)
	require.NotNil(t, service.getCommonDatabase)

	// The host a request was sent to is read through the server factory
	request := httptest.NewRequest(http.MethodGet, "https://other.example/inbox", nil)
	require.Equal(t, "other.example", service.requestHostname(request))
}

// TestActivityStream_AllowPrivateIPs pins that only a local hostname may reach private addresses
func TestActivityStream_AllowPrivateIPs(t *testing.T) {

	// check compares the policy for one hostname
	check := func(name string, hostname string, expected bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			service := ActivityStream{hostname: hostname}
			require.Equal(t, expected, service.AllowPrivateIPs())
		})
	}

	check("localhost", "localhost", true)
	check("localhost with a port", "localhost:8080", true)
	check("a .local name", "emissary.local", true)
	check("a loopback address", "127.0.0.1", true)
	check("a private address", "192.168.1.10", true)
	check("a public name", "example.com", false)
	check("a public name that begins with localhost", "localhost.example.com", false)
	check("an empty hostname", "", false)
}

// TestCarpoolSigner pins the name that groups Loads signed by one actor
func TestCarpoolSigner(t *testing.T) {

	userID := primitive.NewObjectID()

	require.Equal(t, "example.com User:"+userID.Hex(), carpoolSigner("example.com", model.ActorTypeUser, userID))
	require.Equal(t, "example.com Application:000000000000000000000000", carpoolSigner("example.com", model.ActorTypeApplication, primitive.NilObjectID))
	require.Equal(t, " :000000000000000000000000", carpoolSigner("", "", primitive.NilObjectID))

	// Two domains on one server each sign as their own Application actor
	require.NotEqual(t,
		carpoolSigner("one.example", model.ActorTypeApplication, primitive.NilObjectID),
		carpoolSigner("two.example", model.ActorTypeApplication, primitive.NilObjectID))
}

// TestRuleUserID pins that only a User actor's fetches are gated by that User's own Rules
func TestRuleUserID(t *testing.T) {

	actorID := primitive.NewObjectID()

	require.Equal(t, actorID, ruleUserID(model.ActorTypeUser, actorID))

	for _, actorType := range []string{model.ActorTypeApplication, model.ActorTypeStream, model.ActorTypeSearchDomain, model.ActorTypeSearchQuery, "", "user", "USER"} {
		require.Equal(t, primitive.NilObjectID, ruleUserID(actorType, actorID), "actor type %q", actorType)
	}
}

/******************************************
 * Clients
 ******************************************/

// TestActivityStream_Clients pins that every actor's client reads the one shared cache
func TestActivityStream_Clients(t *testing.T) {

	service := newLikesTestService(t)
	svcbSaveActor(t, service, svcbActorURL, "Alice", "alice")

	clients := map[string]streams.Client{
		"AppClient":          service.AppClient(),
		"UserClient":         service.UserClient(primitive.NewObjectID()),
		"SearchDomainClient": service.SearchDomainClient(),
		"SearchQueryClient":  service.SearchQueryClient(primitive.NewObjectID()),
		"StreamClient":       service.StreamClient(primitive.NewObjectID()),
		"Client":             service.Client("NOT-AN-ACTOR-TYPE", primitive.NilObjectID),
	}

	for name, client := range clients {
		t.Run(name, func(t *testing.T) {
			require.NotNil(t, client)

			document, err := client.Load(svcbActorURL)
			require.NoError(t, err)
			require.Equal(t, svcbActorURL, document.ID())
			require.Equal(t, "Alice", document.Name())
			require.True(t, document.IsActor())
		})
	}
}

// TestActivityStream_SaveAndDelete pins that a saved document is stamped and cached, and that Delete removes it
func TestActivityStream_SaveAndDelete(t *testing.T) {

	service := newLikesTestService(t)
	svcbSaveNote(t, service, "https://example.org/notes/1", "2026-01-02T03:04:05Z", "", "https://example.org/notes/0")

	t.Run("a saved document is stamped with the metadata that a fetch would write", func(t *testing.T) {
		values := slices.Collect(service.Range(t.Context(), exp.Equal("object.id", "https://example.org/notes/1")))
		require.Len(t, values, 1)
		require.NotEmpty(t, values[0].Metadata.HashedID)
		require.Equal(t, "Reply", values[0].Metadata.RelationType)
		require.Equal(t, "https://example.org/notes/0", values[0].Metadata.RelationHref)
		require.Equal(t, int64(1767323045), values[0].Published, "the document's own date, in Unix seconds")
	})

	t.Run("saving the same document again keeps one row", func(t *testing.T) {
		svcbSaveNote(t, service, "https://example.org/notes/1", "2026-01-02T03:04:05Z", "", "https://example.org/notes/0")
		require.Equal(t, []string{"https://example.org/notes/1"}, svcbCachedIDs(t, service, exp.All()))
	})

	t.Run("Delete removes the document", func(t *testing.T) {
		require.NoError(t, service.Delete("https://example.org/notes/1"))
		require.Empty(t, svcbCachedIDs(t, service, exp.All()))
	})

	t.Run("deleting a document that is not cached is not an error", func(t *testing.T) {
		require.NoError(t, service.Delete("https://example.org/notes/none"))
		require.NoError(t, service.Delete(""))
	})
}

/******************************************
 * Custom Query Methods
 ******************************************/

// TestActivityStream_QueryByContext pins the documents of one conversation, oldest first
func TestActivityStream_QueryByContext(t *testing.T) {

	service := newLikesTestService(t)
	const thread = "https://example.org/contexts/1"

	svcbSaveNote(t, service, "https://example.org/notes/second", "2026-01-02T00:00:00Z", thread, "")
	svcbSaveNote(t, service, "https://example.org/notes/first", "2026-01-01T00:00:00Z", thread, "")
	svcbSaveNote(t, service, "https://example.org/notes/third", "2026-01-03T00:00:00Z", thread, "")
	svcbSaveNote(t, service, "https://example.org/notes/elsewhere", "2026-01-01T00:00:00Z", "https://example.org/contexts/2", "")
	svcbSaveNote(t, service, "https://example.org/notes/alone", "2026-01-01T00:00:00Z", "", "")

	// query returns the IDs found for one context, in the order returned
	query := func(t *testing.T, contextName string, afterDate int64, maxRows int) []string {
		t.Helper()
		documents, err := service.QueryByContext(t.Context(), contextName, afterDate, maxRows)
		require.NoError(t, err)
		result := make([]string, 0, len(documents))
		for _, document := range documents {
			result = append(result, document.ID())
		}
		return result
	}

	secondDate := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC).Unix()

	t.Run("every document in the context, oldest first", func(t *testing.T) {
		require.Equal(t, []string{"https://example.org/notes/first", "https://example.org/notes/second", "https://example.org/notes/third"}, query(t, thread, 0, 10))
	})

	t.Run("only documents published after the date, which is itself left out", func(t *testing.T) {
		require.Equal(t, []string{"https://example.org/notes/third"}, query(t, thread, secondDate, 10))
		require.Equal(t, []string{"https://example.org/notes/second", "https://example.org/notes/third"}, query(t, thread, secondDate-1, 10))
	})

	t.Run("no more rows than asked for", func(t *testing.T) {
		require.Equal(t, []string{"https://example.org/notes/first"}, query(t, thread, 0, 1))
	})

	t.Run("an unknown context finds nothing", func(t *testing.T) {
		require.Empty(t, query(t, "https://example.org/contexts/none", 0, 10))
	})

	t.Run("an empty context is never queried", func(t *testing.T) {
		unwired := NewActivityStream()
		documents, err := unwired.QueryByContext(t.Context(), "", 0, 10)
		require.NoError(t, err)
		require.NotNil(t, documents)
		require.Empty(t, documents)
	})

	t.Run("a database that cannot be reached is reported, and answers with nothing", func(t *testing.T) {
		capture := captureReports(t)
		unwired := NewActivityStream()

		documents, err := unwired.QueryByContext(t.Context(), thread, 0, 10)
		require.NoError(t, err, "the failure is reported, never returned")
		require.Empty(t, documents)
		require.Len(t, capture.reported(), 1)
	})
}

// TestActivityStream_QueryActors pins both ways an actor is found: by its address, and by a text search
func TestActivityStream_QueryActors(t *testing.T) {

	service := newLikesTestService(t)
	svcbSaveActor(t, service, svcbActorURL, "Alice Wonderland", "alice")
	svcbSaveActor(t, service, "https://example.org/users/bob", "Bob Builder", "bob")
	svcbSaveNote(t, service, "https://example.org/notes/1", "", "", "")

	t.Run("a URL that names a cached actor returns that actor alone", func(t *testing.T) {
		actors, err := service.QueryActors(svcbActorURL)
		require.NoError(t, err)
		require.Equal(t, []model.ActorSummary{{
			ID:                svcbActorURL,
			Type:              vocab.ActorTypePerson,
			Name:              "Alice Wonderland",
			Icon:              svcbActorURL + "/icon.png",
			PreferredUsername: "alice",
		}}, actors)
	})

	// RULE: An address is never searched as text, whose words match every actor on the same host
	t.Run("a URL that names a document that is not an actor finds nothing", func(t *testing.T) {
		actors, err := service.QueryActors("https://example.org/notes/1")
		require.NoError(t, err)
		require.Empty(t, actors)

		result, err := service.SearchActors("https://example.org/notes/1")
		require.NoError(t, err)
		require.Empty(t, result.Actors)
		require.Equal(t, "This address is not an account or a feed.", result.Problem)
	})

	t.Run("a cached actor found by its address has no problem", func(t *testing.T) {
		result, err := service.SearchActors(svcbActorURL)
		require.NoError(t, err)
		require.Len(t, result.Actors, 1)
		require.Empty(t, result.Problem)
	})

	t.Run("a word is searched for in the cached actors", func(t *testing.T) {
		actors, err := service.QueryActors("Wonderland")
		require.NoError(t, err)
		require.Len(t, actors, 1)
		require.Equal(t, svcbActorURL, actors[0].ID)
		require.Equal(t, "Alice Wonderland", actors[0].Name)
		require.Equal(t, "alice", actors[0].PreferredUsername)
	})

	t.Run("a word that matches no actor finds nothing", func(t *testing.T) {
		for _, query := range []string{"zebra", "", "   ", "hello"} {
			actors, err := service.QueryActors(query)
			require.NoError(t, err, "query %q", query)
			require.Empty(t, actors, "query %q", query)
		}
	})

	t.Run("a service with no database returns the failure", func(t *testing.T) {
		unwired := NewActivityStream()
		actors, err := unwired.QueryActors("alice")
		require.True(t, derp.IsInternal(err), "%v", err)
		require.Nil(t, actors)
	})

	t.Run("a collection that is not MongoDB returns the failure", func(t *testing.T) {
		session, cancel, err := service.newSession(time.Second)
		require.NoError(t, err)
		defer cancel()

		wrapped := NewActivityStream()
		wrapped.getCommonDatabase = func() data.Server {
			return svcbFaultServer{session: svcbFailing(session, "Document.Count")}
		}

		actors, err := wrapped.QueryActors("alice")
		require.Error(t, err)
		require.Nil(t, actors)
	})
}

// TestActorSearchFromAddress pins what the person searching is told when an address does not load
func TestActorSearchFromAddress(t *testing.T) {

	const location = "test"

	check := func(name string, err error, expected string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			result := actorSearchFromAddress(streams.NilDocument(), derp.Wrap(err, location, "Loading actor"))
			require.NotNil(t, result.Actors)
			require.Empty(t, result.Actors, "a failed address never falls back to a text search")
			require.Equal(t, expected, result.Problem)
		})
	}

	check("not found", derp.NotFound(location, "missing"), "Nothing was found at this address.")
	check("gone", derp.Gone(location, "gone"), "Nothing was found at this address.")
	check("forbidden", derp.Forbidden(location, "no"), "This site refused our request for this address.")
	check("unauthorized", derp.Unauthorized(location, "no"), "This site refused our request for this address.")
	check("too many requests", derp.TooManyRequests(location, "slow down"), "This site is limiting requests right now.  Try again in a few minutes.")
	check("timeout", derp.Timeout(location, "slow"), "This site took too long to answer.  Try again in a few minutes.")
	check("anything else", derp.Internal(location, "Response body exceeds maximum size"), "This address could not be loaded.  Check that it is spelled correctly, or try again later.")

	t.Run("a document that is not an actor", func(t *testing.T) {
		document := streams.NewDocument(map[string]any{vocab.PropertyID: "https://example.org/notes/1", vocab.PropertyType: vocab.ObjectTypeNote})
		result := actorSearchFromAddress(document, nil)
		require.Empty(t, result.Actors)
		require.Equal(t, "This address is not an account or a feed.", result.Problem)
	})
}

// TestActivityStream_LooksLikeValidURI pins which search terms are tried as an address before a text search
func TestActivityStream_LooksLikeValidURI(t *testing.T) {

	service := &ActivityStream{}

	// check compares the answer for one search term
	check := func(name string, value string, expected bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, expected, service.looksLikeValidURI(value))
		})
	}

	check("an https URL", "https://example.org/users/alice", true)
	check("a handle", "@alice@example.org", true)
	check("a hashtag", "#golang", true)
	check("a Bluesky name", "alice.bsky.social", true)

	check("an empty term", "", false)
	check("a word", "alice", false)
	check("two words", "alice wonderland", false)
	check("a handle with no domain", "@alice", false)
	check("a hash sign alone", "#", false)
	check("a Bluesky name with a leading @", "@alice.bsky.social", true)

	// The Bluesky check refuses this name, but it is a hostname, so the address check has already accepted it
	check("a Bluesky name still being typed", "alice.bsky.so", true)
	check("a Bluesky name still being typed, with a leading @", "@alice.bsky.so", false)
	check("a term that is not UTF-8", "\xff\xfe", false)
}

// TestActivityStream_Range pins the iteration over cached documents, and what a failure yields
func TestActivityStream_Range(t *testing.T) {

	service := newLikesTestService(t)
	svcbSaveNote(t, service, "https://example.org/notes/1", "2026-01-01T00:00:00Z", "", "")
	svcbSaveNote(t, service, "https://example.org/notes/2", "2026-01-02T00:00:00Z", "", "")
	svcbSaveNote(t, service, "https://example.org/notes/3", "2026-01-03T00:00:00Z", "", "")

	t.Run("every match is yielded, in the order asked for", func(t *testing.T) {
		ids := make([]string, 0)
		for value := range service.Range(t.Context(), exp.All(), option.SortDesc("published")) {
			ids = append(ids, value.AsDocument().ID())
		}
		require.Equal(t, []string{"https://example.org/notes/3", "https://example.org/notes/2", "https://example.org/notes/1"}, ids)
	})

	t.Run("a caller that stops early is handed nothing more", func(t *testing.T) {
		count := 0
		for range service.Range(t.Context(), exp.All()) {
			count++
			break
		}
		require.Equal(t, 1, count)
	})

	t.Run("criteria that match nothing yield nothing", func(t *testing.T) {
		require.Empty(t, svcbCachedIDs(t, service, exp.Equal("object.id", "https://example.org/notes/none")))
	})

	t.Run("a service with no database reports the failure and yields nothing", func(t *testing.T) {
		capture := captureReports(t)
		unwired := NewActivityStream()

		require.Empty(t, slices.Collect(unwired.Range(t.Context(), exp.All())))
		require.Len(t, capture.reported(), 1)
	})

	t.Run("a query that fails is reported, and yields nothing", func(t *testing.T) {
		capture := captureReports(t)

		session, cancel, err := service.newSession(time.Second)
		require.NoError(t, err)
		defer cancel()

		failing := NewActivityStream()
		failing.getCommonDatabase = func() data.Server {
			return svcbFaultServer{session: svcbFailing(session, "Document.Iterator")}
		}

		require.Empty(t, slices.Collect(failing.Range(t.Context(), exp.All())))
		require.Len(t, capture.reported(), 1)
	})
}

// TestActivityStream_QueryReplies pins the replies to a document, oldest first, and that the caller can stop them
func TestActivityStream_QueryReplies(t *testing.T) {

	service := newLikesTestService(t)
	const parent = "https://example.org/notes/parent"

	svcbSaveNote(t, service, "https://example.org/notes/reply-2", "2026-01-02T00:00:00Z", "", parent)
	svcbSaveNote(t, service, "https://example.org/notes/reply-1", "2026-01-01T00:00:00Z", "", parent)
	svcbSaveNote(t, service, "https://example.org/notes/reply-3", "2026-01-03T00:00:00Z", "", parent)
	svcbSaveNote(t, service, "https://example.org/notes/elsewhere", "2026-01-01T00:00:00Z", "", "https://example.org/notes/other")
	saveLikesTestActivity(t, service, vocab.ActivityTypeLike, "https://example.org/likes/1", parent, nil)

	t.Run("every reply is sent, oldest first, bound to the App client", func(t *testing.T) {
		done := make(channel.Done)
		defer close(done)

		ids := make([]string, 0)
		for reply := range service.QueryReplies(t.Context(), parent, done) {
			require.Equal(t, parent, reply.InReplyTo().ID())
			ids = append(ids, reply.ID())
		}

		require.Equal(t, []string{"https://example.org/notes/reply-1", "https://example.org/notes/reply-2", "https://example.org/notes/reply-3"}, ids)
	})

	t.Run("a document with no replies closes the channel at once", func(t *testing.T) {
		done := make(channel.Done)
		defer close(done)

		for range service.QueryReplies(t.Context(), "https://example.org/notes/none", done) {
			require.Fail(t, "no reply was expected")
		}
	})

	t.Run("an empty parent finds nothing", func(t *testing.T) {
		done := make(channel.Done)
		defer close(done)

		for range service.QueryReplies(t.Context(), "", done) {
			require.Fail(t, "no reply was expected")
		}
	})

	t.Run("closing done after the first reply ends the stream", func(t *testing.T) {
		done := make(channel.Done)
		replies := service.QueryReplies(t.Context(), parent, done)

		first, ok := <-replies
		require.True(t, ok)
		require.Equal(t, "https://example.org/notes/reply-1", first.ID())

		close(done)

		// The reply already on its way may still arrive, and then the channel closes
		remaining := 0
		for range replies {
			remaining++
		}
		require.LessOrEqual(t, remaining, 1)
	})

	t.Run("a service with no database reports the failure and closes the channel", func(t *testing.T) {
		capture := captureReports(t)
		unwired := NewActivityStream()

		done := make(channel.Done)
		defer close(done)

		for range unwired.QueryReplies(t.Context(), parent, done) {
			require.Fail(t, "no reply was expected")
		}

		require.Len(t, capture.reported(), 1)
	})
}

// svcbSaveLink caches a post that links to a web page, with the provided author and addressing
func svcbSaveLink(t *testing.T, service *ActivityStream, id string, published string, author string, linkedURL string, extra map[string]any) {

	t.Helper()

	value := map[string]any{
		vocab.PropertyID:           id,
		vocab.PropertyType:         vocab.ObjectTypeNote,
		vocab.PropertyAttributedTo: author,
		vocab.PropertyPublished:    published,
		vocab.PropertyAttachment:   map[string]any{vocab.PropertyType: vocab.CoreTypeLink, vocab.PropertyHref: linkedURL},
	}

	maps.Copy(value, extra)

	require.NoError(t, service.Save(streams.NewDocument(value)))
}

// TestActivityStream_QueryLinks pins that a page's linking posts are every public post and the viewer's own, oldest first
func TestActivityStream_QueryLinks(t *testing.T) {

	service := newLikesTestService(t)

	const article = "https://blog.example/articles/1"
	const viewer = "https://local.example/@viewer"
	const stranger = "https://social.example/@stranger"

	public := map[string]any{vocab.PropertyTo: vocab.NamespaceActivityStreamsPublic}
	unlisted := map[string]any{vocab.PropertyCC: vocab.NamespaceASPublic}
	followers := map[string]any{vocab.PropertyTo: stranger + "/followers"}
	normalized := map[string]any{"visibility": "public"}

	svcbSaveLink(t, service, "https://social.example/notes/public", "2026-01-02T00:00:00Z", stranger, article, public)
	svcbSaveLink(t, service, "https://social.example/notes/unlisted", "2026-01-03T00:00:00Z", stranger, article, unlisted)
	svcbSaveLink(t, service, "https://social.example/notes/normalized", "2026-01-04T00:00:00Z", stranger, article, normalized)
	svcbSaveLink(t, service, "https://social.example/notes/private", "2026-01-05T00:00:00Z", stranger, article, followers)
	svcbSaveLink(t, service, "https://local.example/notes/mine", "2026-01-01T00:00:00Z", viewer, article, map[string]any{vocab.PropertyTo: viewer + "/followers"})
	svcbSaveLink(t, service, "https://social.example/notes/elsewhere", "2026-01-01T00:00:00Z", stranger, "https://blog.example/articles/2", public)
	svcbSaveLink(t, service, "https://social.example/notes/reply", "2026-01-01T00:00:00Z", stranger, article, map[string]any{vocab.PropertyTo: vocab.NamespaceActivityStreamsPublic, vocab.PropertyInReplyTo: "https://social.example/notes/public"})

	ids := func(documents []streams.Document) []string {
		result := make([]string, 0, len(documents))
		for _, document := range documents {
			result = append(result, document.ID())
		}
		return result
	}

	t.Run("the viewer reads every public linking post and their own, oldest first", func(t *testing.T) {
		require.Equal(t, []string{
			"https://local.example/notes/mine",
			"https://social.example/notes/public",
			"https://social.example/notes/unlisted",
			"https://social.example/notes/normalized",
		}, ids(service.QueryLinks(t.Context(), article, viewer)))
	})

	t.Run("an anonymous viewer reads only public linking posts", func(t *testing.T) {
		require.Equal(t, []string{
			"https://social.example/notes/public",
			"https://social.example/notes/unlisted",
			"https://social.example/notes/normalized",
		}, ids(service.QueryLinks(t.Context(), article, "")))
	})

	t.Run("the author of a private linking post reads it", func(t *testing.T) {
		require.Contains(t, ids(service.QueryLinks(t.Context(), article, stranger)), "https://social.example/notes/private")
	})

	t.Run("nothing links to an empty address", func(t *testing.T) {
		require.Empty(t, service.QueryLinks(t.Context(), "", viewer))
	})

	t.Run("a service with no database reports the failure and returns nothing", func(t *testing.T) {
		capture := captureReports(t)
		unwired := NewActivityStream()
		require.Empty(t, unwired.QueryLinks(t.Context(), article, viewer))
		require.Len(t, capture.reported(), 1)
	})
}

/******************************************
 * Actors
 ******************************************/

// TestActivityStream_GetActor pins that only an actor is returned, and that a recipient is its ID and inbox
func TestActivityStream_GetActor(t *testing.T) {

	service := newLikesTestService(t)
	svcbSaveActor(t, service, svcbActorURL, "Alice", "alice")
	svcbSaveNote(t, service, "https://example.org/notes/1", "", "", "")

	// A test server on this machine stands in for a remote host that has no such document
	missing := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(missing.Close)
	missingURL := strings.Replace(missing.URL, "127.0.0.1", "localhost", 1) + "/users/nobody"

	t.Run("a cached actor is returned", func(t *testing.T) {
		actor, err := service.GetActor(svcbActorURL)
		require.NoError(t, err)
		require.Equal(t, svcbActorURL, actor.ID())
		require.Equal(t, "alice", actor.PreferredUsername())
	})

	t.Run("a recipient is the actor's ID and its inbox", func(t *testing.T) {
		recipientID, inboxURL, err := service.GetRecipient(svcbActorURL)
		require.NoError(t, err)
		require.Equal(t, svcbActorURL, recipientID)
		require.Equal(t, svcbActorURL+"/inbox", inboxURL)
	})

	t.Run("a document that is not an actor is not found", func(t *testing.T) {
		actor, err := service.GetActor("https://example.org/notes/1")
		require.True(t, derp.IsNotFound(err), "%v", err)
		require.True(t, actor.IsNil())

		recipientID, inboxURL, err := service.GetRecipient("https://example.org/notes/1")
		require.True(t, derp.IsNotFound(err), "%v", err)
		require.Empty(t, recipientID)
		require.Empty(t, inboxURL)
	})

	t.Run("an actor that its server does not have is an error", func(t *testing.T) {

		// The fetch asks for a signing key.  This Domain has none stored, which is reported, and
		// the request is then sent unsigned.
		captureReports(t)
		domainService := NewDomain()
		locator := NewLocator()
		locator.host = "http://localhost"
		locator.domainService = &domainService
		service.locatorService = &locator

		actor, err := service.GetActor(missingURL)
		require.Error(t, err)
		require.True(t, actor.IsNil())

		recipientID, inboxURL, err := service.GetRecipient(missingURL)
		require.Error(t, err)
		require.Empty(t, recipientID)
		require.Empty(t, inboxURL)
	})

	t.Run("an empty address is an error", func(t *testing.T) {
		actor, err := service.GetActor("")
		require.Error(t, err)
		require.True(t, actor.IsNil())
	})
}

// TestActivityStream_RuleChecker pins the verdict that a client stack stamps on each document it loads
func TestActivityStream_RuleChecker(t *testing.T) {

	_, session, _ := svcbNewSession(t)
	userID := primitive.NewObjectID()
	ruleService := NewRule()

	service := NewActivityStream()
	service.ruleService = &ruleService
	service.newSession = func(time.Duration) (data.Session, context.CancelFunc, error) {
		return session, func() {}, nil
	}

	// A Rule of this User that blocks the test actor
	rule := model.NewRule()
	rule.UserID = userID
	rule.Type = model.RuleTypeActor
	rule.Action = model.RuleActionBlock
	rule.Trigger = svcbActorURL
	rule.MatchKey = model.ActorMatchKeys(svcbActorURL)[0]
	require.NoError(t, session.Collection("Rule").Save(&rule, "test"))

	note := streams.NewDocument(mapof.Any{
		vocab.PropertyID:           "https://example.net/notes/1",
		vocab.PropertyType:         vocab.ObjectTypeNote,
		vocab.PropertyAttributedTo: svcbActorURL,
	})

	t.Run("the User's own client hides a blocked actor's URL before it is fetched", func(t *testing.T) {
		labels, err := service.ruleChecker(model.ActorTypeUser, userID)(svcbActorURL, streams.NilDocument())
		require.NoError(t, err)
		require.True(t, labels.IsHidden())
	})

	t.Run("a document by the blocked actor is hidden once it has loaded", func(t *testing.T) {
		checker := service.ruleChecker(model.ActorTypeUser, userID)

		labels, err := checker("https://example.net/notes/1", streams.NilDocument())
		require.NoError(t, err)
		require.False(t, labels.IsHidden(), "the URL alone says nothing of its author")

		labels, err = checker("https://example.net/notes/1", note)
		require.NoError(t, err)
		require.True(t, labels.IsHidden())
	})

	t.Run("another User, and every other actor type, is not held to that Rule", func(t *testing.T) {
		for _, checker := range []func(string, streams.Document) (any, error){
			func(uri string, document streams.Document) (any, error) {
				labels, err := service.ruleChecker(model.ActorTypeUser, primitive.NewObjectID())(uri, document)
				return labels.IsHidden(), err
			},
			func(uri string, document streams.Document) (any, error) {
				labels, err := service.ruleChecker(model.ActorTypeApplication, primitive.NilObjectID)(uri, document)
				return labels.IsHidden(), err
			},
			func(uri string, document streams.Document) (any, error) {
				labels, err := service.ruleChecker(model.ActorTypeStream, userID)(uri, document)
				return labels.IsHidden(), err
			},
		} {
			hidden, err := checker(svcbActorURL, note)
			require.NoError(t, err)
			require.Equal(t, false, hidden)
		}
	})

	t.Run("a session that cannot be opened is returned", func(t *testing.T) {
		failing := service
		failing.newSession = func(time.Duration) (data.Session, context.CancelFunc, error) {
			return nil, func() {}, svcbFault
		}

		labels, err := failing.ruleChecker(model.ActorTypeUser, userID)(svcbActorURL, streams.NilDocument())
		svcbRequireFault(t, err)
		require.Nil(t, labels)
	})

	t.Run("a failed Rule query is returned", func(t *testing.T) {
		failing := service
		failing.newSession = func(time.Duration) (data.Session, context.CancelFunc, error) {
			return svcbFailing(session, "Rule.Query"), func() {}, nil
		}

		labels, err := failing.ruleChecker(model.ActorTypeUser, userID)(svcbActorURL, streams.NilDocument())
		svcbRequireFault(t, err)
		require.Nil(t, labels)
	})
}

// TestActivityStream_KeyPairFunc pins that a key is found for a known actor type, and that a failure is reported and yields no key
func TestActivityStream_KeyPairFunc(t *testing.T) {

	domainService, session := newTestDomainService(t, "example.com")
	domainService.publish(storeTestDomain(t, session, "example.com"))
	domainService.host = "https://example.com"

	locator := NewLocator()
	locator.domainService = domainService

	service := NewActivityStream()
	service.locatorService = &locator
	service.newSession = func(time.Duration) (data.Session, context.CancelFunc, error) {
		return session, func() {}, nil
	}

	t.Run("the Application actor signs with the Domain's key", func(t *testing.T) {
		keyID, privateKey := service.KeyPairFunc(model.ActorTypeApplication, primitive.NilObjectID)()
		require.Equal(t, "https://example.com/@application#main-key", keyID)
		require.NotNil(t, privateKey)

		// The key is made once and stored, so a second call returns the same one
		keyIDAgain, privateKeyAgain := service.KeyPairFunc(model.ActorTypeApplication, primitive.NilObjectID)()
		require.Equal(t, keyID, keyIDAgain)
		require.Equal(t, privateKey, privateKeyAgain)
	})

	t.Run("an unknown actor type is reported, and has no key", func(t *testing.T) {
		capture := captureReports(t)

		keyID, privateKey := service.KeyPairFunc("NOT-AN-ACTOR-TYPE", primitive.NilObjectID)()
		require.Empty(t, keyID)
		require.Nil(t, privateKey)
		require.Len(t, capture.reported(), 1)
	})

	t.Run("a session that cannot be opened is reported, and has no key", func(t *testing.T) {
		capture := captureReports(t)

		failing := service
		failing.newSession = func(time.Duration) (data.Session, context.CancelFunc, error) {
			return nil, func() {}, svcbFault
		}

		keyID, privateKey := failing.KeyPairFunc(model.ActorTypeApplication, primitive.NilObjectID)()
		require.Empty(t, keyID)
		require.Nil(t, privateKey)
		require.Len(t, capture.reported(), 1)
	})
}

/******************************************
 * Helper Methods
 ******************************************/

// TestActivityStream_Collection pins each reason the cache collection cannot be reached
func TestActivityStream_Collection(t *testing.T) {

	t.Run("a service that was never refreshed is an internal error", func(t *testing.T) {
		service := NewActivityStream()
		collection, err := service.collection(t.Context())
		require.True(t, derp.IsInternal(err), "%v", err)
		require.Nil(t, collection)
	})

	t.Run("a session that cannot be opened is an internal error", func(t *testing.T) {
		service := NewActivityStream()
		service.getCommonDatabase = func() data.Server {
			return svcbFaultServer{err: derp.NotFound("service.svcbFaultSession", "No server")}
		}

		collection, err := service.collection(t.Context())
		require.True(t, derp.IsInternal(err), "the original status is replaced: %v", err)
		require.Nil(t, collection)
	})

	t.Run("a server that returns no session is an internal error", func(t *testing.T) {
		service := NewActivityStream()
		service.getCommonDatabase = func() data.Server { return svcbFaultServer{} }

		collection, err := service.collection(t.Context())
		require.True(t, derp.IsInternal(err), "%v", err)
		require.Nil(t, collection)
	})

	t.Run("the getter is read on every call", func(t *testing.T) {
		service := NewActivityStream()
		calls := 0
		service.getCommonDatabase = func() data.Server {
			calls++
			return svcbFaultServer{session: brokenSession{}}
		}

		for range 3 {
			collection, err := service.collection(t.Context())
			require.NoError(t, err)
			require.NotNil(t, collection)
		}

		require.Equal(t, 3, calls)
	})
}

// TestActivityStream_DocumentIterator pins each reason the cache cannot be iterated
func TestActivityStream_DocumentIterator(t *testing.T) {

	t.Run("a service that was never refreshed is an internal error", func(t *testing.T) {
		service := NewActivityStream()
		iterator, err := service.documentIterator(t.Context(), exp.All())
		require.True(t, derp.IsInternal(err), "%v", err)
		require.Nil(t, iterator)
	})

	t.Run("a session with no Document collection is an internal error", func(t *testing.T) {
		service := NewActivityStream()
		service.getCommonDatabase = func() data.Server { return svcbFaultServer{session: svcbNilCollectionSession{}} }

		iterator, err := service.documentIterator(t.Context(), exp.All())
		require.True(t, derp.IsInternal(err), "%v", err)
		require.Nil(t, iterator)
	})

	t.Run("the collection's own iterator is returned", func(t *testing.T) {
		service := NewActivityStream()
		service.getCommonDatabase = func() data.Server { return svcbFaultServer{session: brokenSession{}} }

		iterator, err := service.documentIterator(t.Context(), exp.All())
		require.NoError(t, err)

		value := ascache.NewValue()
		require.False(t, iterator.Next(&value))
	})
}

// FuzzActivityStream_LooksLikeValidURI checks that any search term is classified without a panic
func FuzzActivityStream_LooksLikeValidURI(f *testing.F) {

	f.Add("https://example.org/users/alice")
	f.Add("@alice@example.org")
	f.Add("#golang")
	f.Add("alice.bsky.social")
	f.Add("")
	f.Add("@")
	f.Add("#")
	f.Add("\xff\xfe")
	f.Add("alice wonderland")

	service := &ActivityStream{}

	f.Fuzz(func(t *testing.T, value string) {

		result := service.looksLikeValidURI(value)

		// An empty term, and a term with a space, is never an address
		if (value == "") || strings.ContainsAny(value, " \t\n") {
			require.False(t, result, "%q", value)
		}
	})
}

// FuzzCarpoolSigner checks that two actors never share a signer unless every part of them is equal
func FuzzCarpoolSigner(f *testing.F) {

	f.Add("example.com", "User", "example.com", "User")
	f.Add("one.example", "Application", "two.example", "Application")
	f.Add("", "", "", "")
	f.Add("a b", "c", "a", "b c")

	actorID := primitive.NewObjectID()

	f.Fuzz(func(t *testing.T, hostA string, typeA string, hostB string, typeB string) {

		signerA := carpoolSigner(hostA, typeA, actorID)
		signerB := carpoolSigner(hostB, typeB, actorID)

		require.True(t, strings.HasSuffix(signerA, ":"+actorID.Hex()))

		if (hostA == hostB) && (typeA == typeB) {
			require.Equal(t, signerA, signerB)
		}
	})
}

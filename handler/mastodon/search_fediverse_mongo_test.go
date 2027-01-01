package mastodon

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/stretchr/testify/require"
)

// TestSearchFediverse confirms that cached public posts are found only from people who allow search
// indexing, and that a profile not yet cached is looked up for the next search
func TestSearchFediverse(t *testing.T) {

	factory, session, authorization := newSearchTestFactory(t)

	// Another server, whose profile is not cached yet and who allows indexing
	var server *httptest.Server

	server = httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {

		if request.URL.Path != "/dee" {
			http.NotFound(response, request)
			return
		}

		response.Header().Set("Content-Type", vocab.ContentTypeActivityPub)
		_ = json.NewEncoder(response).Encode(map[string]any{ // A failed write fails the test that reads it
			"@context":                      vocab.ContextTypeActivityStreams,
			vocab.PropertyID:                server.URL + "/dee",
			vocab.PropertyType:              vocab.ActorTypePerson,
			vocab.PropertyPreferredUsername: "dee",
			vocab.PropertyTootIndexable:     true,
		})
	}))

	t.Cleanup(server.Close)

	const yes = "https://yes.example/ann"
	const no = "https://no.example/bob"
	const silent = "https://silent.example/cat"
	const blocked = "https://yes.example/eve"
	dee := server.URL + "/dee"

	// Step 1: Cache the profiles that are known
	profile := func(url string, settings map[string]any) {
		value := map[string]any{
			vocab.PropertyID:                url,
			vocab.PropertyType:              vocab.ActorTypePerson,
			vocab.PropertyPreferredUsername: "someone",
		}
		for name, setting := range settings {
			value[name] = setting
		}
		require.NoError(t, factory.ActivityStream().Save(streams.NewDocument(value)))
	}

	profile(yes, map[string]any{vocab.PropertyTootIndexable: true})
	profile(no, map[string]any{vocab.PropertyTootIndexable: false})
	profile(silent, nil)
	profile(blocked, map[string]any{vocab.PropertyTootIndexable: true})

	saveSearchBlock(t, session, authorization.UserID, blocked)

	// Step 2: Cache posts about soup, by each of them
	note := func(url string, author string, to string) streams.Document {
		return streams.NewDocument(map[string]any{
			vocab.PropertyID:           url,
			vocab.PropertyType:         vocab.ObjectTypeNote,
			vocab.PropertyAttributedTo: author,
			vocab.PropertyTo:           to,
			vocab.PropertyContent:      "<p>A bowl of soup</p>",
			vocab.PropertyPublished:    "2026-12-01T00:00:00Z",
		})
	}

	public := vocab.NamespaceActivityStreamsPublic

	require.NoError(t, factory.ActivityStream().Save(note(yes+"/public", yes, public)))
	require.NoError(t, factory.ActivityStream().Save(note(yes+"/followers", yes, yes+"/followers")))
	require.NoError(t, factory.ActivityStream().Save(note(no+"/public", no, public)))

	// An unlisted post addresses Public in "cc".  Anyone may read it, but its author keeps it out of searches.
	unlisted := note(yes+"/unlisted", yes, yes+"/followers")
	unlisted.SetProperty(vocab.PropertyCC, public)
	require.True(t, unlisted.IsPublic())
	require.NoError(t, factory.ActivityStream().Save(unlisted))

	require.NoError(t, factory.ActivityStream().Save(note(silent+"/public", silent, public)))
	require.NoError(t, factory.ActivityStream().Save(note(blocked+"/public", blocked, public)))
	require.NoError(t, factory.ActivityStream().Save(note(dee+"/public", dee, public)))
	require.NoError(t, factory.ActivityStream().Save(note(factory.Host()+"/local", yes, public)))

	// The cache keeps a post that is not public only for the User it was fetched for
	require.NoError(t, factory.ActivityStream().SaveForUser(authorization.UserID, note(yes+"/private-copy", yes, yes+"/followers")))

	search := func(authorization model.Authorization, query string) []string {
		found, err := searchFediverse(t.Context(), factory, session, authorization, model.ParseTextQuery(query))
		require.NoError(t, err)

		urls := make([]string, 0, len(found))
		for _, item := range found {
			urls = append(urls, item.url)
		}
		return urls
	}

	// Step 3: Only the public post by the person who allows indexing is found, and not their unlisted one
	require.Equal(t, []string{yes + "/public"}, search(authorization, "soup"))
	require.Equal(t, []string{yes + "/public"}, search(authorization, "during:2026-12-01"))
	require.Empty(t, search(authorization, "zebra"))
	require.Empty(t, search(authorization, "soup -bowl"))
	require.Empty(t, search(model.NewAuthorization(), "soup"), "signed out")

	// Step 4: Dee's profile was looked up in the background, so the next search finds Dee too
	require.Eventually(t, func() bool {
		indexable, err := factory.ActivityStream().QueryIndexable(t.Context(), []string{dee})
		return err == nil && indexable[dee]
	}, 5*time.Second, 50*time.Millisecond)

	require.ElementsMatch(t, []string{yes + "/public", dee + "/public"}, search(authorization, "soup"))
}

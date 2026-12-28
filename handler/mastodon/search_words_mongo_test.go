package mastodon

import (
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestSearchStatuses_Filters confirms that phrases, excluded words, and words that the index cannot hold
// are checked against each local post
func TestSearchStatuses_Filters(t *testing.T) {

	factory, session, authorization := newSearchTestFactory(t)

	save := func(id string, content string) {

		stream := model.NewStream()
		stream.URL = "http://localhost/" + id
		stream.Token.Set(id)
		stream.TemplateID = "test-note"
		stream.Content.HTML = content
		stream.PublishDate = time.Now().Unix()
		require.NoError(t, session.Collection("Stream").Save(&stream, "test"))

		result := model.NewSearchResult()
		result.Type = "Note"
		result.URL = stream.URL
		result.ObjectID = stream.StreamID
		result.Text = content
		require.NoError(t, factory.SearchResult().Save(session, &result, "test"))
	}

	save("1", "fresh bread")
	save("2", "bread that is fresh")
	save("3", "fresh bread with garlic")
	save("4", "New Year 2026")

	search := func(query string) []string {
		statuses, err := searchStatuses(t.Context(), factory, session, authorization, query, 20, 0)
		require.NoError(t, err)

		result := make([]string, 0, len(statuses))
		for _, status := range statuses {
			result = append(result, status.URI[len("http://localhost/"):])
		}
		return result
	}

	require.ElementsMatch(t, []string{"1", "2", "3"}, search("fresh bread"))
	require.ElementsMatch(t, []string{"1", "3"}, search(`"fresh bread"`))
	require.ElementsMatch(t, []string{"1", "2"}, search("bread -garlic"))
	require.ElementsMatch(t, []string{"1"}, search(`“fresh bread” -garlic`))
	require.ElementsMatch(t, []string{"4"}, search("2026"))
	require.Empty(t, search("写真"))
	require.Empty(t, search("-garlic"))
	require.Empty(t, search("!!!"))
}

// TestSearchStatuses_PostFilters confirms that filters such as from: and has:media find the right local posts
func TestSearchStatuses_PostFilters(t *testing.T) {

	factory, session, authorization := newSearchTestFactory(t)

	// The caller, and somebody else on this server
	saveUser := func(userID primitive.ObjectID, username string) model.PersonLink {
		user := model.NewUser()
		user.UserID = userID
		user.Username = username
		user.DisplayName = username
		user.IsPublic = true
		user.ProfileURL = "http://localhost/@" + username
		require.NoError(t, session.Collection("User").Save(&user, "test"))
		return model.PersonLink{UserID: user.UserID, Username: username, ProfileURL: user.ProfileURL}
	}

	me := saveUser(authorization.UserID, "me_myself")
	ann := saveUser(primitive.NewObjectID(), "ann")

	save := func(id string, author model.PersonLink, published string, sensitive bool, media bool) {

		date, err := time.Parse(time.DateOnly, published)
		require.NoError(t, err)

		stream := model.NewStream()
		stream.URL = "http://localhost/" + id
		stream.Token.Set(id)
		stream.TemplateID = "test-note"
		stream.AttributedTo = author
		stream.Content.HTML = "soup"
		stream.Sensitive = sensitive
		stream.PublishDate = date.Unix()
		require.NoError(t, session.Collection("Stream").Save(&stream, "test"))

		if media {
			attachment := model.NewAttachment(model.AttachmentObjectTypeStream, stream.StreamID)
			attachment.ContentType = "image/png"
			require.NoError(t, session.Collection("Attachment").Save(&attachment, "test"))
		}

		result := model.NewSearchResult()
		result.Type = "Note"
		result.URL = stream.URL
		result.ObjectID = stream.StreamID
		result.Text = "soup"
		require.NoError(t, factory.SearchResult().Save(session, &result, "test"))
	}

	save("mine", me, "2026-11-01", false, true)
	save("anns", ann, "2026-12-05", true, false)

	search := func(authorization model.Authorization, query string) []string {
		statuses, err := searchStatuses(t.Context(), factory, session, authorization, query, 20, 0)
		require.NoError(t, err)

		result := make([]string, 0, len(statuses))
		for _, status := range statuses {
			result = append(result, status.URI[len("http://localhost/"):])
		}
		return result
	}

	require.ElementsMatch(t, []string{"mine", "anns"}, search(authorization, "soup"))
	require.Equal(t, []string{"mine"}, search(authorization, "from:me"))
	require.Equal(t, []string{"anns"}, search(authorization, "soup -from:me"))
	require.Equal(t, []string{"anns"}, search(authorization, "from:ann"))
	require.Equal(t, []string{"anns"}, search(authorization, "from:@ann@localhost"))
	require.Empty(t, search(authorization, "from:nobody"))
	require.Equal(t, []string{"mine"}, search(authorization, "soup has:media"))
	require.Equal(t, []string{"mine"}, search(authorization, "has:image"))
	require.Equal(t, []string{"anns"}, search(authorization, "is:sensitive"))
	require.Equal(t, []string{"mine"}, search(authorization, "before:2026-12-01"))
	require.Equal(t, []string{"anns"}, search(authorization, "soup after:2026-12-01"))
	require.Equal(t, []string{"anns"}, search(authorization, "during:2026-12-05"))

	// A signed-out visitor has no "me"
	require.Empty(t, search(model.NewAuthorization(), "from:me"))
}

// TestSearchBios confirms that people are found by their bio only when they asked to be found
func TestSearchBios(t *testing.T) {

	factory, session, authorization := newSearchTestFactory(t)

	// People on other servers
	remote := func(username string, discoverable any, bio string) string {
		url := "https://remote.example/" + username
		require.NoError(t, factory.ActivityStream().Save(streams.NewDocument(map[string]any{
			vocab.PropertyID:                url,
			vocab.PropertyType:              vocab.ActorTypePerson,
			vocab.PropertyPreferredUsername: username,
			vocab.PropertyName:              username,
			vocab.PropertySummary:           bio,
			vocab.PropertyTootDiscoverable:  discoverable,
		})))
		return url
	}

	ann := remote("ann", true, "<p>Wedding <b>photographer</b></p>")
	ben := remote("ben", true, `<a href="https://photographer.example">Baker</a>`)
	remote("cat", false, "<p>Private photographer</p>")
	mallory := remote("mallory", true, "<p>Bad photographer</p>")
	saveSearchBlock(t, session, authorization.UserID, mallory)

	// People on this server
	local := func(username string, isPublic bool, isIndexable bool) string {
		user := model.NewUser()
		user.Username = username
		user.DisplayName = username
		user.IsPublic = isPublic
		user.IsIndexable.Set(isIndexable)
		user.StatusMessage = "Landscape photographer"
		user.ProfileURL = "http://localhost/@" + user.UserID.Hex()
		require.NoError(t, session.Collection("User").Save(&user, "test"))
		return user.ActivityPubURL()
	}

	dan := local("dan", true, true)
	local("eve", true, false)
	local("fay", false, true)

	search := func(authorization model.Authorization, query string, found ...model.PersonLink) []string {
		people, err := factory.User().SearchBios(session, authorization.UserID, query, found)
		require.NoError(t, err)

		result := make([]string, 0, len(people))
		for _, person := range people {
			result = append(result, person.ProfileURL)
		}
		return result
	}

	require.Equal(t, []string{dan, ann}, search(authorization, "Photographer"))
	require.Equal(t, []string{ann}, search(authorization, "photo wedding"))
	require.Equal(t, []string{dan}, search(authorization, "photographer -wedding"))
	require.Equal(t, []string{ben}, search(authorization, "baker"))
	require.Empty(t, search(authorization, "@photographer"), "a handle")
	require.Empty(t, search(authorization, "-photographer"), "nothing to look for")

	// Somebody already found by name is not repeated
	require.Equal(t, []string{ann}, search(authorization, "photographer", model.PersonLink{ProfileURL: dan}))

	// Another User has not blocked Mallory
	bob := model.NewAuthorization()
	bob.UserID = primitive.NewObjectID()
	require.ElementsMatch(t, []string{dan, ann, mallory}, search(bob, "photographer"))

	// A signed-out visitor sees only people on this server
	require.Equal(t, []string{dan}, search(model.NewAuthorization(), "photographer"))

	// The search for names to mention leaves bios out
	accounts := func(bios bool) int {
		result, err := searchAccounts(t.Context(), factory, session, authorization, "localhost", "photographer", false, false, bios, 20, 0)
		require.NoError(t, err)
		return len(result)
	}

	require.Equal(t, 2, accounts(true))
	require.Equal(t, 0, accounts(false))
}

// TestSearchStatuses_OwnPosts confirms that a User finds every one of their own posts, including those that
// are not public, and nobody else's that are not public
func TestSearchStatuses_OwnPosts(t *testing.T) {

	factory, session, authorization := newSearchTestFactory(t)
	me := model.PersonLink{UserID: authorization.UserID, Username: "me", ProfileURL: "http://localhost/@me"}
	ann := model.PersonLink{UserID: primitive.NewObjectID(), Username: "ann", ProfileURL: "http://localhost/@ann"}

	// from:me looks up the caller's profile
	user := model.NewUser()
	user.UserID = me.UserID
	user.Username = me.Username
	user.ProfileURL = me.ProfileURL
	require.NoError(t, session.Collection("User").Save(&user, "test"))

	save := func(id string, author model.PersonLink, isOutbox bool, indexed bool, day int) {

		stream := model.NewStream()
		stream.URL = "http://localhost/" + id
		stream.Token.Set(id)
		stream.TemplateID = "test-note"
		stream.AttributedTo = author
		stream.IsOutbox.Set(isOutbox)
		stream.Content.HTML = "<p>Secret soup recipe</p>"
		stream.PublishDate = time.Date(2026, 12, day, 0, 0, 0, 0, time.UTC).Unix()
		require.NoError(t, session.Collection("Stream").Save(&stream, "test"))

		if indexed {
			result := model.NewSearchResult()
			result.Type = "Note"
			result.URL = stream.URL
			result.ObjectID = stream.StreamID
			result.Text = "Secret soup recipe"
			require.NoError(t, factory.SearchResult().Save(session, &result, "test"))
		}
	}

	save("my-public", me, true, true, 1)
	save("my-private", me, true, false, 3)
	save("my-draft", me, false, false, 4)
	save("anns-public", ann, true, true, 2)
	save("anns-private", ann, true, false, 5)

	search := func(authorization model.Authorization, query string) []string {
		statuses, err := searchStatuses(t.Context(), factory, session, authorization, query, 20, 0)
		require.NoError(t, err)

		result := make([]string, 0, len(statuses))
		for _, status := range statuses {
			result = append(result, status.URI[len("http://localhost/"):])
		}
		return result
	}

	// Newest first, and each post once
	require.Equal(t, []string{"my-private", "anns-public", "my-public"}, search(authorization, "soup"))
	require.Equal(t, []string{"my-private", "my-public"}, search(authorization, "from:me"))
	require.Equal(t, []string{"my-private"}, search(authorization, `"secret soup" during:2026-12-03`))
	require.Empty(t, search(authorization, "zebra"))

	// Ann sees her own private post, and only the public one of mine
	annAuthorization := model.NewAuthorization()
	annAuthorization.UserID = ann.UserID
	require.Equal(t, []string{"anns-private", "anns-public", "my-public"}, search(annAuthorization, "soup"))

	// A signed-out visitor sees the public posts alone
	require.Equal(t, []string{"anns-public", "my-public"}, search(model.NewAuthorization(), "soup"))
}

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

// TestSearchLibrary confirms that a User finds the posts they bookmarked, liked, or were mentioned in,
// and nothing else
func TestSearchLibrary(t *testing.T) {

	const ann = "https://remote.example/ann"
	const mallory = "https://evil.example/mallory"

	factory, session, authorization := newSearchTestFactory(t)
	bob := primitive.NewObjectID()

	note := func(url string, author string) map[string]any {
		return map[string]any{
			vocab.PropertyID:           url,
			vocab.PropertyType:         vocab.ObjectTypeNote,
			vocab.PropertyAttributedTo: author,
			vocab.PropertyTo:           vocab.NamespaceActivityStreamsPublic,
			vocab.PropertyContent:      "<p>A bowl of soup</p>",
			vocab.PropertyPublished:    "2026-12-01T00:00:00Z",
		}
	}

	// Step 1: Cache posts about soup
	for url, author := range map[string]string{
		ann + "/bookmarked": ann,
		ann + "/liked":      ann,
		ann + "/bobs":       ann,
		mallory + "/liked":  mallory,
	} {
		require.NoError(t, factory.ActivityStream().Save(streams.NewDocument(note(url, author))))
	}

	// Step 2: Save bookmarks and likes, including one whose post is no longer cached
	bookmark := func(userID primitive.ObjectID, url string) {
		record := model.NewBookmark()
		record.UserID = userID
		record.URL = url
		require.NoError(t, session.Collection("Bookmark").Save(&record, "test"))
	}

	like := func(userID primitive.ObjectID, url string) {
		record := model.NewResponse()
		record.UserID = userID
		record.Type = vocab.ActivityTypeLike
		record.Object = url
		require.NoError(t, session.Collection("Response").Save(&record, "test"))
	}

	// Step 3: Add a post on this server, by someone else
	local := model.NewStream()
	local.URL = factory.Host() + "/liked-here"
	local.Token.Set("liked-here")
	local.TemplateID = "test-note"
	local.AttributedTo = model.PersonLink{ProfileURL: factory.Host() + "/@cam"}
	local.IsOutbox.Set(true)
	local.Content.HTML = "<p>Soup of the day</p>"
	local.PublishDate = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Unix()
	require.NoError(t, session.Collection("Stream").Save(&local, "test"))

	bookmark(authorization.UserID, ann+"/bookmarked")
	like(authorization.UserID, local.URL)
	bookmark(authorization.UserID, ann+"/expired")
	like(authorization.UserID, ann+"/liked")
	like(authorization.UserID, mallory+"/liked")
	bookmark(bob, ann+"/bobs")
	saveSearchBlock(t, session, authorization.UserID, mallory)

	// Step 4: Add mentions, kept only in the inbox, each with a notification.
	// Mallory's claims to be written by Ann.
	mention := func(owner primitive.ObjectID, actor string, url string, author string) {
		activityID := url + "/activity"

		row := model.NewInboxActivity()
		row.UserID = owner
		row.ActorID = actor
		row.ActivityID = activityID
		row.ActivityType = vocab.ActivityTypeCreate
		row.ObjectID = url
		row.RawActivity = map[string]any{
			vocab.PropertyID:     activityID,
			vocab.PropertyType:   vocab.ActivityTypeCreate,
			vocab.PropertyActor:  actor,
			vocab.PropertyObject: note(url, author),
		}
		require.NoError(t, session.Collection("Inbox").Save(&row, "test"))

		notification := model.NewNotification()
		notification.UserID = authorization.UserID
		notification.Type = model.NotificationTypeMention
		notification.ActivityID = activityID
		notification.ObjectURL = url
		require.NoError(t, session.Collection("Notification").Save(&notification, "test"))
	}

	mention(authorization.UserID, ann, ann+"/mention", ann)
	mention(authorization.UserID, mallory, ann+"/forged", ann)

	// Only Bob's inbox has this one, so the other User may not read it
	mention(bob, ann, ann+"/bobs-mention", ann)

	search := func(authorization model.Authorization, query string) []string {
		found, err := searchLibrary(t.Context(), factory, session, authorization, model.ParseTextQuery(query))
		require.NoError(t, err)

		urls := make([]string, 0, len(found))
		for _, item := range found {
			urls = append(urls, item.url)
		}
		return urls
	}

	// Step 5: Only the User's own saved posts and real mentions are found
	require.ElementsMatch(t, []string{ann + "/bookmarked", ann + "/liked", ann + "/mention", local.URL}, search(authorization, "soup"))
	require.ElementsMatch(t, []string{ann + "/bookmarked", ann + "/liked", ann + "/mention", local.URL}, search(authorization, "during:2026-12-01"))
	require.Empty(t, search(authorization, "soup after:2026-12-01"))
	require.Empty(t, search(authorization, "zebra"))
	require.Empty(t, search(model.NewAuthorization(), "soup"), "signed out")

	// Step 6: Each one is built in full, including the mention that only the inbox has
	statuses, err := searchStatuses(t.Context(), factory, session, authorization, "soup", 20, 0)
	require.NoError(t, err)

	built := make([]string, 0, len(statuses))
	for _, status := range statuses {
		require.Contains(t, status.Content, "oup")
		built = append(built, status.URI)
	}

	require.ElementsMatch(t, []string{ann + "/bookmarked", ann + "/liked", ann + "/mention", local.URL}, built)

	// Step 7: Bob finds his own bookmark, and none of the other User's
	bobAuthorization := model.NewAuthorization()
	bobAuthorization.UserID = bob
	require.Equal(t, []string{ann + "/bobs"}, search(bobAuthorization, "soup"))
}

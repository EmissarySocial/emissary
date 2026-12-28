package service

import (
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

const receivedRecipientURL = "https://local.example.com/@me"

// receivedKeys runs receivedMatchKeys the way notify() does, with the content the activity carries
func receivedKeys(activity streams.Document) []string {
	return receivedMatchKeys(activity, model.ActivityObject(activity), receivedRecipientURL)
}

// requireNoTagKeys fails if any key is a TAG key
func requireNoTagKeys(t *testing.T, keys []string) {
	for _, key := range keys {
		require.False(t, strings.HasPrefix(key, model.RuleTypeTag+":"), key)
	}
}

// taggedNote returns a Note by the given author, carrying #qatest
func taggedNote(authorURL string) mapof.Any {
	return mapof.Any{
		vocab.PropertyID:           "https://origin.example.com/notes/1",
		vocab.PropertyType:         vocab.ObjectTypeNote,
		vocab.PropertyAttributedTo: authorURL,
		vocab.PropertyTag:          mapof.Any{vocab.PropertyType: vocab.LinkTypeHashtag, vocab.PropertyName: "#qatest"},
	}
}

// TestReceivedMatchKeys_CreateWithTags confirms that someone else's post is judged by its sender
// and by its own hashtags.
func TestReceivedMatchKeys_CreateWithTags(t *testing.T) {

	activity := streams.NewDocument(mapof.Any{
		vocab.PropertyType:   vocab.ActivityTypeCreate,
		vocab.PropertyActor:  "https://origin.example.com/@author",
		vocab.PropertyObject: taggedNote("https://origin.example.com/@author"),
	})

	keys := receivedKeys(activity)

	require.Contains(t, keys, "ACTOR:https://origin.example.com/@author")
	require.Contains(t, keys, "DOMAIN:origin.example.com")
	require.Contains(t, keys, "TAG:qatest")
}

// TestReceivedMatchKeys_AnnounceWithTags confirms a boost is judged by the boosted post's author
// and hashtags as well as by the booster.
func TestReceivedMatchKeys_AnnounceWithTags(t *testing.T) {

	activity := streams.NewDocument(mapof.Any{
		vocab.PropertyType:   vocab.ActivityTypeAnnounce,
		vocab.PropertyActor:  "https://booster.example.com/@friend",
		vocab.PropertyObject: taggedNote("https://origin.example.com/@author"),
	})

	keys := receivedKeys(activity)

	require.Contains(t, keys, "ACTOR:https://booster.example.com/@friend")
	require.Contains(t, keys, "ACTOR:https://origin.example.com/@author")
	require.Contains(t, keys, "TAG:qatest")
}

// TestReceivedMatchKeys_LikeOfOwnPost confirms a reaction is judged by its sender alone, so a muted
// hashtag on the recipient's own post cannot silence Likes of it.
func TestReceivedMatchKeys_LikeOfOwnPost(t *testing.T) {

	activity := streams.NewDocument(mapof.Any{
		vocab.PropertyType:   vocab.ActivityTypeLike,
		vocab.PropertyActor:  "https://origin.example.com/@fan",
		vocab.PropertyObject: taggedNote(receivedRecipientURL),
	})

	keys := receivedKeys(activity)

	require.Equal(t, model.ActorMatchKeys("https://origin.example.com/@fan"), keys)
}

// TestReceivedMatchKeys_BoostOfOwnPost confirms that a boost of the recipient's own post is judged
// by the booster alone, though a boost of anyone else's post is judged by its content.
func TestReceivedMatchKeys_BoostOfOwnPost(t *testing.T) {

	activity := streams.NewDocument(mapof.Any{
		vocab.PropertyType:   vocab.ActivityTypeAnnounce,
		vocab.PropertyActor:  "https://booster.example.com/@friend",
		vocab.PropertyObject: taggedNote(receivedRecipientURL),
	})

	keys := receivedKeys(activity)

	require.Equal(t, model.ActorMatchKeys("https://booster.example.com/@friend"), keys)
}

// TestReceivedMatchKeys_FollowBareObject confirms a Follow whose object is a bare URL contributes
// sender keys only, and its object produces no keys of its own.
func TestReceivedMatchKeys_FollowBareObject(t *testing.T) {

	activity := streams.NewDocument(mapof.Any{
		vocab.PropertyType:   vocab.ActivityTypeFollow,
		vocab.PropertyActor:  "https://origin.example.com/@follower",
		vocab.PropertyObject: receivedRecipientURL,
	})

	keys := receivedKeys(activity)

	require.Contains(t, keys, "ACTOR:https://origin.example.com/@follower")
	require.NotContains(t, keys, "ACTOR:"+receivedRecipientURL)
	requireNoTagKeys(t, keys)
}

// TestReceivedMatchKeys_LoadedContent confirms a Create delivered as a link is judged by the
// content its caller loaded, which is how PostInbox judges a bare-link post.
func TestReceivedMatchKeys_LoadedContent(t *testing.T) {

	activity := streams.NewDocument(mapof.Any{
		vocab.PropertyType:   vocab.ActivityTypeCreate,
		vocab.PropertyActor:  "https://origin.example.com/@author",
		vocab.PropertyObject: "https://origin.example.com/notes/1",
	})

	requireNoTagKeys(t, receivedKeys(activity))

	loaded := streams.NewDocument(taggedNote("https://origin.example.com/@author"))
	keys := receivedMatchKeys(activity, model.ObjectContent(loaded), receivedRecipientURL)

	require.Contains(t, keys, "TAG:qatest")
}

// TestReceivedMatchKeys_LinkedBoost confirms a boost whose post is only a link (as Mastodon sends
// it) is judged by the link's host, as asrules judges a link before fetching it.
func TestReceivedMatchKeys_LinkedBoost(t *testing.T) {

	activity := streams.NewDocument(mapof.Any{
		vocab.PropertyType:   vocab.ActivityTypeAnnounce,
		vocab.PropertyActor:  "https://booster.example.com/@friend",
		vocab.PropertyObject: "https://blocked.example.com/notes/1",
	})

	keys := receivedKeys(activity)

	require.Contains(t, keys, "ACTOR:https://booster.example.com/@friend")
	require.Contains(t, keys, "DOMAIN:blocked.example.com")
	requireNoTagKeys(t, keys)
}

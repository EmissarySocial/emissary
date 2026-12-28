package service

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/EmissarySocial/hannibal/clients"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	mongodb "github.com/benpate/data-mongo"
	"github.com/benpate/rosetta/channel"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// These tests save reactions the way an inbox does, through ActivityStream.Save and the real cache,
// and read them back with the query behind the list of who liked a post.  They skip without a
// replica set, so `go test ./...` still passes on a machine that has none.

const likesTestPost = "https://remote.test/notes/1"

// TestQueryLikesBeforeDate_FindsSavedLikes confirms that a saved Like comes back for the post it
// likes, whatever its own "published" property holds, when the caller names no cutoff.
func TestQueryLikesBeforeDate_FindsSavedLikes(t *testing.T) {

	// BUG-230: no Like was stamped with its relation, and the default cutoff became a date in 1969
	service := newLikesTestService(t)

	saveLikesTestActivity(t, service, vocab.ActivityTypeLike, "https://remote.test/likes/string-date", likesTestPost, "2026-01-02T03:04:05Z")
	saveLikesTestActivity(t, service, vocab.ActivityTypeLike, "https://remote.test/likes/no-date", likesTestPost, nil)

	// None of these likes the post
	saveLikesTestActivity(t, service, vocab.ActivityTypeLike, "https://remote.test/likes/other-post", "https://remote.test/notes/2", nil)
	saveLikesTestActivity(t, service, vocab.ActivityTypeAnnounce, "https://remote.test/announces/1", likesTestPost, nil)
	saveLikesTestActivity(t, service, vocab.ActivityTypeDislike, "https://remote.test/dislikes/1", likesTestPost, nil)

	likes := queryLikesTestIDs(t, service, likesTestPost, math.MaxInt)

	// Newest first: the Like with no date of its own is dated when it was received
	require.Equal(t, []string{"https://remote.test/likes/no-date", "https://remote.test/likes/string-date"}, likes)
}

// TestQueryLikesBeforeDate_HonorsCutoff confirms that a cutoff keeps only the Likes before it
func TestQueryLikesBeforeDate_HonorsCutoff(t *testing.T) {

	service := newLikesTestService(t)

	saveLikesTestActivity(t, service, vocab.ActivityTypeLike, "https://remote.test/likes/older", likesTestPost, "2026-01-02T03:04:05Z")
	saveLikesTestActivity(t, service, vocab.ActivityTypeLike, "https://remote.test/likes/newer", likesTestPost, "2026-03-04T05:06:07Z")

	cutoff := time.Date(2026, time.February, 1, 0, 0, 0, 0, time.UTC).Unix()

	require.Equal(t, []string{"https://remote.test/likes/older"}, queryLikesTestIDs(t, service, likesTestPost, cutoff))
	require.Empty(t, queryLikesTestIDs(t, service, likesTestPost, 0))

	// The cutoff is exclusive
	older := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC).Unix()
	require.Empty(t, queryLikesTestIDs(t, service, likesTestPost, older))
	require.Equal(t, []string{"https://remote.test/likes/older"}, queryLikesTestIDs(t, service, likesTestPost, older+1))
}

// TestQueryLikesBeforeDate_NothingLiked confirms that a post with no Likes, and an empty URL,
// both return an empty list
func TestQueryLikesBeforeDate_NothingLiked(t *testing.T) {

	service := newLikesTestService(t)

	saveLikesTestActivity(t, service, vocab.ActivityTypeLike, "https://remote.test/likes/1", likesTestPost, nil)

	require.Empty(t, queryLikesTestIDs(t, service, "https://remote.test/notes/unliked", math.MaxInt))
	require.Empty(t, queryLikesTestIDs(t, service, "", math.MaxInt))
}

// TestQueryLikesBeforeDate_DeletedLike confirms that a Like removed from the cache, as an Undo
// removes it, leaves the list
func TestQueryLikesBeforeDate_DeletedLike(t *testing.T) {

	service := newLikesTestService(t)

	saveLikesTestActivity(t, service, vocab.ActivityTypeLike, "https://remote.test/likes/1", likesTestPost, nil)
	require.Len(t, queryLikesTestIDs(t, service, likesTestPost, math.MaxInt), 1)

	require.NoError(t, service.Delete("https://remote.test/likes/1"))
	require.Empty(t, queryLikesTestIDs(t, service, likesTestPost, math.MaxInt))
}

// TestQueryByContext_PrivateCopies confirms that a thread shows a User their own private copies
// beside the public documents, and shows another User, or no User, only the public ones.
func TestQueryByContext_PrivateCopies(t *testing.T) {

	service := newLikesTestService(t)
	alice := primitive.NewObjectID()
	bob := primitive.NewObjectID()

	const thread = "https://remote.test/contexts/1"

	publicNote := map[string]any{vocab.PropertyID: "https://remote.test/notes/public", vocab.PropertyType: vocab.ObjectTypeNote, vocab.PropertyContext: thread, vocab.PropertyTo: []any{vocab.NamespaceActivityStreamsPublic}}
	privateNote := map[string]any{vocab.PropertyID: "https://remote.test/notes/private", vocab.PropertyType: vocab.ObjectTypeNote, vocab.PropertyContext: thread, vocab.PropertyTo: []any{"https://localhost/@alice"}}

	require.NoError(t, service.Save(streams.NewDocument(publicNote)))
	require.NoError(t, service.SaveForUser(alice, streams.NewDocument(privateNote)))

	count := func(userID primitive.ObjectID) int {
		result, err := service.QueryByContext(t.Context(), userID, thread, 0, 16)
		require.NoError(t, err)
		return len(result)
	}

	require.Equal(t, 2, count(alice))
	require.Equal(t, 1, count(bob))
	require.Equal(t, 1, count(primitive.NilObjectID))
}

/******************************************
 * Helpers
 ******************************************/

// newLikesTestService returns an ActivityStream service whose cache is a new test database
func newLikesTestService(t *testing.T) *ActivityStream {

	t.Helper()

	server := mongodb.NewServer(newCycleTestDatabase(t))

	session, err := server.Session(t.Context())
	require.NoError(t, err)

	ruleService := NewRule()
	service := NewActivityStream()
	service.hostname = "localhost"
	service.carpool = clients.NewCarpool()
	service.ruleService = &ruleService
	service.getCommonDatabase = func() data.Server { return server }
	service.newSession = func(time.Duration) (data.Session, context.CancelFunc, error) {
		return session, func() {}, nil
	}

	return &service
}

// saveLikesTestActivity saves one reaction to an object, as an inbox saves the activity it receives.
// A nil published leaves the property out, as Mastodon does.
func saveLikesTestActivity(t *testing.T, service *ActivityStream, activityType string, activityID string, objectID string, published any) {

	t.Helper()

	value := map[string]any{
		vocab.PropertyID:     activityID,
		vocab.PropertyType:   activityType,
		vocab.PropertyActor:  "https://remote.test/@alice",
		vocab.PropertyObject: objectID,
	}

	if published != nil {
		value[vocab.PropertyPublished] = published
	}

	require.NoError(t, service.Save(streams.NewDocument(value)))
}

// queryLikesTestIDs returns the IDs of the Likes of a post before the cutoff, in the order returned
func queryLikesTestIDs(t *testing.T, service *ActivityStream, postURL string, cutoff int64) []string {

	t.Helper()

	done := make(channel.Done)
	defer close(done)

	result := make([]string, 0)

	for like := range service.QueryLikesBeforeDate(t.Context(), primitive.NilObjectID, postURL, cutoff, done) {
		require.Equal(t, vocab.ActivityTypeLike, like.Type())
		require.Equal(t, postURL, like.Object().ID())
		result = append(result, like.ID())
	}

	return result
}

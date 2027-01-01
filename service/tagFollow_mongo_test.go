package service

import (
	"context"
	"net/http"
	"testing"

	querysync "github.com/EmissarySocial/emissary/queries/sync"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestTagFollow_FollowAndUnfollow follows a tag once however often it's asked, finds its followers, and unfollows it
func TestTagFollow_FollowAndUnfollow(t *testing.T) {

	database := newDomainTestDatabase(t)
	require.NoError(t, querysync.TagFollow(context.Background(), database))
	session := newStreamTokenSession(t, database)

	service := NewTagFollow()
	alice := primitive.NewObjectID()
	bob := primitive.NewObjectID()

	// A tag needs a name
	err := service.Follow(session, alice, " # ")
	require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))

	// Following twice, in two spellings, makes one follow
	require.NoError(t, service.Follow(session, alice, "#Cats"))
	require.NoError(t, service.Follow(session, alice, "cats"))
	require.NoError(t, service.Follow(session, bob, "cats"))

	follows, err := service.QueryByUser(session, alice, 10)
	require.NoError(t, err)
	require.Len(t, follows, 1)
	require.Equal(t, "Cats", follows[0].Name)
	require.Equal(t, "cats", follows[0].Value)

	// Both followers are found by the tag's value
	followers, err := service.QueryByValues(session, []string{"cats", "dogs"})
	require.NoError(t, err)
	require.Len(t, followers, 2)

	// Unfollowing removes only that User's follow
	require.NoError(t, service.Unfollow(session, alice, "#CATS"))

	following, err := service.IsFollowing(session, alice, "cats")
	require.NoError(t, err)
	require.False(t, following)

	following, err = service.IsFollowing(session, bob, "cats")
	require.NoError(t, err)
	require.True(t, following)

	// The tag still has a follower until Bob leaves too
	followed, err := service.IsFollowedByAnyone(session, "cats")
	require.NoError(t, err)
	require.True(t, followed)

	require.NoError(t, service.Unfollow(session, bob, "cats"))

	followed, err = service.IsFollowedByAnyone(session, "cats")
	require.NoError(t, err)
	require.False(t, followed)
}

// newTaggedPost returns a public post with one #hashtag for each name
func newTaggedPost(names ...string) streams.Document {

	tags := make([]any, 0, len(names))

	for _, name := range names {
		tags = append(tags, map[string]any{vocab.PropertyType: vocab.LinkTypeHashtag, vocab.PropertyName: name})
	}

	return streams.NewDocument(map[string]any{
		vocab.PropertyID:   "https://remote.test/notes/1",
		vocab.PropertyType: vocab.ObjectTypeNote,
		vocab.PropertyTo:   vocab.NamespaceActivityStreamsPublic,
		vocab.PropertyTag:  tags,
	})
}

// TestTagFollow_QueueDelivery confirms that a post is offered only when someone here follows one of its
// tags, because the task fetches the post from its own server
func TestTagFollow_QueueDelivery(t *testing.T) {

	database := newDomainTestDatabase(t)
	require.NoError(t, querysync.TagFollow(context.Background(), database))
	session := newStreamTokenSession(t, database)
	alice := primitive.NewObjectID()

	// queued returns the tasks that one post adds to the queue
	queued := func(document streams.Document) []queue.Task {
		storage := &recordingStorage{}
		service := NewTagFollow()
		service.hostname = "local.test"
		service.queue = queue.New(queue.WithStorage(storage))
		t.Cleanup(service.queue.Stop)

		service.QueueDelivery(session, document, primitive.NilObjectID)
		return storage.tasks
	}

	service := NewTagFollow()

	// Nobody follows anything yet
	require.Empty(t, queued(newTaggedPost("#Cats")))

	// Someone follows a different tag
	require.NoError(t, service.Follow(session, alice, "#Dogs"))
	require.Empty(t, queued(newTaggedPost("#Cats")))

	// Someone follows the second of the post's tags
	require.NoError(t, service.Follow(session, alice, "#Cats"))
	tasks := queued(newTaggedPost("#Birds", "#CATS"))
	require.Len(t, tasks, 1)
	require.Equal(t, TaskDeliverToTagFollowers, tasks[0].Name)
	require.Equal(t, "https://remote.test/notes/1", tasks[0].Arguments["url"])

	// A post with no tags reaches nobody
	require.Empty(t, queued(newTaggedPost()))

	// The last follower leaves
	require.NoError(t, service.Unfollow(session, alice, "#Cats"))
	require.Empty(t, queued(newTaggedPost("#Cats")))
}

// TestTagFollow_QueueDelivery_LookupFails confirms that a post is still offered when its followers
// cannot be read, so a database error never loses it
func TestTagFollow_QueueDelivery_LookupFails(t *testing.T) {

	storage := &recordingStorage{}
	service := NewTagFollow()
	service.queue = queue.New(queue.WithStorage(storage))
	t.Cleanup(service.queue.Stop)

	service.QueueDelivery(brokenSession{}, newTaggedPost("#Cats"), primitive.NilObjectID)
	require.Len(t, storage.tasks, 1)
}

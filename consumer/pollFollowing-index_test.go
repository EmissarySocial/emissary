package consumer

import (
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestPollFollowingSignature pins the dedupe key that keeps an hourly sweep from queueing a
// second poll for a Following whose previous task is still working through turbine's retry
// chain. The chain can run ~4h15m, which outlasts the sweep interval (BUG-148).
func TestPollFollowingSignature(t *testing.T) {

	first := primitive.NewObjectID()
	second := primitive.NewObjectID()

	// The same Following always produces the same signature, so a duplicate enqueue collapses
	require.Equal(t, pollFollowingSignature(first), pollFollowingSignature(first))

	// RULE: Two different Followings must NEVER share a signature. A signature keyed on
	// anything coarser (the UserID, say) would collapse every follow of one User into a
	// single task and silently leave the rest unpolled.
	require.NotEqual(t, pollFollowingSignature(first), pollFollowingSignature(second))

	// The signature is namespaced by task name, so it cannot collide with another task type
	// that happens to key on the same ObjectID.
	require.Equal(t, "PollFollowing-Record:"+first.Hex(), pollFollowingSignature(first))

	// A zero ObjectID is still a distinct, non-empty signature rather than a bare prefix that
	// every uninitialized record would share.
	zero := pollFollowingSignature(primitive.NilObjectID)
	require.NotEmpty(t, zero)
	require.NotEqual(t, "PollFollowing-Record:", zero)

	// Signatures are unique across a batch, which is what makes per-record dedupe work at all
	seen := make(map[string]bool)
	for range 500 {
		signature := pollFollowingSignature(primitive.NewObjectID())
		require.False(t, seen[signature], "duplicate signature %s", signature)
		seen[signature] = true
	}
}

// TestPollFeedSignature pins the dedupe key that lets the database keep two sweeps from fetching one feed twice
func TestPollFeedSignature(t *testing.T) {

	first := pollFeedSignature("https://feed.example/rss")

	require.Equal(t, first, pollFeedSignature("https://feed.example/rss"))
	require.NotEqual(t, first, pollFeedSignature("https://feed.example/atom"))
	require.True(t, strings.HasPrefix(first, "PollFollowing-Feed:"))

	// A long address still makes a short signature
	long := pollFeedSignature("https://feed.example/" + strings.Repeat("a", 10_000))
	require.Len(t, long, len(first))

	// A feed's signature never collides with a Following's
	require.NotEqual(t, pollFollowingSignature(primitive.NewObjectID()), first)
}

// TestPollFeedURL pins which Followings the sweep groups by feed, and which are polled on their own
func TestPollFeedURL(t *testing.T) {

	// newFollowing returns a Following with the given method, status, and actor id
	newFollowing := func(method string, status string, profileURL string) *model.Following {
		following := model.NewFollowing()
		following.Method = method
		following.Status = status
		following.ProfileURL = profileURL
		return &following
	}

	const feedURL = "https://feed.example/rss"

	// A connected feed is grouped by its actor id
	require.Equal(t, feedURL, pollFeedURL(newFollowing(model.FollowingMethodPoll, model.FollowingStatusSuccess, feedURL)))
	require.Equal(t, feedURL, pollFeedURL(newFollowing(model.FollowingMethodPoll, model.FollowingStatusFailure, feedURL)))
	require.Equal(t, feedURL, pollFeedURL(newFollowing(model.FollowingMethodPoll, model.FollowingStatusPaused, feedURL)))

	// RULE: An ActivityPub Following, a Following that asks to resume, and one that never connected are polled on their own
	require.Empty(t, pollFeedURL(newFollowing(model.FollowingMethodActivityPub, model.FollowingStatusSuccess, feedURL)))
	require.Empty(t, pollFeedURL(newFollowing(model.FollowingMethodPoll, model.FollowingStatusDoResume, feedURL)))
	require.Empty(t, pollFeedURL(newFollowing("", model.FollowingStatusNew, "")))
}

// TestPollFollowingFeed_RequiresURL confirms that a feed task with no address fails without retrying
func TestPollFollowingFeed_RequiresURL(t *testing.T) {

	// The factory is nil on purpose: reaching the service at all would panic
	result := PollFollowing_Feed(nil, nil, mapof.Any{"hostname": "example.com"})
	require.Equal(t, queue.ResultStatusFailure, result.Status)
}

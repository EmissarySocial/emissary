package consumer

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// PollFollowing_Index begins the background scheduler that scans all Following records
// according to its own polling frequency
func PollFollowing_Index(factory *service.Factory, session data.Session, args mapof.Any) queue.Result {

	const location = "consumer.PollFollowing_Index"

	// Get a list of all Following records that can be polled
	followingService := factory.Following()
	followings, err := followingService.RangePollable(session)

	if err != nil {
		return queue.Error(derp.Wrap(err, location, "Listing pollable Following records"))
	}

	// RULE: The followers of one feed are polled by one task, which fetches the feed once
	feedURLs := make(map[string]struct{})

	for following := range followings {

		if feedURL := pollFeedURL(&following); feedURL != "" {
			feedURLs[feedURL] = struct{}{}
			continue
		}

		publishPollFollowing(factory, session, &following)
	}

	// Queue one poll for each feed
	for feedURL := range feedURLs {

		// RULE: The signature is how the database keeps two sweeps, on any server, from fetching one feed twice
		postcommit.Publish(session, factory.Queue(), "PollFollowing-Feed", mapof.Any{
			"hostname": factory.Hostname(),
			"url":      feedURL,
		}, queue.WithSignature(pollFeedSignature(feedURL)))
	}

	return queue.Success()
}

// pollFeedURL returns the feed that a Following is polled with, or an empty string for a
// Following that is polled on its own
func pollFeedURL(following *model.Following) string {

	// RULE: An ActivityPub Following has no feed
	if following.Method == model.FollowingMethodActivityPub {
		return ""
	}

	// RULE: A Following that asks to resume connects again, and may find another feed
	if following.Status == model.FollowingStatusDoResume {
		return ""
	}

	// A Following that never connected has no feed yet
	return following.ProfileURL
}

// publishPollFollowing queues the poll of one Following record, after the current transaction commits
func publishPollFollowing(factory *service.Factory, session data.Session, following *model.Following) {

	// RULE: The signature makes a sweep unable to duplicate a task that is still in flight.
	// A poll that returns queue.Error keeps its own task alive through turbine's retry
	// chain (up to ~4h15m), which outlasts many hourly sweeps.  See BUG-148.
	postcommit.Publish(session, factory.Queue(), "PollFollowing-Record", mapof.Any{
		"hostname":    factory.Hostname(),
		"userId":      following.UserID.Hex(),
		"followingId": following.FollowingID.Hex(),
	}, queue.WithSignature(pollFollowingSignature(following.FollowingID)))
}

// pollFeedSignature returns the queue signature that collapses duplicate polls of ONE feed
func pollFeedSignature(feedURL string) string {

	// The address is hashed, because a feed's address has no length limit
	hash := sha256.Sum256([]byte(feedURL))
	return "PollFollowing-Feed:" + hex.EncodeToString(hash[:])
}

// pollFollowingSignature returns the queue signature that collapses duplicate polls of ONE
// Following record.  The service owns it, because restarting a stalled load cancels that poll.
func pollFollowingSignature(followingID primitive.ObjectID) string {
	return service.PollFollowingSignature(followingID)
}

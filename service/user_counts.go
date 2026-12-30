package service

import (
	"github.com/EmissarySocial/emissary/queries"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

/******************************************
 * Follower, Following, and Rule Counts
 *
 * Each User stores how many Followers, Followings, and Rules
 * they have. A change to any of them queues a RecountUser task,
 * which counts all three. See AGENTS.md for the reasons.
 ******************************************/

// TaskRecountUser is the name of the task that recounts one User's Followers, Followings, and Rules
const TaskRecountUser = "RecountUser"

// RecountUserSignature returns the queue signature that merges the waiting recounts of ONE User
func RecountUserSignature(userID primitive.ObjectID) string {
	return TaskRecountUser + ":" + userID.Hex()
}

// QueueRecount queues one recount of a User's Followers, Followings, and Rules, which runs after
// the session's transaction commits, or right away when there is none
func (service *User) QueueRecount(session data.Session, userID primitive.ObjectID) {

	// RULE: The zero UserID names the domain, which stores no counts
	if userID.IsZero() {
		return
	}

	// The signature merges every recount that is waiting for the same User
	postcommit.Publish(session, service.queue, TaskRecountUser, mapof.Any{
		"hostname": service.hostname,
		"userId":   userID.Hex(),
	}, queue.WithSignature(RecountUserSignature(userID)))
}

// Recount stores how many Followers, Followings, and Rules a User has.  It writes only those three
// fields, and does nothing when the User is deleted.
func (service *User) Recount(session data.Session, userID primitive.ObjectID) error {

	const location = "service.User.Recount"

	users := service.collection(session)

	// RULE: Claim before counting.  Two recounts in transactions then conflict, and the later one
	// counts again, so an older number never replaces a newer one.
	claimed, err := queries.ClaimUserCounts(users, userID)

	if err != nil {
		return derp.Wrap(err, location, "Claiming User", userID)
	}

	// A deleted User has nothing to count
	if !claimed {
		return nil
	}

	if err := queries.SetFollowersCount(users, service.followerCollection(session), userID); err != nil {
		return derp.Wrap(err, location, "Counting Followers", userID)
	}

	if err := queries.SetFollowingCount(users, service.followingCollection(session), userID); err != nil {
		return derp.Wrap(err, location, "Counting Followings", userID)
	}

	if err := queries.SetRuleCount(users, service.ruleCollection(session), userID); err != nil {
		return derp.Wrap(err, location, "Counting Rules", userID)
	}

	// One, two, three.  Three counts!  Ah, ah, ah!
	return nil
}

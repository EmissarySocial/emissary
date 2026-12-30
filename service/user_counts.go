package service

import (
	"context"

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
 * they have. Inside a transaction, one RecountUser task counts
 * them after the commit. See AGENTS.md for the reasons.
 ******************************************/

// TaskRecountUser is the name of the task that recounts one User's Followers, Followings, and Rules
const TaskRecountUser = "RecountUser"

// RecountUserSignature returns the queue signature that merges the waiting recounts of ONE User
func RecountUserSignature(userID primitive.ObjectID) string {
	return TaskRecountUser + ":" + userID.Hex()
}

// recountsPausedKey is the context key that marks a session whose caller recounts the User itself
type recountsPausedKey struct{}

// pausedSession is a data.Session whose context tells the User service not to recount
type pausedSession struct {
	data.Session
}

// pauseRecounts returns the same session, marked so that removing a record does not recount its User
func pauseRecounts(session data.Session) data.Session {
	return pausedSession{Session: session}
}

// Context returns the wrapped session's context, marked as paused
func (session pausedSession) Context() context.Context {
	return context.WithValue(session.Session.Context(), recountsPausedKey{}, true)
}

// recountAfterCommit returns TRUE when the caller must not count now, because its transaction has
// queued a recount for after the commit, or because recounts are paused
func (service *User) recountAfterCommit(session data.Session, userID primitive.ObjectID) bool {

	ctx := session.Context()

	// Whoever paused the recounts counts once at the end
	if ctx.Value(recountsPausedKey{}) != nil {
		return true
	}

	// Outside a transaction, the caller counts at once
	if postcommit.From(ctx) == nil {
		return false
	}

	postcommit.Publish(session, service.queue, TaskRecountUser, mapof.Any{
		"hostname": service.hostname,
		"userId":   userID.Hex(),
	}, queue.WithSignature(RecountUserSignature(userID)))

	return true
}

// recountOnce recounts a User now, or after the commit when the session is inside a transaction
func (service *User) recountOnce(session data.Session, userID primitive.ObjectID) error {

	const location = "service.User.recountOnce"

	if service.recountAfterCommit(session, userID) {
		return nil
	}

	if err := service.Recount(session, userID); err != nil {
		return derp.Wrap(err, location, "Recounting User", userID)
	}

	return nil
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

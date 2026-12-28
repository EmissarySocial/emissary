package service

import (
	"slices"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// IsDirect returns TRUE if an activity belongs in the User's direct messages, and FALSE if it belongs
// in their newsfeed. Inbox.Save stores the same answer on the activity's row.
func (service *Inbox) IsDirect(session data.Session, userID primitive.ObjectID, activity streams.Document) bool {
	return service.isDirect(session, userID, activity, "")
}

// classify marks a new InboxActivity as direct or not
func (service *Inbox) classify(session data.Session, inboxActivity *model.InboxActivity) {

	// RULE: An activity is classified once, when it is received
	if !inboxActivity.IsNew() {
		return
	}

	// The stored activity has no client, so reading it makes no request
	activity := streams.NewDocument(inboxActivity.RawActivity)
	inboxActivity.IsDirect = service.isDirect(session, inboxActivity.UserID, activity, inboxActivity.MediaType)
}

// isDirect is IsDirect for a caller that already knows the media type of the activity's object
func (service *Inbox) isDirect(session data.Session, userID primitive.ObjectID, activity streams.Document, mediaType string) bool {

	// RULE: Anything MLS-encrypted is a private message, with no further test
	if mediaType == vocab.MediaTypeMLS {
		return true
	}

	userURL := service.userURL(userID)

	switch activity.Type() {

	case vocab.ActivityTypeUpdate:

		// RULE: An edit stays with the message it edits. Mastodon still sends the Update to a
		// person whose mention the edit removed, and its new addressing would read as a newsfeed post.
		if service.isDirectTarget(session, userID, activity.Object().ID()) {
			return true
		}

		return service.isDirectByAddressing(session, userID, activity)

	case vocab.ActivityTypeCreate:
		return service.isDirectByAddressing(session, userID, activity)
	}

	// RULE: Any other activity follows the message it acts on, or is direct when it names the User
	if activity.IsPublic() {
		return false
	}

	if service.isDirectTarget(session, userID, activity.Object().ID()) {
		return true
	}

	return slices.Contains(streams.DirectAudience(activity, streams.NilDocument()), userURL)
}

// isDirectByAddressing applies the addressing rule for a direct message to a Create or an Update
func (service *Inbox) isDirectByAddressing(session data.Session, userID primitive.ObjectID, activity streams.Document) bool {
	followersURL := service.followingService.FollowersURL(session, userID, activity.ActorID())
	return streams.IsDirectMessage(activity, activity.Object(), service.userURL(userID), followersURL)
}

// ContextOfMessage returns the context key of a direct message in the User's inbox, or "" when
// the inbox has no such message or the message names no context.
func (service *Inbox) ContextOfMessage(session data.Session, userID primitive.ObjectID, objectID string) string {

	const location = "service.Inbox.ContextOfMessage"

	if objectID == "" {
		return ""
	}

	criteria := exp.Equal("userId", userID).
		AndEqual("isDirect", true).
		AndEqual("objectId", objectID).
		AndEqual("activityType", vocab.ActivityTypeCreate)

	rows, err := service.Query(session, criteria, option.SortAsc("_id"), option.FirstRow())

	if err != nil {
		derp.Report(derp.Wrap(err, location, "Querying inbox for a direct message", "userId: "+userID.Hex()))
		return ""
	}

	for _, row := range rows {

		// The stored activity has no client, so reading it makes no request
		return streams.NewDocument(row.RawActivity).Object().ContextOrConversation()
	}

	return ""
}

// isDirectTarget returns TRUE if the User's inbox has a direct activity with the provided ID, or a direct message with that ID
func (service *Inbox) isDirectTarget(session data.Session, userID primitive.ObjectID, targetID string) bool {

	const location = "service.Inbox.isDirectTarget"

	if targetID == "" {
		return false
	}

	for _, field := range []string{"objectId", "activityId"} {

		criteria := exp.Equal("userId", userID).AndEqual("isDirect", true).AndEqual(field, targetID)
		count, err := service.Count(session, criteria)

		if err != nil {
			derp.Report(derp.Wrap(err, location, "Counting direct activities", "userId: "+userID.Hex()))
			return false
		}

		if count > 0 {
			return true
		}
	}

	return false
}

// userURL returns the actor URL of a User on this server
func (service *Inbox) userURL(userID primitive.ObjectID) string {
	return service.host + "/@" + userID.Hex()
}

// HasDirectObject returns TRUE if the User's inbox has a direct message that names the provided object
func (service *Inbox) HasDirectObject(session data.Session, userID primitive.ObjectID, objectID string) (bool, error) {

	const location = "service.Inbox.HasDirectObject"

	// RULE: An empty objectID would match every row that names no object
	if objectID == "" {
		return false, nil
	}

	// isDirect is sent as an equality, so the partial index idx_Inbox_Direct_Object serves it
	criteria := exp.Equal("userId", userID).
		AndEqual("isDirect", true).
		AndEqual("objectId", objectID)

	result, err := hasRecord(service.collection(session), criteria)

	if err != nil {
		return false, derp.Wrap(err, location, "Looking up direct messages by object", "userId: "+userID.Hex(), objectID)
	}

	return result, nil
}

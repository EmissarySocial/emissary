package service

import (
	"slices"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// normalizeDirectMessage rewrites a User's new plaintext message into the shape that other servers
// read as a direct message: `to` names every recipient, each has a Mention tag, there is no `cc`,
// and `context` and `conversation` are its context key.
func (service *Object) normalizeDirectMessage(session data.Session, userID primitive.ObjectID, activity streams.Document) error {

	const location = "service.Object.normalizeDirectMessage"

	object := activity.Object()

	// RULE: Only a readable message is rewritten. The server cannot read an MLS message, and
	// a KeyPackage or a Collection is not a message.
	if !object.IsMessageObject() || object.IsMLSMessage() {
		return nil
	}

	// RULE: The sender is not a recipient. Their own copy comes from Outbox2.loopback.
	senderURL := service.host + "/@" + userID.Hex()
	audience := streams.DirectAudience(activity, object)
	recipients := slices.DeleteFunc(slices.Clone(audience), func(actorID string) bool {
		return actorID == senderURL
	})

	// A note to oneself keeps its only addressee
	if len(recipients) == 0 {
		recipients = audience
	}

	objectValue := object.Map()
	objectValue[vocab.PropertyTo] = recipients
	objectValue[vocab.PropertyTag] = object.TagsWithMentions(recipients...)
	objectValue[vocab.PropertyDirectMessage] = true
	delete(objectValue, vocab.PropertyCC)

	// RULE: The context key goes out as `context` and as `conversation`, its alias, which is
	// the one Mastodon reads.
	contextKey, err := service.contextKeyFor(session, userID, object)

	if err != nil {
		return derp.Wrap(err, location, "Finding context key", "userId: "+userID.Hex())
	}

	if contextKey != "" {
		objectValue[vocab.PropertyContext] = contextKey
		objectValue[vocab.PropertyConversation] = contextKey
	}

	// The activity is addressed as its object is
	activityValue := activity.Map()
	activityValue[vocab.PropertyObject] = objectValue
	activityValue[vocab.PropertyTo] = recipients
	delete(activityValue, vocab.PropertyCC)

	if context, ok := objectValue[vocab.PropertyContext]; ok {
		activityValue[vocab.PropertyContext] = context
	}

	return nil
}

// contextKeyFor returns the context key that a User's new direct message leaves under: the one
// it names, or the one of the message it replies to, or the URL of a new Collection.
func (service *Object) contextKeyFor(session data.Session, userID primitive.ObjectID, object streams.Document) (string, error) {

	const location = "service.Object.contextKeyFor"

	if contextKey := object.ContextOrConversation(); contextKey != "" {
		return contextKey, nil
	}

	// RULE: A Mastodon app sends a reply with no context, so the reply takes its parent's
	if service.inboxService != nil {
		if contextKey := service.inboxService.ContextOfMessage(session, userID, object.InReplyTo().ID()); contextKey != "" {
			return contextKey, nil
		}
	}

	if service.collectionService == nil {
		return "", nil
	}

	// RULE: A message that starts a context gets a Collection of its User's, whose URL is the key
	collection, err := service.collectionService.CreateContext(session, userID)

	if err != nil {
		return "", derp.Wrap(err, location, "Creating context", "userId: "+userID.Hex())
	}

	return service.collectionService.ActivityPubURL(collection.UserID, collection.CollectionID), nil
}

package service

import (
	"iter"
	"maps"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/realtime"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/EmissarySocial/hannibal/datetime"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/benpate/uri"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Object manages all interactions with the Object collection
type Object struct {
	host              string
	collectionService *Collection
	inboxService      *Inbox
	locatorService    *Locator
	outbox2Service    *Outbox2
	queue             *queue.Queue
}

// NewObject returns a fully populated Object service
func NewObject() Object {
	return Object{}
}

/******************************************
 * Lifecycle Methods
 ******************************************/

// Refresh updates any stateful data that is cached inside this service.
func (service *Object) Refresh(factory *Factory) {
	service.host = factory.Host()
	service.collectionService = factory.Collection()
	service.inboxService = factory.Inbox()
	service.locatorService = factory.Locator()
	service.outbox2Service = factory.Outbox2()
	service.queue = factory.Queue()
}

// Close stops any background processes controlled by this service
func (service *Object) Close() {
	// Nothing to close
}

/******************************************
 * Common Data Methods
 ******************************************/

// collection returns the Object collection for the provided database session
func (service *Object) collection(session data.Session) data.Collection {
	return session.Collection("Object")
}

// Count returns the number of records that match the provided criteria
func (service *Object) Count(session data.Session, criteria exp.Expression) (int64, error) {
	return service.collection(session).Count(notDeleted(criteria))
}

// Range returns an iterator containing all of the Objects who match the provided criteria
func (service *Object) Range(session data.Session, criteria exp.Expression, options ...option.Option) (iter.Seq[model.Object], error) {

	iterator, err := service.collection(session).Iterator(notDeleted(criteria), options...)

	if err != nil {
		return nil, derp.Wrap(err, "service.Object.Range", "Creating iterator", criteria)
	}

	return RangeFunc(iterator, model.NewObject), nil
}

// Load retrieves an Object from the database
func (service *Object) Load(session data.Session, criteria exp.Expression, result *model.Object) error {
	if err := service.collection(session).Load(notDeleted(criteria), result); err != nil {
		return derp.Wrap(err, "service.Object.Load", "Loading Object", criteria)
	}

	return nil
}

// Save adds/updates an Object in the database
func (service *Object) Save(session data.Session, object *model.Object, note string) error {

	const location = "service.Object.Save"

	attributedToID := service.host + "/@" + object.UserID.Hex()
	objectID := attributedToID + "/pub/objects/" + object.ObjectID.Hex()

	// An Object decoded from "value": null has no map to stamp
	if object.Value == nil {
		object.Value = mapof.NewAny()
	}

	object.Value.SetString(vocab.PropertyAttributedTo, attributedToID)
	object.Value.SetString(vocab.PropertyID, objectID)

	// Save the value to the database
	if err := service.collection(session).Save(object, note); err != nil {
		return derp.Wrap(err, location, "Saving Object", "objectId: "+object.ObjectID.Hex(), note)
	}

	return nil
}

// Delete removes an Object from the database (virtual delete)
func (service *Object) Delete(session data.Session, object *model.Object, note string) error {

	if err := service.collection(session).Delete(object, note); err != nil {
		return derp.Wrap(err, "service.Object.Delete", "Deleting Object", "objectId: "+object.ObjectID.Hex(), note)
	}

	return nil
}

/******************************************
 * Custom Queries
 ******************************************/

// LoadByID loads a single model.Object object that matches the provided objectID
func (service *Object) LoadByID(session data.Session, userID primitive.ObjectID, objectID primitive.ObjectID, result *model.Object) error {
	criteria := exp.Equal("_id", objectID).AndEqual("userId", userID)
	return service.Load(session, criteria, result)
}

// LoadByToken loads a single model.Object object whose objectID matches the provided token string
func (service *Object) LoadByToken(session data.Session, userID primitive.ObjectID, token string, object *model.Object) error {

	objectID, err := primitive.ObjectIDFromHex(token)

	if err != nil {
		return derp.Wrap(err, "service.Object.LoadByToken", "Invalid ObjectID", "token", token, derp.WithNotFound())
	}

	return service.LoadByID(session, userID, objectID, object)
}

// RangeByUser returns an iterator containing all Objects created by the provided userID
func (service *Object) RangeByUser(session data.Session, userID primitive.ObjectID, options ...option.Option) (iter.Seq[model.Object], error) {
	criteria := exp.Equal("userId", userID)
	return service.Range(session, criteria, options...)
}

// DeleteByUserID deletes every Object that the provided User created (virtual delete)
func (service *Object) DeleteByUserID(session data.Session, userID primitive.ObjectID, note string) error {

	const location = "service.Object.DeleteByUserID"

	objects, err := service.RangeByUser(session, userID)

	if err != nil {
		return derp.Wrap(err, location, "Querying Objects", userID)
	}

	for object := range objects {
		if err := service.Delete(session, &object, note); err != nil {
			return derp.Wrap(err, location, "Deleting Object", object.ObjectID)
		}
	}

	return nil
}

/******************************************
 * Other Getters
 ******************************************/

// ActivityPubURL returns the ActivityPub URL of the provided Object
func (service *Object) ActivityPubURL(userID primitive.ObjectID, objectID primitive.ObjectID) string {
	return service.host + "/@" + userID.Hex() + "/pub/objects/" + objectID.Hex()
}

// CreateAddressed saves a User's Create activity's object as an Object only its recipients may read,
// puts the activity into the User's outbox for delivery, and returns both server-assigned URLs
func (service *Object) CreateAddressed(session data.Session, userID primitive.ObjectID, activity streams.Document) (objectURL string, activityURL string, err error) {

	const location = "service.Object.CreateAddressed"

	// RULE: Refuse a public activity BEFORE saving anything, so a refused post leaves no Object behind
	if activity.IsPublic() {
		return "", "", derp.NotImplemented(location, "Public notes are not supported at this time.")
	}

	// RULE: Refuse another actor's activity BEFORE saving too, as the outbox would refuse it afterward
	actorID, err := service.locatorService.ParseUser(activity.ActorID())

	if err != nil {
		return "", "", derp.Wrap(err, location, "Parsing userID from actorID", "actorID: "+activity.ActorID())
	}

	if actorID != userID {
		return "", "", derp.Forbidden(location, "Actor does not match authenticated user", "actorID: "+activity.ActorID())
	}

	// RULE: Every direct message leaves in one shape, whichever app wrote it
	if err := service.normalizeDirectMessage(session, userID, activity); err != nil {
		return "", "", derp.Wrap(err, location, "Normalizing direct message")
	}

	document := activity.Object()
	object := model.NewObject()

	// RULE: The server assigns the created object's canonical id, replacing any client-
	// provided value (ActivityPub §6). Recipients key incoming messages by this id, so it
	// must travel inside the delivered activity — not just the Location header.
	objectURL = service.ActivityPubURL(userID, object.ObjectID)
	objectValue := document.Map()
	objectValue[vocab.PropertyID] = objectURL
	activity.SetProperty(vocab.PropertyObject, objectValue)

	object.Context = document.Context()
	object.UserID = userID
	object.Permissions = document.Recipients()
	object.Value = objectValue

	// RULE: The author may read their own Object, whether or not it names them
	if authorURL := service.host + "/@" + userID.Hex(); object.Permissions.NotContains(authorURL) {
		object.Permissions = append(object.Permissions, authorURL)
	}

	if err := service.Save(session, &object, "Created via ActivityPub Outbox"); err != nil {
		return "", "", derp.Wrap(err, location, "Saving object", "objectId: "+object.ObjectID.Hex())
	}

	activityURL, err = service.outbox2Service.PutUserActivity(session, userID, activity)

	if err != nil {
		return "", "", derp.Wrap(err, location, "Putting activity into outbox")
	}

	// A sent direct message updates the sender's conversations in their other apps
	if document.Type() == vocab.ObjectTypeNote {
		service.publishDirectMessageSent(session, &object)
	}

	return objectURL, activityURL, nil
}

// UpdateAddressed merges a User's partial Update into one of their Objects (ActivityPub §6.3.1), puts
// the activity, carrying the whole merged object, into the User's outbox, and returns the activity's URL
func (service *Object) UpdateAddressed(session data.Session, userID primitive.ObjectID, activity streams.Document) (string, error) {

	const location = "service.Object.UpdateAddressed"

	// RULE: Refuse a public activity BEFORE loading anything, as CreateAddressed does
	if activity.IsPublic() {
		return "", derp.NotImplemented(location, "Public notes are not supported at this time.")
	}

	// RULE: A User may update only their own Objects
	document := activity.Object()
	ownerID, objectID, err := service.locatorService.ParseObject(document.ID())

	if err != nil {
		return "", derp.Wrap(err, location, "Parsing object ID")
	}

	if ownerID != userID {
		return "", derp.Forbidden(location, "Current User must own the Object being Updated")
	}

	// Load the Object being updated
	object := model.NewObject()

	if err := service.LoadByID(session, userID, objectID, &object); err != nil {
		return "", derp.Wrap(err, location, "Loading object", "objectId: "+objectID.Hex())
	}

	// RULE: Each top-level key replaces the stored one, and a null removes it. Nothing recurses.
	// The merge works on a copy, so a refused edit leaves the loaded Object untouched.
	value := mapof.NewAny()
	maps.Copy(value, object.Value)

	for key, property := range document.Map() {
		switch {

		// The server owns the Object's identity, and Save writes `id` back
		case key == vocab.PropertyID, key == vocab.PropertyID_Alternate:

		case property == nil:
			delete(value, key)

		default:
			value[key] = property
		}
	}

	// Stamp the time of the edit, which receivers show as "edited"
	value[vocab.PropertyUpdated] = datetime.Now()

	// RULE: An edit cannot make an addressed Object public
	merged := streams.NewDocument(value)

	if merged.IsPublic() {
		return "", derp.NotImplemented(location, "Public notes are not supported at this time.")
	}

	// Read permissions and context from the merged object, so an edit that leaves them out keeps them
	object.Value = value
	object.Permissions = merged.Recipients()
	object.Context = merged.Context()

	if err := service.Save(session, &object, "Updated via ActivityPub Outbox"); err != nil {
		return "", derp.Wrap(err, location, "Saving object", "objectId: "+object.ObjectID.Hex())
	}

	// Deliver the whole merged object (§6.3.1), not the part the client sent
	activity.SetProperty(vocab.PropertyObject, object.Value)
	activityURL, err := service.outbox2Service.PutUserActivity(session, userID, activity)

	if err != nil {
		return "", derp.Wrap(err, location, "Putting activity into outbox")
	}

	// Ch-ch-ch-changes
	return activityURL, nil
}

// publishDirectMessageSent sends a realtime nudge for a User's new direct message, published post-commit and inline
func (service *Object) publishDirectMessageSent(session data.Session, object *model.Object) {

	// Post-commit, so the nudge cannot arrive before the Object is visible; inline, because the
	// broker holds live sockets in this process
	postcommit.Publish(session, service.queue, "PublishRealtimeMessage", mapof.Any{
		"hostname": uri.Hostname(service.host),
		"objectId": object.UserID.Hex(),
		"recordId": object.ObjectID.Hex(),
		"topic":    realtime.TopicDirectMessageSent,
	}, queue.WithInline())
}

/******************************************
 * Permissions
 ******************************************/

// IsAllowed returns TRUE if the provided actor may read this Object
func (service *Object) IsAllowed(object *model.Object, actorID string) bool {

	// RULE: All requests match "Public"/anonymous role
	credentials := []string{
		vocab.NamespacePublic,
		vocab.NamespaceASPublic,
		vocab.NamespaceActivityStreamsPublic,
	}

	// RULE: If we have a valid actorID, also try to match it in the permissions.
	if actorID != "" {
		credentials = append(credentials, actorID)
	}

	return object.Permissions.ContainsAny(credentials...)
}

// NotAllowed returns TRUE if the provided actor may not read this Object
func (service *Object) NotAllowed(object *model.Object, actorID string) bool {
	return !service.IsAllowed(object, actorID)
}

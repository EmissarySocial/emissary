package service

import (
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/EmissarySocial/hannibal/collections"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/html"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/schema"
	"github.com/benpate/rosetta/sliceof"
	"github.com/benpate/turbine/queue"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

/******************************************
 * Starter Packs
 *
 * An admin pastes the address of an ActivityPub Collection
 * (such as a fedidevs.com starter pack) and tags it with
 * interests.  A background task copies its accounts here,
 * and new Users can follow them all during onboarding.
 ******************************************/

// TaskSyncStarterPack is the queue task that copies one StarterPack from its remote Collection
const TaskSyncStarterPack = "SyncStarterPack"

// TaskFollowStarterPackAccount is the queue task that makes one User follow one account from a StarterPack
const TaskFollowStarterPackAccount = "FollowStarterPackAccount"

// starterPackMaxAccounts caps how many accounts one StarterPack can hold, and so how many follows one click sends
const starterPackMaxAccounts = 200

// starterPackMaxResults caps how many StarterPacks one onboarding page shows
const starterPackMaxResults = 12

// StarterPack manages the Starter Packs that new Users can follow
type StarterPack struct {
	appClient func() streams.Client // Loads remote Collections and actors as the @application actor
	hostname  string
	queue     *queue.Queue
}

// NewStarterPack returns a fully initialized StarterPack service
func NewStarterPack() StarterPack {
	return StarterPack{}
}

/******************************************
 * Lifecycle Methods
 ******************************************/

// Refresh updates any stateful data that is cached inside this service
func (service *StarterPack) Refresh(factory *Factory) {
	service.appClient = factory.ActivityStream().AppClient
	service.hostname = factory.Hostname()
	service.queue = factory.Queue()
}

/******************************************
 * Common Data Methods
 ******************************************/

// collection returns the StarterPack collection for the provided database session
func (service *StarterPack) collection(session data.Session) data.Collection {
	return session.Collection("StarterPack")
}

// Count returns the number of StarterPacks that match the criteria
func (service *StarterPack) Count(session data.Session, criteria exp.Expression) (int64, error) {
	return service.collection(session).Count(notDeleted(criteria))
}

// Query returns the StarterPacks that match the criteria
func (service *StarterPack) Query(session data.Session, criteria exp.Expression, options ...option.Option) ([]model.StarterPack, error) {
	result := make([]model.StarterPack, 0)
	err := service.collection(session).Query(&result, notDeleted(criteria), options...)
	return result, err
}

// List returns an iterator over the StarterPacks that match the criteria
func (service *StarterPack) List(session data.Session, criteria exp.Expression, options ...option.Option) (data.Iterator, error) {
	return service.collection(session).Iterator(notDeleted(criteria), options...)
}

// Load retrieves one StarterPack from the database
func (service *StarterPack) Load(session data.Session, criteria exp.Expression, starterPack *model.StarterPack) error {

	if err := service.collection(session).Load(notDeleted(criteria), starterPack); err != nil {
		return derp.Wrap(err, "service.StarterPack.Load", "Loading StarterPack", criteria)
	}

	return nil
}

// Save validates and saves a StarterPack that an admin edited, then queues a sync from its remote Collection
func (service *StarterPack) Save(session data.Session, starterPack *model.StarterPack, note string) error {

	const location = "service.StarterPack.Save"

	// Keep the normalized interests in step with what the admin typed
	starterPack.SetInterests(starterPack.Interests)

	// Validate the admin's fields
	if err := service.Schema().Validate(starterPack); err != nil {
		return derp.Wrap(err, location, "Validating StarterPack", starterPack.StarterPackID)
	}

	// Save the StarterPack
	if err := service.collection(session).Save(starterPack, note); err != nil {
		return derp.Wrap(err, location, "Saving StarterPack", starterPack.StarterPackID)
	}

	// Copy its accounts once this commits, so a new or changed URL shows up right away
	service.QueueSync(session, starterPack.StarterPackID)

	// Packed and ready
	return nil
}

// Delete removes a StarterPack from the database (virtual delete)
func (service *StarterPack) Delete(session data.Session, starterPack *model.StarterPack, note string) error {

	if err := service.collection(session).Delete(starterPack, note); err != nil {
		return derp.Wrap(err, "service.StarterPack.Delete", "Deleting StarterPack", starterPack.StarterPackID)
	}

	return nil
}

/******************************************
 * Model Service Methods
 ******************************************/

// ObjectType returns the type of object that this service manages
func (service *StarterPack) ObjectType() string {
	return "StarterPack"
}

// ObjectNew returns a fully initialized model.StarterPack as a data.Object
func (service *StarterPack) ObjectNew() data.Object {
	result := model.NewStarterPack()
	return &result
}

// ObjectID returns the unique ID of the provided StarterPack. Implements the ModelService interface.
func (service *StarterPack) ObjectID(object data.Object) primitive.ObjectID {

	if starterPack, ok := object.(*model.StarterPack); ok {
		return starterPack.StarterPackID
	}

	return primitive.NilObjectID
}

// ObjectQuery returns every StarterPack that matches the criteria. Implements the ModelService interface.
func (service *StarterPack) ObjectQuery(session data.Session, result any, criteria exp.Expression, options ...option.Option) error {
	return service.collection(session).Query(result, notDeleted(criteria), options...)
}

// ObjectLoad retrieves one StarterPack as a data.Object. Implements the ModelService interface.
func (service *StarterPack) ObjectLoad(session data.Session, criteria exp.Expression) (data.Object, error) {
	result := model.NewStarterPack()
	err := service.Load(session, criteria, &result)
	return &result, err
}

// ObjectSave adds or updates a StarterPack. Implements the ModelService interface.
func (service *StarterPack) ObjectSave(session data.Session, object data.Object, comment string) error {
	if starterPack, ok := object.(*model.StarterPack); ok {
		return service.Save(session, starterPack, comment)
	}
	return derp.Internal("service.StarterPack.ObjectSave", "Invalid Object Type", object)
}

// ObjectDelete marks a StarterPack as deleted. Implements the ModelService interface.
func (service *StarterPack) ObjectDelete(session data.Session, object data.Object, comment string) error {
	if starterPack, ok := object.(*model.StarterPack); ok {
		return service.Delete(session, starterPack, comment)
	}
	return derp.Internal("service.StarterPack.ObjectDelete", "Invalid Object Type", object)
}

// ObjectUserCan refuses every action on a StarterPack outside the admin console.
// It is part of the ModelService interface
func (service *StarterPack) ObjectUserCan(object data.Object, authorization model.Authorization, action string) error {
	return derp.Unauthorized("service.StarterPack", "Not Authorized")
}

// Schema returns the rosetta schema that validates a StarterPack
func (service *StarterPack) Schema() schema.Schema {
	return schema.New(model.StarterPackSchema())
}

/******************************************
 * Custom Queries
 ******************************************/

// LoadByID retrieves one StarterPack using its unique ID
func (service *StarterPack) LoadByID(session data.Session, starterPackID primitive.ObjectID, starterPack *model.StarterPack) error {
	return service.Load(session, exp.Equal("_id", starterPackID), starterPack)
}

// QueryByInterests returns the synced StarterPacks that share at least one of the provided interest values
func (service *StarterPack) QueryByInterests(session data.Session, values []string) ([]model.StarterPack, error) {

	// RULE: No interests, no matches
	if len(values) == 0 {
		return make([]model.StarterPack, 0), nil
	}

	criteria := exp.In("interestValues", values).AndGreaterThan("syncDate", 0)
	return service.Query(session, criteria, option.SortAsc("rank"), option.MaxRows(starterPackMaxResults))
}

/******************************************
 * Background Tasks
 ******************************************/

// QueueSync asks the queue to copy one StarterPack from its remote Collection once this transaction commits
func (service *StarterPack) QueueSync(session data.Session, starterPackID primitive.ObjectID) {

	args := mapof.Any{"hostname": service.hostname, "starterPackId": starterPackID.Hex()}

	// The signature collapses repeats, so saving twice in a row syncs once
	postcommit.Publish(session, service.queue, TaskSyncStarterPack, args, queue.WithSignature(TaskSyncStarterPack+":"+service.hostname+":"+starterPackID.Hex()))
}

// QueueSyncAll asks the queue to copy every StarterPack from its remote Collection
func (service *StarterPack) QueueSyncAll(session data.Session) error {

	// Load every StarterPack
	starterPacks, err := service.Query(session, exp.All())

	if err != nil {
		return derp.Wrap(err, "service.StarterPack.QueueSyncAll", "Loading StarterPacks")
	}

	// Queue a sync for each one
	for _, starterPack := range starterPacks {
		service.QueueSync(session, starterPack.StarterPackID)
	}

	// Rinse and repeat
	return nil
}

// QueueFollowAll asks the queue to make the User follow every account in the StarterPack, one task per account
func (service *StarterPack) QueueFollowAll(session data.Session, userID primitive.ObjectID, starterPack *model.StarterPack) {

	for _, actorID := range starterPack.ActorIDs() {
		service.QueueFollow(session, userID, actorID)
	}
}

// QueueFollow asks the queue to make the User follow one account
func (service *StarterPack) QueueFollow(session data.Session, userID primitive.ObjectID, actorID string) {

	args := mapof.Any{"hostname": service.hostname, "userId": userID.Hex(), "actorId": actorID}

	// The signature collapses a double click, and two packs that share an account
	postcommit.Publish(session, service.queue, TaskFollowStarterPackAccount, args, queue.WithSignature(TaskFollowStarterPackAccount+":"+service.hostname+":"+userID.Hex()+":"+actorID))
}

// Sync copies a StarterPack's name, author, and accounts from its remote Collection.  When the
// Collection cannot be read, the last good accounts are kept and SyncError says why.
func (service *StarterPack) Sync(session data.Session, starterPack *model.StarterPack) error {

	const location = "service.StarterPack.Sync"

	// Load the remote Collection
	collection, err := service.appClient().Load(starterPack.URL)

	if err != nil {
		return service.saveSyncError(session, starterPack, derp.Wrap(err, location, "Loading Collection", starterPack.StarterPackID))
	}

	// RULE: A Collection with no accounts would empty a good copy, so it counts as a failure
	accounts := starterPackAccounts(collection)

	if len(accounts) == 0 {
		return service.saveSyncError(session, starterPack, derp.BadRequest(location, "This address has no accounts to follow", starterPack.StarterPackID))
	}

	// Copy the Collection into the StarterPack
	author := collection.AttributedTo().LoadLink()
	starterPack.Name = collection.Name()
	starterPack.Summary = html.ToText(collection.Summary()) // Plain text, because the remote server wrote it
	starterPack.AuthorID = author.ID()
	starterPack.AuthorName = author.Name()
	starterPack.AuthorUsername = author.UsernameOrID()
	starterPack.Accounts = accounts
	starterPack.SyncDate = time.Now().Unix()
	starterPack.SyncError = ""

	// Save directly, because Save would queue yet another sync
	if err := service.collection(session).Save(starterPack, "Synced"); err != nil {
		return derp.Wrap(err, location, "Saving StarterPack", starterPack.StarterPackID)
	}

	// Fresh off the press
	return nil
}

// saveSyncError records why a sync failed and keeps the last good accounts.
// It returns an error only when the record cannot be saved.
func (service *StarterPack) saveSyncError(session data.Session, starterPack *model.StarterPack, syncError error) error {

	// The admin reads a remote failure on the record, so it is not an error here

	starterPack.SyncError = derp.RootMessage(syncError)

	if err := service.collection(session).Save(starterPack, "Sync failed"); err != nil {
		return derp.Wrap(err, "service.StarterPack.saveSyncError", "Saving sync error", starterPack.StarterPackID, derp.RootMessage(syncError))
	}

	// Noted, and moving on
	return nil
}

// starterPackAccounts reads up to starterPackMaxAccounts actors from a Collection.
// An actor that cannot be loaded is still listed by its URL.
func starterPackAccounts(collection streams.Document) sliceof.Object[model.StarterPackAccount] {

	result := sliceof.NewObject[model.StarterPackAccount]()
	seen := make(map[string]bool)

	for item := range collections.RangeDocuments(collection, collections.WithMaxDocuments(starterPackMaxAccounts)) {

		// RULE: Each account is listed once, and must have an address
		actorID := item.ID()

		if actorID == "" || seen[actorID] {
			continue
		}

		seen[actorID] = true

		// Load the actor's name and avatar.  One that fails keeps its URL, since following it may work later
		account := model.StarterPackAccount{ActorID: actorID, Username: actorID}

		if actor, err := item.Load(); err == nil {
			account.Name = actor.Name()
			account.Username = actor.UsernameOrID()
			account.IconURL = actor.IconOrImage().URL()
		}

		result = append(result, account)
	}

	// Everybody in the pool
	return result
}

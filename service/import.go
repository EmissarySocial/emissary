package service

import (
	"iter"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/EmissarySocial/hannibal/collections"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/form"
	"github.com/benpate/remote"
	"github.com/benpate/remote/options"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/schema"
	"github.com/benpate/rosetta/sliceof"
	"github.com/benpate/turbine/queue"
	"github.com/benpate/uri"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"golang.org/x/oauth2"
)

// Import service brings a User's data here from another server
type Import struct {
	activityService   *ActivityStream
	attachmentService *Attachment
	importItemService *ImportItem
	locator           ImportableLocator
	queue             *queue.Queue
	host              string
}

// NewImport returns a fully populated Import service
func NewImport() Import {
	return Import{}
}

// Refresh populates additional services that may not have been initialized when the Import service was created
func (service *Import) Refresh(factory *Factory) {
	service.activityService = factory.ActivityStream()
	service.attachmentService = factory.Attachment()
	service.importItemService = factory.ImportItem()
	service.locator = factory.ImportableLocator()
	service.queue = factory.Queue()
	service.host = factory.Host()
}

/******************************************
 * Common Data Methods
 ******************************************/

// collection returns the Import collection for the provided database session
func (service *Import) collection(session data.Session) data.Collection {
	return session.Collection("Import")
}

// Query returns every Import that matches the provided criteria
func (service *Import) Query(session data.Session, criteria exp.Expression, options ...option.Option) ([]model.Import, error) {
	result := make([]model.Import, 0)
	err := service.collection(session).Query(&result, notDeleted(criteria), options...)
	return result, err
}

// Count returns the number of records that match the provided criteria
func (service *Import) Count(session data.Session, criteria exp.Expression) (int64, error) {
	return service.collection(session).Count(notDeleted(criteria))
}

// List returns an iterator containing all of the Imports who match the provided criteria
func (service *Import) List(session data.Session, criteria exp.Expression, options ...option.Option) (data.Iterator, error) {
	return service.collection(session).Iterator(notDeleted(criteria), options...)
}

// Range returns a Go 1.23 RangeFunc that iterates over the Import records that match the provided criteria
func (service *Import) Range(session data.Session, criteria exp.Expression, options ...option.Option) iter.Seq[model.Import] {

	return func(yield func(model.Import) bool) {

		// Retrieve the Imports from the database
		records, err := service.List(session, criteria, options...)

		// Soft fail.  Report, but do not crash.
		if err != nil {
			derp.Report(derp.Wrap(err, "service.Import.Range", "Creating iterator", criteria))
			return
		}

		defer derp.ReportFunc(records.Close)

		// Yield each import to the caller one-by-one
		for record := model.NewImport(); records.Next(&record); record = model.NewImport() {
			if !yield(record) {
				return
			}
		}
	}
}

// Load retrieves an Import from the database
func (service *Import) Load(session data.Session, criteria exp.Expression, record *model.Import) error {

	if err := service.collection(session).Load(notDeleted(criteria), record); err != nil {
		return derp.Wrap(err, "service.Import.Load", "Loading Import", criteria)
	}

	return nil
}

// Save adds/updates an Import in the database
func (service *Import) Save(session data.Session, record *model.Import, note string) error {

	const location = "service.Import.Save"

	// Validate the value before saving
	if err := service.Schema().Validate(record); err != nil {
		return derp.Wrap(err, location, "Invalid Import record", record.ImportID)
	}

	// Execute state changes
	if err := service.calcStateChange(session, record); err != nil {
		return derp.Wrap(err, location, "Calculating state change")
	}

	// Save the import to the database
	if err := service.collection(session).Save(record, note); err != nil {
		return derp.Wrap(err, location, "Saving Import", record.ImportID, note)
	}

	return nil
}

// Delete removes an Import from the database (virtual delete)
func (service *Import) Delete(session data.Session, record *model.Import, note string) error {

	const location = "service.Import.Delete"

	switch record.StateID {

	// If this is an "UNDO", then remove all records associated with this Import
	case model.ImportStateDoUndo:

		if err := service.doUndo(session, record); err != nil {
			return derp.Wrap(err, location, "Undoing Import")
		}

	// Otherwise, just remove the import and its items, but not imported records
	default:

		if err := service.importItemService.DeleteByImportID(session, record.UserID, record.ImportID); err != nil {
			return derp.Wrap(err, location, "Deleting related records", record.ImportID)
		}
	}

	// Mark this as "DELETED"
	record.StateID = model.ImportStateDeleted

	// Delete this Import
	if err := service.collection(session).Delete(record, note); err != nil {
		return derp.Wrap(err, location, "Deleting Import", record.ImportID, note)
	}

	// Hallelujah
	return nil
}

/******************************************
 * Model Service Methods
 ******************************************/

// ObjectType returns the type of object that this service manages
func (service *Import) ObjectType() string {
	return "Import"
}

// ObjectNew returns a fully initialized model.Import as a data.Object.
func (service *Import) ObjectNew() data.Object {
	result := model.NewImport()
	return &result
}

// ObjectID returns the ID of a record object
func (service *Import) ObjectID(object data.Object) primitive.ObjectID {

	if record, ok := object.(*model.Import); ok {
		return record.ImportID
	}

	return primitive.NilObjectID
}

// ObjectQuery returns every Import that matches the provided criteria. Implements the ModelService interface.
func (service *Import) ObjectQuery(session data.Session, result any, criteria exp.Expression, options ...option.Option) error {
	return service.collection(session).Query(result, notDeleted(criteria), options...)
}

// ObjectLoad retrieves a single Import as a data.Object. Implements the ModelService interface.
func (service *Import) ObjectLoad(session data.Session, criteria exp.Expression) (data.Object, error) {
	result := model.NewImport()
	err := service.Load(session, criteria, &result)
	return &result, err
}

// ObjectSave adds or updates a Import in the database. Implements the ModelService interface.
func (service *Import) ObjectSave(session data.Session, object data.Object, note string) error {
	if record, ok := object.(*model.Import); ok {
		return service.Save(session, record, note)
	}
	return derp.Internal("service.Import.ObjectSave", "Invalid object type", object)
}

// ObjectDelete marks a Import as deleted. Implements the ModelService interface.
func (service *Import) ObjectDelete(session data.Session, object data.Object, note string) error {
	if record, ok := object.(*model.Import); ok {
		return service.Delete(session, record, note)
	}
	return derp.Internal("service.Import.ObjectDelete", "Invalid object type", object)
}

// ObjectUserCan reports whether the provided Authorization may run an action on a Import. Implements the ModelService interface.
func (service *Import) ObjectUserCan(object data.Object, authorization model.Authorization, action string) error {
	return derp.Unauthorized("service.Import.ObjectUserCan", "Not Authorized")
}

// Schema returns the rosetta schema that describes a Import
func (service *Import) Schema() schema.Schema {
	return schema.New(model.ImportSchema())
}

/******************************************
 * Custom Queries
 ******************************************/

// QueryByUser queries all Import records that match the provided UserID
func (service *Import) QueryByUser(session data.Session, userID primitive.ObjectID) ([]model.Import, error) {
	criteria := exp.Equal("userId", userID)
	return service.Query(session, criteria)
}

// RangePurgable returns a Go 1.23 RangeFunc that iterates over all Import records
// that have passed their PurgeDate
func (service *Import) RangePurgable(session data.Session) iter.Seq[model.Import] {
	criteria := exp.LessThan("purgeDate", time.Now().Unix())
	return service.Range(session, criteria)
}

// LoadByID loads a single Import record based on the provided UserID and ImportID
func (service *Import) LoadByID(session data.Session, userID primitive.ObjectID, importID primitive.ObjectID, record *model.Import) error {
	criteria := exp.Equal("_id", importID).AndEqual("userId", userID)
	return service.Load(session, criteria, record)
}

// LoadByToken loads a single Import record based on the provided UserID and (string formatted ImportID)
func (service *Import) LoadByToken(session data.Session, userID primitive.ObjectID, token string, record *model.Import) error {

	importID, err := primitive.ObjectIDFromHex(token)

	if err != nil {
		return derp.Wrap(err, "service.Import.LoadByToken", "Import token must be a valid ObjectID", token)
	}

	return service.LoadByID(session, userID, importID, record)
}

// LoadBySourceURL loads a single Import record based on the provided User and SourceURL
func (service *Import) LoadBySourceURL(session data.Session, userID primitive.ObjectID, sourceURL string, record *model.Import) error {
	criteria := exp.Equal("sourceUrl", sourceURL).AndEqual("userId", userID)
	return service.Load(session, criteria, record)
}

// HardDeleteByID HARD DELETEs a single Import record based on the provided UserID and ImportID
func (service *Import) HardDeleteByID(session data.Session, userID primitive.ObjectID, importID primitive.ObjectID) error {
	criteria := exp.Equal("_id", importID).AndEqual("userId", userID)
	return service.collection(session).HardDelete(criteria)
}

// DeleteByUserID HARD DELETEs every Import into the provided User, with its items and stored credentials
func (service *Import) DeleteByUserID(session data.Session, userID primitive.ObjectID) error {

	const location = "service.Import.DeleteByUserID"

	// Remove the items first, so no Import is left pointing at nothing
	if err := service.importItemService.DeleteByUserID(session, userID); err != nil {
		return derp.Wrap(err, location, "Deleting ImportItems", userID)
	}

	// RULE: Hard delete, because an Import holds the source server's OAuth token
	if err := service.collection(session).HardDelete(exp.Equal("userId", userID)); err != nil {
		return derp.Wrap(err, location, "Deleting Imports", userID)
	}

	return nil
}

/******************************************
 * Custom Actions
 ******************************************/

// SetMessage updates the human-readable status message on an Import, and saves it
func (service *Import) SetMessage(session data.Session, record *model.Import, message string) error {
	record.Message = message
	return service.Save(session, record, "Update message")
}

// SetState moves an Import into a new state, clearing its status message
func (service *Import) SetState(session data.Session, record *model.Import, stateID string) error {
	record.StateID = stateID
	record.Message = ""
	return service.Save(session, record, "Update state")
}

/******************************************
 * State Machine
 ******************************************/

// calcStateChange performs additional actions on "transient" states that must be resolved into
// static states before saving
func (service *Import) calcStateChange(session data.Session, record *model.Import) error {

	switch record.StateID {

	case model.ImportStateDoAuthorize:
		return service.doAuthorize(record)

	case model.ImportStateDoImport:
		return service.doImport(session, record)

	case model.ImportStateDoMove:
		return service.doMove(record)

	case model.ImportStateDoUndo:
		return service.doUndo(session, record)
	}

	return nil
}

// doAuthorize manages the transient state change from "DO-AUTHORIZE"
// to "AUTHORIZING".
func (service *Import) doAuthorize(record *model.Import) error {

	const location = "service.Import.doAuthorize"
	var err error

	// Find the remote actor identified as the Source account
	client := service.activityService.AppClient()
	actor, err := client.Load(record.SourceID)

	if err != nil {
		record.StateID = model.ImportStateAuthorizationError
		record.Message = "The account you provided could not be found. Please enter a different account."
		return nil
	}

	// RULE: Require that the remote actor is a "Person"
	if actor.Type() != vocab.ActorTypePerson {
		record.StateID = model.ImportStateAuthorizationError
		record.Message = "The account you provided is not valid because it is a '" + actor.Type() + "' type record. You can only import from 'Person' accounts."
		return nil
	}

	// Generate the PKCE code_verifier for this authorization
	if err := record.NewOAuthVerifier(); err != nil {
		return derp.Wrap(err, location, "Generating PKCE code_verifier")
	}

	// Populate the Import record with the new OAuth configuration data
	record.StateID = model.ImportStateAuthorizing
	record.Message = ""

	record.OAuthConfig = oauth2.Config{
		ClientID:    service.host + "/oauth/metadata", // use new CIMD format (https://cimd.dev)
		RedirectURL: service.OAuthClientCallbackURL(),
		Scopes:      []string{"activitypub_account_portability"},
		Endpoint: oauth2.Endpoint{
			AuthURL:   actor.Endpoints().Get(vocab.EndpointOAuthAuthorization).String(),
			TokenURL:  actor.Endpoints().Get(vocab.EndpointOAuthToken).String(),
			AuthStyle: oauth2.AuthStyleInParams,
		},
	}

	// RULE: AuthURL cannot be empty
	if record.OAuthConfig.Endpoint.AuthURL == "" {
		record.StateID = model.ImportStateAuthorizationError
		record.Message = "The account you provided does not support account migration.  Actors must define an OAuth endpoint to be compatible. (AuthURL missing)"
		return nil
	}

	// RULE: TokenURL cannot be empty
	if record.OAuthConfig.Endpoint.TokenURL == "" {
		record.StateID = model.ImportStateAuthorizationError
		record.Message = "The account you provided does not support account migration.  Actors must define an OAuth endpoint to be compatible. (TokenURL missing)"
		return nil
	}

	// RULE: AuthURL and TokenURL MUST be hosted by the source actor's own origin. They come
	// straight from the remote actor's advertised endpoints, so pinning them to the actor's
	// origin stops a hostile actor from aiming the OAuth handshake at an unrelated (or internal)
	// host, and blocks a scheme-downgrade. The actor itself was loaded through the SSRF-guarded
	// ActivityStream client, so its origin is already known to be public.
	if uri.NotSameOrigin(record.OAuthConfig.Endpoint.AuthURL, actor.ID()) {
		record.StateID = model.ImportStateAuthorizationError
		record.Message = "The account you provided is not compatible with account migration. (The authorization endpoint must be hosted by the same server.)"
		return nil
	}

	if uri.NotSameOrigin(record.OAuthConfig.Endpoint.TokenURL, actor.ID()) {
		record.StateID = model.ImportStateAuthorizationError
		record.Message = "The account you provided is not compatible with account migration. (The token endpoint must be hosted by the same server.)"
		return nil
	}

	// Success
	return nil
}

// doImport manages the transient state change from "DO-IMPORT"
// to "IMPORTING"
func (service *Import) doImport(session data.Session, record *model.Import) error {

	// Start a background task (post-commit) to count all
	postcommit.Publish(
		session,
		service.queue,
		"ImportStartup",
		mapof.Any{
			"hostname": uri.Hostname(service.host),
			"userId":   record.UserID,
			"importId": record.ImportID,
		},
	)

	// This message will display in the UX
	record.Message = "Counting Importable Items..."
	record.StateID = model.ImportStateImporting
	return nil
}

// doMove finishes a move, and sets the Import's state to "DONE"
func (service *Import) doMove(record *model.Import) error {

	// Delete OAuth tokens since they're no longer valid
	record.ClearOAuthToken()

	// Update the state to "DONE"
	record.StateID = model.ImportStateDone

	// Set the purge date to 6 months from now
	record.PurgeDate = time.Now().AddDate(0, 6, 0).Unix()

	return nil
}

// doUndo manages the transient state change from "DO-UNDO"
// to deleted
func (service *Import) doUndo(session data.Session, record *model.Import) error {

	const location = "service.Import.doUndo"

	// Retrieve all ImportItems to undo
	items, err := service.importItemService.RangeByImportID(session, record.UserID, record.ImportID)

	if err != nil {
		return derp.Wrap(err, location, "Ranging over ImportItems", record.ImportID)
	}

	// RULE: Any failure fails the whole undo, so the transaction rolls back and the undo can run again
	for item := range items {
		if err := service.undoItem(session, &item); err != nil {
			return derp.Wrap(err, location, "Undoing ImportItem", item.ImportItemID)
		}
	}

	// Mark this record as "deleted"
	record.DeleteDate = time.Now().Unix()

	// Success!
	return nil
}

// undoItem removes the record that one ImportItem imported, and then the ImportItem itself
func (service *Import) undoItem(session data.Session, item *model.ImportItem) error {

	const location = "service.Import.undoItem"

	// Only a finished ImportItem created a record, and an unknown type created nothing
	if item.StateID == model.ImportItemStateDone {
		if importable, err := service.locator(item.Type); err == nil {
			if err := importable.UndoImport(session, item); err != nil {
				return derp.Wrap(err, location, "Removing imported record", item.LocalID)
			}
		}
	}

	if err := service.importItemService.Delete(session, item, "Undo"); err != nil {
		return derp.Wrap(err, location, "Deleting ImportItem", item.ImportItemID)
	}

	return nil
}

/******************************************
 * Import Attachments
 ******************************************/

// ImportAttachments copies the attachments of one imported item into the Stream it became
func (service *Import) ImportAttachments(session data.Session, importRecord *model.Import, importItem *model.ImportItem, stream *model.Stream) error {

	const location = "consumer.ImportAttachments"

	// RULE: Attachments are fetched with the source server's token, so there must be one
	accessToken, ok := importRecord.AccessToken()

	if !ok {
		return derp.BadRequest(location, "Import has no OAuth token", importRecord.ImportID)
	}

	// Load the /attachments collection using a default (un-cached) client
	client := streams.NewDefaultClient(options.BearerAuth(accessToken))
	collection, err := client.Load(importItem.ImportURL + "/attachments")

	if err != nil {
		return derp.Wrap(err, location, "Loading Attachments")
	}

	// Import each attachment in the collection
	for attachment := range collections.RangeDocuments(collection) {

		// RULE: Skip attachments hosted off the source account's origin. The attachment
		// collection is attacker-influenced, and the OAuth Bearer token below is scoped to
		// the source server, so it must never be forwarded to a third-party host.
		if uri.NotSameOrigin(attachment.ID(), importRecord.SourceURL) {
			derp.Report(derp.Forbidden(location, "Skipping cross-origin attachment", attachment.ID(), importRecord.SourceURL))
			continue
		}

		document := make([]byte, 0)
		txn := remote.Get(attachment.ID()).
			With(options.BearerAuth(accessToken)).
			Result(&document)

		if err := txn.Send(); err != nil {
			return derp.Wrap(err, location, "Retrieving document from source server")
		}

		// Import that attachment
		remoteID, remoteURL, localID, localURL, err := service.attachmentService.Import(
			session,
			importRecord,
			importItem,
			importItem.LocalID,
			document,
		)

		if err != nil {
			return derp.Wrap(err, location, "Importing document", remoteID, remoteURL, localID, localURL)
		}

		// Update mappings IF this attachment is named in the containing stream
		stream.UpdateAttachmentURLs(remoteURL, localURL)
		stream.UpdateAttachmentURLs(remoteID.Hex(), localID.Hex())
	}

	// Success
	return nil
}

/******************************************
 * Other Calculations
 ******************************************/

// CalcImportPlan locates the best collection to import for each kind of data
// that Emissary supports
func (service *Import) CalcImportPlan(actor streams.Document) sliceof.Object[form.LookupCode] {

	result := sliceof.NewObject[form.LookupCode]()
	migration := actor.Get(vocab.PropertyMigration)

	// First, try to retrieve the main User profile information
	if collection := migration.Get("emissary:user"); collection.NotNil() {
		result.Append(form.LookupCode{
			Group:       "Native",
			Icon:        "patch-check-fill",
			Label:       "User Profile",
			Description: "Maps your old Emissary profile to your new address.",
			Value:       "emissary:user",
			Href:        collection.String(),
		})
	}

	// Retrieve all posts
	if collection := migration.Get("emissary:stream"); collection.NotNil() {
		result.Append(form.LookupCode{
			Group:       "Native",
			Icon:        "patch-check-fill",
			Label:       "Posts",
			Description: "High-fidelity import of all posts and content uploaded to your Emissary profile.",
			Value:       "emissary:stream",
			Href:        collection.String(),
		})

	} else if collection := migration.Get("content"); collection.NotNil() {

		// If we don't have emissary:streams, then try to import standard ActivityPub content
		result.Append(form.LookupCode{
			Group:       "ActivityPub",
			Icon:        "activitypub",
			Label:       "Content",
			Description: "ActivityPub-compatible format. May lose some details in translation",
			Value:       "content",
			Href:        collection.String(),
		})
	}

	// Import Collections, and their items once the Collections exist
	if collection := migration.Get("emissary:collection"); collection.NotNil() {
		result.Append(form.LookupCode{
			Group:       "Native",
			Icon:        "patch-check-fill",
			Label:       "Collections",
			Description: "High-fidelity import of all custom Collections",
			Value:       "emissary:collection",
			Href:        collection.String(),
		})

		if collection := migration.Get("emissary:collectionItem"); collection.NotNil() {
			result.Append(form.LookupCode{
				Group:       "Native",
				Icon:        "patch-check-fill",
				Label:       "Collection Items",
				Description: "High-fidelity import of the contents of every Collection",
				Value:       "emissary:collectionItem",
				Href:        collection.String(),
			})
		}
	}

	// Import Follower records
	if collection := migration.Get("emissary:follower"); collection.NotNil() {
		result.Append(form.LookupCode{
			Group:       "Native",
			Icon:        "patch-check-fill",
			Label:       "Followers",
			Description: "Followers will be notified of this 'Move' but may not choose to re-follow your new account.",
			Value:       "emissary:follower",
			Href:        collection.String(),
		})
	}

	// Import Emissary Inbox Folders
	if collection := migration.Get("emissary:folder"); collection.NotNil() {
		result.Append(form.LookupCode{
			Group:       "Native",
			Icon:        "patch-check-fill",
			Label:       "Inbox Folders",
			Description: "High-fidelity import of all inbox Folders",
			Value:       "emissary:folder",
			Href:        collection.String(),
		})

		// Import Following records
		if collection := migration.Get("emissary:following"); collection.NotNil() {
			result.Append(form.LookupCode{
				Group:       "Native",
				Icon:        "patch-check-fill",
				Label:       "Following",
				Description: "Some accounts may require approval before accepting follow requests from your new account.",
				Value:       "emissary:following",
				Href:        collection.String(),
			})

			// Import Emissary Inbox Messsages IF we have Inbox Folders
			if collection := migration.Get("emissary:newsItem"); collection.NotNil() {
				result.Append(form.LookupCode{
					Group:       "Native",
					Icon:        "patch-check-fill",
					Label:       "Inbox Messages",
					Description: "High-fidelity import of your Emissary Inbox",
					Value:       "emissary:newsItem",
					Href:        collection.String(),
				})
			}
		}

	} else if collection := migration.Get("following"); collection.NotNil() {
		result.Append(form.LookupCode{
			Group:       "ActivityPub",
			Icon:        "activitypub",
			Label:       "Following",
			Description: "Some accounts may require approval before accepting follow requests from your new account.",
			Value:       "following",
			Href:        collection.String(),
		})
	}

	// Import the outbox. A server that is moving to Outbox2 exports both native collections, and
	// each holds different activities, so both are imported. Streams come first in this plan,
	// because an imported activity embeds the imported copy of its Stream.
	hasNativeOutbox := false

	if collection := migration.Get("emissary:outboxItem"); collection.NotNil() {
		hasNativeOutbox = true
		result.Append(form.LookupCode{
			Group:       "Native",
			Icon:        "patch-check-fill",
			Label:       "Outbox",
			Description: "High-fidelity import of Emissary Outbox.",
			Value:       "emissary:outboxItem",
			Href:        collection.String(),
		})
	}

	if collection := migration.Get("emissary:outboxMessage"); collection.NotNil() {
		hasNativeOutbox = true
		result.Append(form.LookupCode{
			Group:       "Native",
			Icon:        "patch-check-fill",
			Label:       "Outbox (earlier format)",
			Description: "High-fidelity import of Emissary Outbox.",
			Value:       "emissary:outboxMessage",
			Href:        collection.String(),
		})
	}

	// Without a native outbox, fall back to the standard ActivityPub collection
	if !hasNativeOutbox {
		if collection := migration.Get("outbox"); collection.NotNil() {
			result.Append(form.LookupCode{
				Group:       "ActivityPub",
				Icon:        "activitypub",
				Label:       "Outbox",
				Description: "ActivityPub-compatible format. May lose some details in translation",
				Value:       "outbox",
				Href:        collection.String(),
			})
		}
	}

	if collection := migration.Get("emissary:rule"); collection.NotNil() {
		result.Append(form.LookupCode{
			Group:       "Native",
			Icon:        "patch-check-fill",
			Label:       "Inbox Rules",
			Description: "High-fidelity import of all custom inbox Rules",
			Value:       "emissary:rule",
			Href:        collection.String(),
		})
	} else if collection := migration.Get("blocked"); collection.NotNil() {
		result.Append(form.LookupCode{
			Group:       "ActivityPub",
			Icon:        "activitypub",
			Label:       "Blocked Collection",
			Description: "Publicly available BLOCKS will be imported",
			Value:       "blocked",
			Href:        collection.String(),
		})
	}

	if collection := migration.Get("emissary:annotation"); collection.NotNil() {
		result.Append(form.LookupCode{
			Group:       "Native",
			Icon:        "patch-check-fill",
			Label:       "Notes",
			Description: "High-fidelity import of all Notes/Annotations",
			Value:       "emissary:annotation",
			Href:        collection.String(),
		})
	}

	// Import Emissay Merchant Accounts
	if collection := migration.Get("emissary:merchantAccount"); collection.NotNil() {
		result.Append(form.LookupCode{
			Group:       "Native",
			Icon:        "patch-check-fill",
			Label:       "Merchant Accounts",
			Description: "High-fidelity import of all Merchant Account settings",
			Value:       "emissary:merchantAccount",
			Href:        collection.String(),
		})

		// Products can be imported IF we have MerchantAccounts
		if collection := migration.Get("emissary:product"); collection.NotNil() {
			result.Append(form.LookupCode{
				Group:       "Native",
				Icon:        "patch-check-fill",
				Label:       "Products",
				Description: "High-fideltiy import of all Products",
				Value:       "emissary:product",
				Href:        collection.String(),
			})

			// Circles can be imported IF we have Products
			if collection := migration.Get("emissary:circle"); collection.NotNil() {
				result.Append(form.LookupCode{
					Group:       "Native",
					Icon:        "patch-check-fill",
					Label:       "Circles",
					Description: "High-fidelity import of all custom Circles",
					Value:       "emissary:circle",
					Href:        collection.String(),
				})

				// Privileges can be imported IF we have Circles
				if collection := migration.Get("emissary:privilege"); collection.NotNil() {
					result.Append(form.LookupCode{
						Group:       "Native",
						Icon:        "patch-check-fill",
						Label:       "Privileges",
						Description: "High-fidelity import of all Privileges/Purchases",
						Value:       "emissary:privilege",
						Href:        collection.String(),
					})
				}
			}
		}
	}

	// Import Emissary Responses
	if collection := migration.Get("emissary:response"); collection.NotNil() {
		result.Append(form.LookupCode{
			Group:       "Native",
			Icon:        "patch-check-fill",
			Label:       "Responses",
			Description: "High-fidelity import of all Responses received",
			Value:       "emissary:response",
			Href:        collection.String(),
		})
	}

	return result
}

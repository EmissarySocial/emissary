package service

import (
	"iter"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/schema"
	"github.com/benpate/rosetta/sliceof"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// importItemTypeUser is the Type of an ImportItem that brings a User's profile
const importItemTypeUser = "emissary:user"

// importItemTypeStream is the Type of an ImportItem that brings a Stream
const importItemTypeStream = "emissary:stream"

// importItemTypeCollection is the Type of an ImportItem that brings a Collection
const importItemTypeCollection = "emissary:collection"

// ImportItem manages all interactions with the ImportItem collection
type ImportItem struct {
}

// NewImportItem returns a fully populated ImportItem service
func NewImportItem() ImportItem {
	return ImportItem{}
}

/******************************************
 * Lifecycle Methods
 ******************************************/

// Refresh updates any stateful data that is cached inside this service.
func (service *ImportItem) Refresh(_ *Factory) {
	// Nothing to refresh
}

// Close stops any background processes controlled by this service
func (service *ImportItem) Close() {
	// Nothing to close
}

/******************************************
 * Common Data Methods
 ******************************************/

// collection returns the ImportItem collection for the provided database session
func (service *ImportItem) collection(session data.Session) data.Collection {
	return session.Collection("ImportItem")
}

// Count returns the number of records that match the provided criteria
func (service *ImportItem) Count(session data.Session, criteria exp.Expression) (int64, error) {
	return service.collection(session).Count(notDeleted(criteria))
}

// Range returns a Go 1.23 RangeFunc that iterates over the ImportItems that match the provided criteria
func (service *ImportItem) Range(session data.Session, criteria exp.Expression, options ...option.Option) (iter.Seq[model.ImportItem], error) {

	const location = "service.ImportItem.Range"

	iter, err := service.List(session, criteria, options...)

	if err != nil {
		return nil, derp.Wrap(err, location, "Listing records", criteria)
	}

	return RangeFunc(iter, model.NewImportItem), nil
}

// Query returns every ImportItem that matches the provided criteria
func (service *ImportItem) Query(session data.Session, criteria exp.Expression, options ...option.Option) ([]model.ImportItem, error) {
	result := make([]model.ImportItem, 0)
	err := service.collection(session).Query(&result, notDeleted(criteria), options...)
	return result, err
}

// List returns an iterator containing all of the ImportItems who match the provided criteria
func (service *ImportItem) List(session data.Session, criteria exp.Expression, options ...option.Option) (data.Iterator, error) {
	return service.collection(session).Iterator(notDeleted(criteria), options...)
}

// Load retrieves an ImportItem from the database
func (service *ImportItem) Load(session data.Session, criteria exp.Expression, result *model.ImportItem) error {
	if err := service.collection(session).Load(notDeleted(criteria), result); err != nil {
		return derp.Wrap(err, "service.ImportItem.Load", "Loading ImportItem", criteria)
	}

	return nil
}

// Save adds/updates an ImportItem in the database
func (service *ImportItem) Save(session data.Session, item *model.ImportItem, note string) error {

	const location = "service.ImportItem.Save"

	// Validate the value before saving
	if err := service.Schema().Validate(item); err != nil {
		return derp.Wrap(err, location, "Validating ImportItem", item.ImportItemID)
	}

	// Save the value to the database
	if err := service.collection(session).Save(item, note); err != nil {
		return derp.Wrap(err, location, "Saving ImportItem", item.ImportItemID, note)
	}

	return nil
}

// Delete removes an ImportItem from the database (virtual delete)
func (service *ImportItem) Delete(session data.Session, item *model.ImportItem, note string) error {

	if err := service.collection(session).Delete(item, note); err != nil {
		return derp.Wrap(err, "service.ImportItem.Delete", "Deleting ImportItem", item.ImportItemID, note)
	}

	// TODO: HIGH: Also remove connections to Users that still use this ImportItem
	// TODO: HIGH: Also remove connections to Streams that still use this ImportItem

	return nil
}

/******************************************
 * Model Service Methods
 ******************************************/

// ObjectType returns the type of object that this service manages
func (service *ImportItem) ObjectType() string {
	return "ImportItem"
}

// ObjectNew returns a fully initialized model.ImportItem as a data.Object.
func (service *ImportItem) ObjectNew() data.Object {
	result := model.NewImportItem()
	return &result
}

// ObjectID returns the unique ID of the provided ImportItem. Implements the ModelService interface.
func (service *ImportItem) ObjectID(object data.Object) primitive.ObjectID {

	if item, ok := object.(*model.ImportItem); ok {
		return item.ImportItemID
	}

	return primitive.NilObjectID
}

// ObjectQuery returns every ImportItem that matches the provided criteria. Implements the ModelService interface.
func (service *ImportItem) ObjectQuery(session data.Session, result any, criteria exp.Expression, options ...option.Option) error {
	return service.collection(session).Query(result, notDeleted(criteria), options...)
}

// ObjectLoad retrieves a single ImportItem as a data.Object. Implements the ModelService interface.
func (service *ImportItem) ObjectLoad(session data.Session, criteria exp.Expression) (data.Object, error) {
	result := model.NewImportItem()
	err := service.Load(session, criteria, &result)
	return &result, err
}

// ObjectSave adds or updates a ImportItem in the database. Implements the ModelService interface.
func (service *ImportItem) ObjectSave(session data.Session, object data.Object, comment string) error {
	if item, ok := object.(*model.ImportItem); ok {
		return service.Save(session, item, comment)
	}
	return derp.Internal("service.ImportItem.ObjectSave", "Invalid Object Type", object)
}

// ObjectDelete marks a ImportItem as deleted. Implements the ModelService interface.
func (service *ImportItem) ObjectDelete(session data.Session, object data.Object, comment string) error {
	if item, ok := object.(*model.ImportItem); ok {
		return service.Delete(session, item, comment)
	}
	return derp.Internal("service.ImportItem.ObjectDelete", "Invalid Object Type", object)
}

// ObjectUserCan reports whether the provided Authorization may run an action on a ImportItem. Implements the ModelService interface.
func (service *ImportItem) ObjectUserCan(object data.Object, authorization model.Authorization, action string) error {
	return derp.Unauthorized("service.ImportItem", "Not Authorized")
}

// Schema returns a validating schema for ImportItems
func (service *ImportItem) Schema() schema.Schema {
	return schema.New(model.ImportItemSchema())
}

/******************************************
 * Custom Queries
 ******************************************/

// LoadByID loads a single model.ImportItem object that matches the provided itemID
func (service *ImportItem) LoadByID(session data.Session, itemID primitive.ObjectID, result *model.ImportItem) error {
	criteria := exp.Equal("_id", itemID)
	return service.Load(session, criteria, result)
}

// LoadByRemoteID loads a single Import record based on the provided UserID and RemoteID
func (service *ImportItem) LoadByRemoteID(session data.Session, userID primitive.ObjectID, remoteID primitive.ObjectID, result *model.ImportItem) error {
	criteria := exp.Equal("remoteId", remoteID).AndEqual("userId", userID)
	return service.Load(session, criteria, result)
}

// LoadByRemoteURL loads a single ImportItem based on the original URL from the remote server
func (service *ImportItem) LoadByRemoteURL(session data.Session, remoteURL string, result *model.ImportItem) error {
	criteria := exp.Equal("remoteUrl", remoteURL)
	return service.Load(session, criteria, result)
}

// LoadNext retrieves the next "NEW" ImportItem from the database
func (service *ImportItem) LoadNext(session data.Session, userID primitive.ObjectID, importID primitive.ObjectID, result *model.ImportItem) error {

	criteria := exp.
		Equal("userId", userID).
		AndEqual("stateId", model.ImportItemStateNew).
		AndEqual("importId", importID)

	// RULE: Import in the order the items were created, which is the order of the import plan.
	// An item that refers to another, such as an outbox activity to its Stream, must come second.
	if err := service.collection(session).Load(notDeleted(criteria), result, option.SortAsc("_id")); err != nil {
		return derp.Wrap(err, "service.ImportItem.LoadNext", "Loading next ImportItem", "importId: "+importID.Hex())
	}

	return nil
}

// RangeByImportID returns an iterator for all ImportItems that match the provided UserID and ImportID
func (service *ImportItem) RangeByImportID(session data.Session, userID primitive.ObjectID, importID primitive.ObjectID) (iter.Seq[model.ImportItem], error) {
	criteria := exp.Equal("userId", userID).AndEqual("importId", importID)
	return service.Range(session, criteria)
}

// RangeErrorsByImportID returns the ImportItems of the provided UserID and ImportID that ended in an error
func (service *ImportItem) RangeErrorsByImportID(session data.Session, userID primitive.ObjectID, importID primitive.ObjectID) (sliceof.Object[model.ImportItem], error) {

	criteria := exp.Equal("userId", userID).
		AndEqual("importId", importID).
		AndEqual("stateId", model.ImportItemStateError)

	return service.Query(session, criteria)
}

// DeleteByImportID HARD DELETEs all ImportItems that match the provided UserID and ImportID
func (service *ImportItem) DeleteByImportID(session data.Session, userID primitive.ObjectID, importID primitive.ObjectID) error {

	const location = "service.ImportItem.DeleteByImportID"

	criteria := exp.Equal("importId", importID).
		AndEqual("userId", userID)

	if err := service.collection(session).HardDelete(criteria); err != nil {
		return derp.Wrap(err, location, "Deleting ImportItems", criteria)
	}

	// Success.
	return nil
}

// DeleteByUserID HARD DELETEs every ImportItem that belongs to the provided User
func (service *ImportItem) DeleteByUserID(session data.Session, userID primitive.ObjectID) error {

	if err := service.collection(session).HardDelete(exp.Equal("userId", userID)); err != nil {
		return derp.Wrap(err, "service.ImportItem.DeleteByUserID", "Deleting ImportItems", userID)
	}

	return nil
}

// loadImported retrieves the finished ImportItem that brought a remote ID, in the same Import as the current ImportItem.
// It returns a NotFound error for an ID that this Import did not bring.
func (service *ImportItem) loadImported(session data.Session, current *model.ImportItem, userID primitive.ObjectID, remoteID primitive.ObjectID, result *model.ImportItem) error {

	const location = "service.ImportItem.loadImported"

	// RULE: A zero ID names nothing, but would match an ImportItem that is still waiting
	if remoteID.IsZero() {
		return derp.NotFound(location, "Remote ID cannot be zero", "userID: "+userID.Hex())
	}

	criteria := exp.Equal("remoteId", remoteID).
		AndEqual("userId", userID).
		AndEqual("importId", current.ImportID).
		AndEqual("stateId", model.ImportItemStateDone)

	if err := service.Load(session, criteria, result); err != nil {
		return derp.Wrap(err, location, "Loading ImportItem", "userID: "+userID.Hex(), "remoteID: "+remoteID.Hex())
	}

	return nil
}

// mapRemoteID replaces the ID of an imported record with its local ID
func (service *ImportItem) mapRemoteID(session data.Session, userID primitive.ObjectID, value *primitive.ObjectID) error {

	const location = "service.ImportItem.mapRemoteID"

	importItem := model.NewImportItem()

	// Load the ImportItem using the value as the sourceID
	if err := service.LoadByRemoteID(session, userID, *value, &importItem); err != nil {
		return derp.Wrap(err, location, "Loading Import Item", "userID: "+userID.Hex(), "remoteID: "+value.Hex())
	}

	// Set the value to the localID
	*value = importItem.LocalID

	return nil
}

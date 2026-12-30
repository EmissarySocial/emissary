package service

import (
	"iter"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/collection"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/ranges"
	"github.com/benpate/rosetta/schema"
	"github.com/benpate/rosetta/sliceof"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// CollectionItem defines a service that can send and receive collectionItem data
type CollectionItem struct {
	collectionService *Collection
	importItemService *ImportItem
	streamService     *Stream
	host              string
}

// NewCollectionItem returns a fully initialized CollectionItem service
func NewCollectionItem() CollectionItem {
	return CollectionItem{}
}

/******************************************
 * Lifecycle Methods
 ******************************************/

// Refresh updates any stateful data that is cached inside this service.
func (service *CollectionItem) Refresh(factory *Factory) {
	service.host = factory.Host()
	service.collectionService = factory.Collection()
	service.importItemService = factory.ImportItem()
	service.streamService = factory.Stream()
}

// Close stops any background processes controlled by this service
func (service *CollectionItem) Close() {
	// Nothin to do here.
}

/******************************************
 * Common Data Methods
 ******************************************/

// Count returns the number of CollectionItems that match the provided criteria
func (service *CollectionItem) Count(session data.Session, criteria exp.Expression) (int64, error) {
	return service.collection(session).Count(notDeleted(criteria))
}

// Query returns a slice containing all of the CollectionItems that match the provided criteria
func (service *CollectionItem) Query(session data.Session, criteria exp.Expression, options ...option.Option) ([]model.CollectionItem, error) {
	result := make([]model.CollectionItem, 0)
	err := service.collection(session).Query(&result, notDeleted(criteria), options...)
	return result, err
}

// Range returns an iterator containing all of the CollectionItems who match the provided criteria
func (service *CollectionItem) Range(session data.Session, criteria exp.Expression, options ...option.Option) (iter.Seq[model.CollectionItem], error) {

	iter, err := service.List(session, criteria, options...)

	if err != nil {
		return nil, derp.Wrap(err, "service.CollectionItem.Range", "Creating iterator", criteria)
	}

	return RangeFunc(iter, model.NewCollectionItem), nil
}

// List returns an iterator containing all of the CollectionItems that match the provided criteria
func (service *CollectionItem) List(session data.Session, criteria exp.Expression, options ...option.Option) (data.Iterator, error) {
	return service.collection(session).Iterator(notDeleted(criteria), options...)
}

// Load retrieves an CollectionItem from the database
func (service *CollectionItem) Load(session data.Session, criteria exp.Expression, collectionItem *model.CollectionItem) error {

	if err := service.collection(session).Load(notDeleted(criteria), collectionItem); err != nil {
		return derp.Wrap(err, "service.CollectionItem.Load", "Loading CollectionItem", criteria)
	}

	return nil
}

// Save adds/updates an CollectionItem in the database
func (service *CollectionItem) Save(session data.Session, collectionItem *model.CollectionItem, note string) error {

	const location = "service.CollectionItem.Save"

	// Validate the value before saving
	if err := service.Schema().Validate(collectionItem); err != nil {
		return derp.Wrap(err, location, "Validating CollectionItem", collectionItem)
	}

	// Save the value to the database
	if err := service.collection(session).Save(collectionItem, note); err != nil {
		return derp.Wrap(err, location, "Saving CollectionItem", collectionItem, note)
	}

	return nil
}

// Delete removes a CollectionItem from the database (hard delete), refreshes its Collection's
// `totalItems`, and runs the side effects that its collection type requires.
func (service *CollectionItem) Delete(session data.Session, collectionItem *model.CollectionItem, note string) error {

	const location = "service.CollectionItem.Delete"

	// Delete the CollectionItem, with the side effects of its collection type
	if err := service.remove(session, collectionItem); err != nil {
		return derp.Wrap(err, location, "Removing CollectionItem", collectionItem)
	}

	// Keep the W3C-required `totalItems` accurate (D9)
	if err := service.collectionService.RefreshTotalItems(session, collectionItem.CollectionID); err != nil {
		return derp.Wrap(err, location, "Refreshing collection totalItems", collectionItem.CollectionID)
	}

	// Gone, but not forgotten.  Actually, forgotten.
	return nil
}

// remove hard-deletes a CollectionItem and runs the side effects that its collection type requires.
// It leaves `totalItems` alone, for a caller that is about to delete the whole Collection.
func (service *CollectionItem) remove(session data.Session, collectionItem *model.CollectionItem) error {

	const location = "service.CollectionItem.remove"

	// Delete this CollectionItem from the database
	if err := service.collection(session).HardDelete(exp.Equal("_id", collectionItem.CollectionItemID)); err != nil {
		return derp.Wrap(err, location, "Deleting CollectionItem", collectionItem)
	}

	// Only a quote has side effects, for now
	if collectionItem.CollectionType != model.CollectionTypeQuotes {
		return nil
	}

	// RULE: A deleted quote is a revoked quote, whichever path deleted it (FEP-044f)
	if err := service.streamService.RevokeQuote(session, collectionItem); err != nil {
		return derp.Wrap(err, location, "Revoking quote", collectionItem)
	}

	// Unquote.
	return nil
}

// collection returns the CollectionItem collection for the provided database session
func (service *CollectionItem) collection(session data.Session) data.Collection {
	return session.Collection("CollectionItem")
}

/******************************************
 * Special Case Methods
 ******************************************/

// QueryIDOnly returns a slice of IDOnly documents that match the provided criteria
func (service *CollectionItem) QueryIDOnly(session data.Session, criteria exp.Expression, options ...option.Option) (sliceof.Object[model.IDOnly], error) {
	result := make([]model.IDOnly, 0)
	options = append(options, option.Fields("_id"))
	err := service.collection(session).Query(&result, notDeleted(criteria), options...)
	return result, err
}

// HardDeleteByID deletes one of a User's CollectionItems, with the same side effects as Delete.
// It does nothing when the User owns no such item.
func (service *CollectionItem) HardDeleteByID(session data.Session, userID primitive.ObjectID, collectionItemID primitive.ObjectID) error {

	const location = "service.CollectionItem.HardDeleteByID"

	// Load the CollectionItem, because its side effects depend on its collection type
	collectionItem := model.NewCollectionItem()

	if err := service.LoadByUserID(session, userID, collectionItemID, &collectionItem); err != nil {

		// An item that is already gone needs no deleting
		if derp.IsNotFound(err) {
			return nil
		}

		return derp.Wrap(err, location, "Loading CollectionItem", "userID: "+userID.Hex(), "collectionItemID: "+collectionItemID.Hex())
	}

	// Delete it
	if err := service.Delete(session, &collectionItem, "Hard delete"); err != nil {
		return derp.Wrap(err, location, "Deleting CollectionItem", "userID: "+userID.Hex(), "collectionItemID: "+collectionItemID.Hex())
	}

	return nil
}

/******************************************
 * Generic Data Methods
 ******************************************/

// ObjectType returns the type of object that this service manages
func (service *CollectionItem) ObjectType() string {
	return "CollectionItem"
}

// ObjectNew returns a fully initialized model.CollectionItem as a data.Object.
func (service *CollectionItem) ObjectNew() data.Object {
	result := model.NewCollectionItem()
	return &result
}

// ObjectID returns the unique ID of the provided CollectionItem. Implements the ModelService interface.
func (service *CollectionItem) ObjectID(object data.Object) primitive.ObjectID {

	if collectionItem, ok := object.(*model.CollectionItem); ok {
		return collectionItem.CollectionItemID
	}

	return primitive.NilObjectID
}

// ObjectQuery returns every CollectionItem that matches the provided criteria. Implements the ModelService interface.
func (service *CollectionItem) ObjectQuery(session data.Session, result any, criteria exp.Expression, options ...option.Option) error {
	return service.collection(session).Query(result, notDeleted(criteria), options...)
}

// ObjectLoad retrieves a single CollectionItem as a data.Object. Implements the ModelService interface.
func (service *CollectionItem) ObjectLoad(session data.Session, criteria exp.Expression) (data.Object, error) {
	result := model.NewCollectionItem()
	err := service.Load(session, criteria, &result)
	return &result, err
}

// ObjectSave adds or updates a CollectionItem in the database. Implements the ModelService interface.
func (service *CollectionItem) ObjectSave(session data.Session, object data.Object, note string) error {

	if collectionItem, ok := object.(*model.CollectionItem); ok {
		return service.Save(session, collectionItem, note)
	}
	return derp.Internal("service.CollectionItem.ObjectSave", "Invalid object type", object)
}

// ObjectDelete removes a CollectionItem from the database. Implements the ModelService interface.
func (service *CollectionItem) ObjectDelete(session data.Session, object data.Object, note string) error {
	if collectionItem, ok := object.(*model.CollectionItem); ok {
		return service.Delete(session, collectionItem, note)
	}
	return derp.Internal("service.CollectionItem.ObjectDelete", "Invalid object type", object)
}

// ObjectUserCan reports whether the provided Authorization may run an action on a CollectionItem. Implements the ModelService interface.
func (service *CollectionItem) ObjectUserCan(object data.Object, authorization model.Authorization, action string) error {
	return derp.Unauthorized("service.CollectionItem", "Not Authorized")
}

// Schema returns the rosetta schema that describes a CollectionItem
func (service *CollectionItem) Schema() schema.Schema {
	return schema.New(model.CollectionItemSchema())
}

/******************************************
 * Custom Queries
 ******************************************/

// LoadByID loads a single CollectionItem by its parent ID and CollectionItem ID. Returns an error if not found.
func (service *CollectionItem) LoadByID(session data.Session, parentID primitive.ObjectID, collectionItemID primitive.ObjectID, collectionItem *model.CollectionItem) error {
	criteria := exp.Equal("parentId", parentID).AndEqual("_id", collectionItemID)
	return service.Load(session, criteria, collectionItem)
}

// LoadByUserID loads a single CollectionItem that the provided User owns. Returns an error if not found.
func (service *CollectionItem) LoadByUserID(session data.Session, userID primitive.ObjectID, collectionItemID primitive.ObjectID, collectionItem *model.CollectionItem) error {
	criteria := exp.Equal("userId", userID).AndEqual("_id", collectionItemID)
	return service.Load(session, criteria, collectionItem)
}

// CountByCollection returns the number of CollectionItems in the provided Collection, which the caller has loaded.
func (service *CollectionItem) CountByCollection(session data.Session, collection *model.Collection, criteria exp.Expression) (int64, error) {
	criteria = criteria.AndEqual("collectionId", collection.CollectionID)
	return service.Count(session, criteria)
}

// CountByCollectionType returns the number of CollectionItems of the given collection type.
func (service *CollectionItem) CountByCollectionType(session data.Session, parentID primitive.ObjectID, collectionType string, criteria exp.Expression) (int64, error) {
	criteria = criteria.AndEqual("parentId", parentID).AndEqual("collectionType", collectionType)
	return service.Count(session, criteria)
}

// RangeByCollectionType returns an iterator over the CollectionItems of the given collection type, matching the given criteria and options.
func (service *CollectionItem) RangeByCollectionType(session data.Session, parentID primitive.ObjectID, collectionType string, criteria exp.Expression, options ...option.Option) (iter.Seq[model.CollectionItem], error) {
	criteria = criteria.AndEqual("parentId", parentID).AndEqual("collectionType", collectionType)
	return service.Range(session, criteria, options...)
}

// QueryByCollectionType returns a slice of results from the CollectionItems of the given collection type, matching the given criteria and options.
func (service *CollectionItem) QueryByCollectionType(session data.Session, parentID primitive.ObjectID, collectionType string, criteria exp.Expression, options ...option.Option) ([]model.CollectionItem, error) {
	criteria = criteria.AndEqual("parentId", parentID).AndEqual("collectionType", collectionType)
	return service.Query(session, criteria, options...)
}

// QueryByCollectionAndDate returns one page of CollectionItems in the given collection,
// ordered by createDate ascending, starting after the provided date.
func (service *CollectionItem) QueryByCollectionAndDate(session data.Session, collectionID primitive.ObjectID, afterDate int64, pageSize int) (sliceof.Object[model.CollectionItem], error) {
	criteria := exp.Equal("collectionId", collectionID).AndGreaterThan("createDate", afterDate)
	return service.Query(session, criteria, option.SortAsc("createDate"), option.MaxRows(int64(pageSize)))
}

// LoadByURI loads a single CollectionItem by its collection ID and URI. Returns an error if not found.
func (service *CollectionItem) LoadByURI(session data.Session, collectionID primitive.ObjectID, URI string, collectionItem *model.CollectionItem) error {
	criteria := exp.Equal("collectionId", collectionID).AndEqual("uri", URI)
	return service.Load(session, criteria, collectionItem)
}

// HardDeleteByURI deletes every CollectionItem with the provided URI, with the same side effects as Delete,
// and refreshes the reply count of each Stream that listed it as a reply.
func (service *CollectionItem) HardDeleteByURI(session data.Session, URI string) error {

	const location = "service.CollectionItem.HardDeleteByURI"

	// Retrieve every CollectionItem with this URI, because side effects depend on the collection type
	collectionItems, err := service.Range(session, exp.Equal("uri", URI))

	if err != nil {
		return derp.Wrap(err, location, "Querying CollectionItems", "uri: "+URI)
	}

	// Delete each one
	for collectionItem := range collectionItems {

		if err := service.Delete(session, &collectionItem, "Hard delete"); err != nil {
			return derp.Wrap(err, location, "Deleting CollectionItem", "uri: "+URI)
		}

		// Only a reply is also counted on its parent Stream
		if collectionItem.CollectionType != model.CollectionTypeReplies {
			continue
		}

		if err := service.streamService.RefreshReplyCount(session, collectionItem.ParentID); err != nil {
			return derp.Wrap(err, location, "Refreshing reply count", collectionItem.ParentID.Hex())
		}
	}

	return nil
}

// DeleteByCollection deletes every CollectionItem in the provided Collection, which the caller has loaded.
func (service *CollectionItem) DeleteByCollection(session data.Session, collection *model.Collection, note string) error {

	const location = "service.CollectionItem.DeleteByCollection"

	// Retrieve all CollectionItems
	collectionItems, err := service.RangeByCollection(session, collection, exp.All())

	if err != nil {
		return derp.Wrap(err, location, "Querying CollectionItems by CollectionID", "collectionID: "+collection.CollectionID.Hex())
	}

	// Delete each collection item.  The Collection is going away, so its totalItems is not refreshed
	for collectionItem := range collectionItems {
		if err := service.remove(session, &collectionItem); err != nil {
			return derp.Wrap(err, location, "Deleting CollectionItem", collectionItem)
		}
	}

	// Success
	return nil
}

// RangeByCollection returns an iterator over the CollectionItems in the provided Collection, which the caller has loaded.
func (service *CollectionItem) RangeByCollection(session data.Session, collection *model.Collection, criteria exp.Expression, options ...option.Option) (iter.Seq[model.CollectionItem], error) {
	criteria = criteria.AndEqual("collectionId", collection.CollectionID)
	return service.Range(session, criteria, options...)
}

/******************************************
 * Custom Behaviors
 ******************************************/

// SaveUnique guarantees that there is only one CollectionItem for a given (collection, URI).
func (service *CollectionItem) SaveUnique(session data.Session, collectionItem *model.CollectionItem, note string) error {

	const location = "service.CollectionItem.SaveUnique"

	// Fold onto any existing CollectionItem with the same URI (Save becomes an update).
	if err := service.mergeOntoExistingURI(session, collectionItem); err != nil {
		return derp.Wrap(err, location, "Checking for existing CollectionItem", collectionItem)
	}

	// Save the CollectionItem
	if err := service.Save(session, collectionItem, note); err != nil {

		// A lost creation race trips the unique (collectionId, uri) index, which data-mongo reports
		// as a Conflict.  Re-merge onto the winner's record and Save again as an update.
		// See queries/sync/collectionItem.go for the index.
		if derp.IsConflict(err) {

			if err := service.mergeOntoExistingURI(session, collectionItem); err != nil {
				return derp.Wrap(err, location, "Re-loading CollectionItem after duplicate-key conflict", collectionItem)
			}

			if err := service.Save(session, collectionItem, note); err != nil {
				return derp.Wrap(err, location, "Saving CollectionItem after duplicate-key conflict", collectionItem, note)
			}

			return nil
		}

		// Any other save error is a real failure.
		return derp.Wrap(err, location, "Saving CollectionItem", collectionItem, note)
	}

	return nil
}

// mergeOntoExistingURI copies the identity of any existing CollectionItem sharing this
// (collection, URI) onto the target. No-op when no such item exists.
func (service *CollectionItem) mergeOntoExistingURI(session data.Session, collectionItem *model.CollectionItem) error {

	// Copying the identity makes a subsequent Save update in place rather than insert a duplicate.
	existing := model.NewCollectionItem()

	switch err := service.LoadByURI(session, collectionItem.CollectionID, collectionItem.URI, &existing); {

	case err == nil:
		collectionItem.CollectionItemID = existing.CollectionItemID
		collectionItem.CreateDate = existing.CreateDate
		collectionItem.UpdateDate = existing.UpdateDate
		return nil

	case derp.IsNotFound(err):
		return nil

	default:
		return err
	}
}

/******************************************
 * Collection Interface
 ******************************************/

// CollectionCount returns the counter function for the provided Collection, which the caller has loaded.
func (service *CollectionItem) CollectionCount(session data.Session, record *model.Collection, criteria exp.Expression) collection.CounterFunc {
	return func() (int64, error) {
		return service.CountByCollection(session, record, criteria)
	}
}

// CollectionIterator returns the iterator function for the provided Collection, which the caller has loaded.
func (service *CollectionItem) CollectionIterator(session data.Session, record *model.Collection, criteria exp.Expression) collection.IteratorFunc {

	const location = "service.CollectionItem.CollectionIterator"

	return func(startAfter string) (iter.Seq[mapof.Any], error) {

		// Add the "startAfter" criteria (if applicable), to a copy so that each page starts fresh
		pageCriteria := criteria

		if startAfter != "" {
			marker := model.NewCollectionItem()
			if err := service.LoadByURI(session, record.CollectionID, startAfter, &marker); err == nil {
				pageCriteria = pageCriteria.AndLessThan("_id", marker.CollectionItemID)
			}
		}

		// Get Replies for this CollectionItem (sorted by insertion date). The projection
		// must include "uri" because the mapper below reads it; "_id" drives the sort/paging.
		result, err := service.RangeByCollection(
			session,
			record,
			pageCriteria,
			option.Fields("_id", "uri"),
			option.SortDesc("_id"),
		)

		if err != nil {
			return nil, derp.Wrap(err, location, "Creating iterator", "collectionID: "+record.CollectionID.Hex())
		}

		// Map into a range of JSON-LD objects
		return ranges.Map(result, func(item model.CollectionItem) mapof.Any {
			return mapof.Any{
				vocab.PropertyID: item.URI,
			}
		}), nil
	}
}

// HasURI returns TRUE if any Collection on this Domain lists the provided URI
func (service *CollectionItem) HasURI(session data.Session, uri string) (bool, error) {

	const location = "service.CollectionItem.HasURI"

	// RULE: An empty URI would match every item that has none
	if uri == "" {
		return false, nil
	}

	result, err := hasRecord(service.collection(session), exp.Equal("uri", uri))

	if err != nil {
		return false, derp.Wrap(err, location, "Looking up CollectionItems by URI", uri)
	}

	return result, nil
}

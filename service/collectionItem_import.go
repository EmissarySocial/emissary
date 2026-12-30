package service

import (
	"encoding/json"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Import is a part of the "Importable" interface, and saves an imported CollectionItem to the new profile.
func (service *CollectionItem) Import(session data.Session, _ *model.Import, importItem *model.ImportItem, user *model.User, document []byte) error {

	const location = "service.CollectionItem.Import"

	// Unmarshal the JSON document into a new CollectionItem
	collectionItem := model.NewCollectionItem()
	if err := json.Unmarshal(document, &collectionItem); err != nil {
		return derp.Wrap(err, location, "Parsing remote document", document)
	}

	// Update mapping values in the importItem
	importItem.RemoteID = collectionItem.CollectionItemID
	importItem.LocalID = primitive.NewObjectID()

	// Map values from the original CollectionItem into the new, local CollectionItem
	collectionItem.CollectionItemID = importItem.LocalID // Use the new localID for this record
	collectionItem.UserID = user.UserID                  // The importing User owns it, whoever the document names

	// Map the Collection and its parent
	if err := service.mapImportedCollection(session, importItem, &collectionItem); err != nil {
		return derp.ReportAndReturn(derp.Wrap(err, location, "Mapping Collection", "userID: "+user.UserID.Hex(), "remoteID: "+importItem.RemoteID.Hex()))
	}

	// Save the CollectionItem to the database
	if err := service.Save(session, &collectionItem, "Imported"); err != nil {
		return derp.Wrap(err, location, "Saving imported CollectionItem")
	}

	// A Man, A Plan, A Canal. Panama.
	return nil
}

// mapImportedCollection moves a CollectionItem into the Collection that the same Import made from its remote one.
// The item takes its parent and its type from that Collection.
func (service *CollectionItem) mapImportedCollection(session data.Session, importItem *model.ImportItem, collectionItem *model.CollectionItem) error {

	const location = "service.CollectionItem.mapImportedCollection"

	// RULE: The Collection must be a record that this Import brought
	collectionImport := model.NewImportItem()

	if err := service.importItemService.loadImported(session, importItem, collectionItem.UserID, collectionItem.CollectionID, &collectionImport); err != nil {
		return derp.Wrap(err, location, "Mapping CollectionID", "collectionID: "+collectionItem.CollectionID.Hex())
	}

	if collectionImport.Type != importItemTypeCollection {
		return derp.BadRequest(location, "CollectionID must name a Collection", "type: "+collectionImport.Type)
	}

	collection := model.NewCollection()

	if err := service.collectionService.LoadByID(session, collectionItem.UserID, collectionImport.LocalID, &collection); err != nil {
		return derp.Wrap(err, location, "Loading imported Collection", collectionImport.LocalID)
	}

	// RULE: A parent that the document names must be the Collection's own, because readers find items by parent alone
	if !collectionItem.ParentID.IsZero() {

		parentImport := model.NewImportItem()

		if err := service.importItemService.loadImported(session, importItem, collectionItem.UserID, collectionItem.ParentID, &parentImport); err != nil {
			return derp.Wrap(err, location, "Mapping ParentID", "parentID: "+collectionItem.ParentID.Hex())
		}

		if parentImport.LocalID != collection.ParentID {
			return derp.BadRequest(location, "Parent must match the Collection's parent", "parentID: "+collectionItem.ParentID.Hex())
		}
	}

	collectionItem.CollectionID = collection.CollectionID
	collectionItem.ParentID = collection.ParentID
	collectionItem.CollectionType = collection.CollectionType

	// Everything in its right place
	return nil
}

// UndoImport is a part of the "Importable" interface, and deletes imported CollectionItem from the database
func (service *CollectionItem) UndoImport(session data.Session, importItem *model.ImportItem) error {

	const location = "service.CollectionItem.UndoImport"

	if err := service.HardDeleteByID(session, importItem.UserID, importItem.LocalID); err != nil {
		return derp.Wrap(err, location, "Deleting record", importItem.LocalID)
	}

	return nil
}

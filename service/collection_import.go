package service

import (
	"encoding/json"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Import is a part of the "Importable" interface, and saves an imported Collection to the new profile.
func (service *Collection) Import(session data.Session, _ *model.Import, importItem *model.ImportItem, user *model.User, document []byte) error {

	const location = "service.Collection.Import"

	// Unmarshal the JSON document into a new Collection
	collection := model.NewCollection()
	if err := json.Unmarshal(document, &collection); err != nil {
		return derp.Wrap(err, location, "Parsing remote document", document)
	}

	// Update mapping values in the importItem
	importItem.RemoteID = collection.CollectionID
	importItem.LocalID = primitive.NewObjectID()

	// Map values from the original Collection into the new, local Collection
	collection.CollectionID = importItem.LocalID // Use the new localID for this record
	collection.UserID = user.UserID              // The importing User owns it, whoever the document names

	// Map the parent
	if err := service.mapImportedParent(session, importItem, &collection); err != nil {
		return derp.ReportAndReturn(derp.Wrap(err, location, "Mapping parent", "userID: "+user.UserID.Hex(), "remoteID: "+importItem.RemoteID.Hex()))
	}

	// Save the Collection to the database
	if err := service.Save(session, &collection, "Imported"); err != nil {
		return derp.Wrap(err, location, "Saving imported Collection")
	}

	// A Man, A Plan, A Canal. Panama.
	return nil
}

// mapImportedParent replaces a Collection's remote parent with the User or Stream that the same Import made from it
func (service *Collection) mapImportedParent(session data.Session, importItem *model.ImportItem, collection *model.Collection) error {

	const location = "service.Collection.mapImportedParent"

	// A Collection that a User made, such as a conversation, has no parent
	if collection.ParentID.IsZero() {
		collection.ParentType = ""
		return nil
	}

	// RULE: The parent must be a record that this Import brought, so that no Collection joins another User's Stream
	parentItem := model.NewImportItem()

	if err := service.importItemService.loadImported(session, importItem, collection.UserID, collection.ParentID, &parentItem); err != nil {
		return derp.Wrap(err, location, "Mapping ParentID", "parentID: "+collection.ParentID.Hex())
	}

	// The parent's type comes from the ImportItem, never from the document
	switch parentItem.Type {

	case importItemTypeUser:
		collection.ParentType = model.CollectionParentTypeUser

	case importItemTypeStream:
		collection.ParentType = model.CollectionParentTypeStream

	default:
		return derp.BadRequest(location, "Parent must be a User or a Stream", "type: "+parentItem.Type)
	}

	collection.ParentID = parentItem.LocalID
	return nil
}

// UndoImport is a part of the "Importable" interface, and deletes imported Collection from the database
func (service *Collection) UndoImport(session data.Session, importItem *model.ImportItem) error {

	const location = "service.Collection.UndoImport"

	if err := service.HardDeleteByID(session, importItem.UserID, importItem.LocalID); err != nil {
		return derp.Wrap(err, location, "Deleting record", importItem.LocalID)
	}

	return nil
}

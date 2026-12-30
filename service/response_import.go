package service

import (
	"encoding/json"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Import is a part of the "Importable" interface, and saves an imported Response to the new profile.
func (service *Response) Import(session data.Session, _ *model.Import, importItem *model.ImportItem, user *model.User, document []byte) error {

	const location = "service.Response.Import"

	// Unmarshal the JSON document into a new Response
	response := model.NewResponse()
	if err := json.Unmarshal(document, &response); err != nil {
		return derp.Wrap(err, location, "Parsing remote document", document)
	}

	// Update mapping values in the importItem
	importItem.RemoteID = response.ResponseID
	importItem.LocalID = primitive.NewObjectID()

	// Map values from the original Response into the new, local Response
	response.ResponseID = importItem.LocalID // Use the new localID for this record

	// RULE: The importing User made this Response, whoever the document names
	response.UserID = user.UserID
	response.Actor = user.ActivityPubURL()

	// Save the Response to the database
	if err := service.Save(session, &response, "Imported"); err != nil {
		return derp.Wrap(err, location, "Saving imported Response")
	}

	// A Man, A Plan, A Canal. Panama.
	return nil
}

// UndoImport is a part of the "Importable" interface, and deletes imported Response from the database
func (service *Response) UndoImport(session data.Session, importItem *model.ImportItem) error {

	const location = "service.Response.UndoImport"

	if err := service.HardDeleteByID(session, importItem.UserID, importItem.LocalID); err != nil {
		return derp.Wrap(err, location, "Deleting record", importItem.LocalID)
	}

	return nil
}

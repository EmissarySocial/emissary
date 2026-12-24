package service

import (
	"bytes"
	"encoding/json"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/remote"
	"github.com/benpate/remote/options"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Import saves one attachment of an imported Stream to the new profile, and copies its file from
// the source server.  An Attachment is imported and undone with its Stream, never on its own.
func (service *Attachment) Import(session data.Session, record *model.Import, importItem *model.ImportItem, objectID primitive.ObjectID, document []byte) (remoteID primitive.ObjectID, remoteURL string, localID primitive.ObjectID, localURL string, err error) {

	const location = "service.Attachment.Import"

	// RULE: The original file is fetched with the source server's token, so there must be one
	accessToken, ok := record.AccessToken()

	if !ok {
		return primitive.NilObjectID, "",
			primitive.NilObjectID, "",
			derp.BadRequest(location, "Import has no OAuth token", record.ImportID)
	}

	// Unmarshal the JSON document into a new Attachment
	attachment := model.NewAttachment("", primitive.NilObjectID)
	if err := json.Unmarshal(document, &attachment); err != nil {
		return primitive.NilObjectID, "",
			primitive.NilObjectID, "",
			derp.Wrap(err, location, "Parsing remote document", document)
	}

	// Get mapping IDs
	remoteID = attachment.AttachmentID
	remoteURL = attachment.URL

	attachment.AttachmentID = primitive.NewObjectID()
	attachment.ObjectID = objectID // Use the new parent ID for this record
	localID = attachment.AttachmentID
	// localURL is calculated below

	originalURL := importItem.ImportURL + "/attachments/" + remoteID.Hex() + "/original"

	// Get the original file over HTTP
	var buffer bytes.Buffer
	txn := remote.Get(originalURL).
		With(options.BearerAuth(accessToken)).
		Result(&buffer)

	if err := txn.Send(); err != nil {
		return primitive.NilObjectID, "",
			primitive.NilObjectID, "",
			derp.Wrap(err, location, "Retrieving original attachment file")
	}

	// RULE: Sniff the imported file's own bytes to determine its content-type.
	// The remote server wrote both this file and the JSON that describes it, so
	// neither its "contentType" nor its "original" filename is taken at face value.
	// The filename only refines audio-vs-video inside a byte-confirmed container.
	attachment.ContentType = model.DetectContentType(buffer.Bytes(), attachment.Original)

	// Save the original file to the mediaserver
	if err := service.mediaServer.Put(localID.Hex(), &buffer); err != nil {
		return primitive.NilObjectID, "",
			primitive.NilObjectID, "",
			derp.Wrap(err, location, "Umable to save original document")
	}

	// Save the Attachment to the database
	if err := service.Save(session, &attachment, "Imported"); err != nil {
		return primitive.NilObjectID, "",
			primitive.NilObjectID, "",
			derp.Wrap(err, location, "Saving imported Attachment")
	}

	localURL = attachment.URL

	// A Man, A Plan, A Canal. Panama.
	return remoteID, remoteURL, localID, localURL, nil
}

package consumer

import (
	"context"

	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// DeleteAttachmentFiles removes the stored files of one Attachment, after the transaction that
// deleted its record has committed.
//
// RULE: It runs through WithFactory, NOT WithSession.  It writes no record, and a storage call
// can outlast MongoDB's 60-second transaction limit.
func DeleteAttachmentFiles(factory *service.Factory, args mapof.Any) queue.Result {

	const location = "consumer.DeleteAttachmentFiles"

	// Locate the AttachmentID parameter
	token := args.GetString("attachmentId")
	attachmentID, err := primitive.ObjectIDFromHex(token)

	if err != nil {
		// No retry can repair a malformed identifier
		return queue.Failure(derp.Wrap(err, location, "Invalid 'attachmentId' argument", token))
	}

	// A plain session, deliberately NOT a transaction
	session, err := factory.Server().Session(context.Background())

	if err != nil {
		return queue.Error(derp.Wrap(err, location, "Opening database session"))
	}

	defer session.Close()

	// Remove the files.  A storage failure may pass, so try again later.
	if err := factory.Attachment().DeleteFiles(session, attachmentID); err != nil {
		return queue.Error(derp.Wrap(err, location, "Deleting attachment files", token))
	}

	// Swept away.
	return queue.Success()
}

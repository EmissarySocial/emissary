package consumer

import (
	"context"
	"time"

	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// recountFolderLoadingTimeout bounds one recount, which is a count and a one-field update
const recountFolderLoadingTimeout = 30 * time.Second

// RecountFolderLoading recounts the loading Followings in one Folder, after the transaction
// that changed them has committed
func RecountFolderLoading(factory *service.Factory, args mapof.Any) queue.Result {

	const location = "consumer.RecountFolderLoading"

	// Parse the UserID
	userID, err := primitive.ObjectIDFromHex(args.GetString("userId"))

	if err != nil {
		return queue.Failure(derp.Wrap(err, location, "Parsing userID", args))
	}

	// Parse the FolderID
	folderID, err := primitive.ObjectIDFromHex(args.GetString("folderId"))

	if err != nil {
		return queue.Failure(derp.Wrap(err, location, "Parsing folderID", args))
	}

	// RULE: No transaction.  The Folder must never be written inside one (see AGENTS.md)
	ctx, cancel := context.WithTimeout(context.Background(), recountFolderLoadingTimeout)
	defer cancel()

	session, err := factory.Server().Session(ctx)

	if err != nil {
		return queue.Error(derp.Wrap(err, location, "Opening database session", factory.Hostname()))
	}

	defer session.Close()

	// Count the Folder's loading Followings, and store the number
	if err := factory.Following().RecountLoading(session, userID, folderID); err != nil {
		return queue.Error(derp.Wrap(err, location, "Recounting loading Followings", folderID))
	}

	// Recount, recount, I'll recount the Folder
	return queue.Success()
}

package consumer

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/remote"
	"github.com/benpate/remote/options"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/benpate/uri"
)

// TaskImportItems names the queued task that imports every item of an Import
const TaskImportItems = "ImportItems"

// ImportItems is a queue consumer that processes individual ImportItem records for a given Import.
// When this task completes, it re-queues itself to process the next ImportItem in the database.
// If there are no more ImportItem records to process, then the Import moves to "REVIEWING".
func ImportItems(factory *service.Factory, session data.Session, user *model.User, importRecord *model.Import, args mapof.Any) queue.Result {

	const location = "consumer.ImportItems"

	importService := factory.Import()
	importItemService := factory.ImportItem()
	importItem := model.NewImportItem()

	// BUT FIRST... a helper function to make the rest of this task read easier.
	// HELPER that processes errors encountered on individual records
	closeTask := func(err error) queue.Result {

		if err == nil {
			importItem.StateID = model.ImportItemStateDone
			importItem.Message = "Import successful"

		} else {
			importItem.StateID = model.ImportItemStateError
			importItem.Message = derp.Message(err)
			derp.Report(derp.Wrap(err, location, "Importing item", importItem))
		}

		// Update the ImportItem record in the database
		if err := importItemService.Save(session, &importItem, ""); err != nil {
			derp.Report(derp.Wrap(err, location, "Updating Import status message"))
		}

		// Increment the CompleteItems counter and save the Import
		importRecord.CompleteItems = importRecord.CompleteItems + 1

		if err := importService.Save(session, importRecord, "Increment counter"); err != nil {
			derp.Report(derp.Wrap(err, location, "Incrementing item counter"))
		}

		// Requeue this task to locate the next importRecord in the chain
		return queue.Requeue(0)
	}

	// RULE: Every item is fetched with the source server's token, so a finished or broken Import stops here
	if _, ok := importRecord.AccessToken(); !ok {
		return failImportWithoutToken(session, importService, importRecord, location)
	}

	// Okay. Let's do this.
	// Load the next importable item from the database
	err := importItemService.LoadNext(session, importRecord.UserID, importRecord.ImportID, &importItem)

	// If no "next" importRecord is found, then every item is in, and the User reviews the result
	if derp.IsNotFound(err) {
		if inner := importService.SetState(session, importRecord, model.ImportStateReviewing); inner != nil {
			return queue.Error(derp.Wrap(inner, location, "Updating import importRecord"))
		}
		return queue.Success()
	}

	// All other errors should be retried
	if err != nil {
		return queue.Error(derp.Wrap(err, location, "Loading next importable item"))
	}

	// -----------------------------------------------
	// Success! Let's process the next importable item

	// Update the display to show the URL that we're currently working on
	if err := importService.SetMessage(session, importRecord, importItem.ImportURL); err != nil {
		return queue.Error(derp.Wrap(err, location, "Updating Import status message", importRecord.ImportID))
	}

	// -----------------------------------------------
	// From here forward, all errors can be handled by the closeTask() helper function.
	// Process the item; closeTask records success/failure and requeues the chain.
	return closeTask(importOneItem(factory, session, user, importRecord, &importItem))
}

// importOneItem fetches a single ImportItem's document from the source server and imports it
// via the Importable that handles its type. All returned errors are recorded by the caller.
func importOneItem(factory *service.Factory, session data.Session, user *model.User, importRecord *model.Import, importItem *model.ImportItem) error {

	const location = "consumer.importOneItem"

	// Get the importable service that can handle this type of item
	locator := factory.ImportableLocator()
	importable, err := locator(importItem.Type)

	if err != nil {
		return derp.Wrap(err, location, "Unrecognized collection type: "+importItem.Type)
	}

	// RULE: The user's OAuth Bearer token is scoped to the source server, so it MUST NOT be
	// sent off-origin. importStartup only stores same-origin ImportURLs, but we re-check here
	// so the token can never leak to a third-party host regardless of how the item was created.
	if uri.NotSameOrigin(importItem.ImportURL, importRecord.SourceURL) {
		return derp.Forbidden(location, "Refusing to import cross-origin document", importItem.ImportURL, importRecord.SourceURL)
	}

	// RULE: The document is fetched with the source server's token, so there must be one
	accessToken, ok := importRecord.AccessToken()

	if !ok {
		return derp.BadRequest(location, "Import has no OAuth token", importRecord.ImportID)
	}

	// Retrieve the document to be imported from the remote server
	document := make([]byte, 0)
	txn := remote.Get(importItem.ImportURL).
		With(options.BearerAuth(accessToken)).
		Result(&document)

	if err := txn.Send(); err != nil {
		return derp.Wrap(err, location, "Retrieving document from source server")
	}

	// Save the document to the local database
	if err := importable.Import(session, importRecord, importItem, user, document); err != nil {
		return derp.Wrap(err, location, "Importing document")
	}

	return nil
}

// failImportWithoutToken marks a running Import that has lost its OAuth token as failed, so its task stops retrying
func failImportWithoutToken(session data.Session, importService *service.Import, record *model.Import, location string) queue.Result {

	// RULE: Only a running Import can fail. A stale task for a finished one leaves it alone
	if record.StateID != model.ImportStateImporting {
		return queue.Success()
	}

	record.StateID = model.ImportStateImportError
	record.Message = "Unable to import: the connection to the source server has expired. Please start again."

	if err := importService.Save(session, record, "Import Error"); err != nil {
		return queue.Failure(derp.Wrap(err, location, "Saving import failure", record.ImportID))
	}

	// Nothing more to see here. Move along.
	return queue.Failure(derp.BadRequest(location, "Import has no OAuth token", record.ImportID))
}

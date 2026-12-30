package service

import (
	"encoding/json"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Import is a part of the "Importable" interface, and saves an imported MerchantAccount to the new profile.
func (service *MerchantAccount) Import(session data.Session, _ *model.Import, importItem *model.ImportItem, user *model.User, document []byte) error {

	const location = "service.MerchantAccount.Import"

	// Unmarshal the JSON document into a new MerchantAccount
	remoteRecord := mapof.NewAny()
	if err := json.Unmarshal(document, &remoteRecord); err != nil {
		return derp.Wrap(err, location, "Parsing remote document", "importItemId: "+importItem.ImportItemID.Hex())
	}

	// Parse the remote record ID
	remoteRecordID, err := primitive.ObjectIDFromHex(remoteRecord.GetString("MerchantAccountID"))

	if err != nil {
		return derp.Wrap(err, location, "Parsing remoteRecordID", remoteRecord.GetString("MerchantAccountID"))
	}

	// Update mapping values in the importItem
	importItem.RemoteID = remoteRecordID
	importItem.LocalID = primitive.NewObjectID()

	// RULE: A User may have only one unfinished account, so do not replace the one they have started
	existing := model.NewMerchantAccount()
	err = service.Load(session, pendingStripeConnectCriteria(user.UserID), &existing)

	if err == nil {
		return derp.BadRequest(location, "You already have a merchant account that is waiting for setup. Finish or remove it, then import again.", existing.MerchantAccountID)
	}

	if !derp.IsNotFound(err) {
		return derp.Wrap(err, location, "Looking for an unfinished MerchantAccount", user.UserID)
	}

	// RULE: The User must connect to Stripe again. The other server's Stripe IDs and keys do not work
	// here, and an ID that we trusted could open another merchant's account.
	merchantAccount := model.NewMerchantAccount()
	merchantAccount.MerchantAccountID = importItem.LocalID // Use the new localID for this record
	merchantAccount.UserID = user.UserID                   // The importing User owns it, whoever the document names
	merchantAccount.Type = remoteRecord.GetString("Type")
	merchantAccount.StateID.Set(model.MerchantAccountStatePending)
	merchantAccount.Name = remoteRecord.GetString("Name")
	merchantAccount.Description = remoteRecord.GetString("Description")

	// Save the MerchantAccount to the database
	if err := service.Save(session, &merchantAccount, "Imported"); err != nil {
		return derp.Wrap(err, location, "Saving imported MerchantAccount")
	}

	// A Man, A Plan, A Canal. Panama.
	return nil
}

// UndoImport is a part of the "Importable" interface, and deletes imported MerchantAccount from the database
func (service *MerchantAccount) UndoImport(session data.Session, importItem *model.ImportItem) error {

	const location = "service.MerchantAccount.UndoImport"

	if err := service.HardDeleteByID(session, importItem.UserID, importItem.LocalID); err != nil {
		return derp.Wrap(err, location, "Deleting record", importItem.LocalID)
	}

	return nil
}

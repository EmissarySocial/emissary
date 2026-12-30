package service

import (
	"encoding/json"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/mapof"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// ExportCollection returns the IDs of every MerchantAccount to include in a User's data export
func (service *MerchantAccount) ExportCollection(session data.Session, userID primitive.ObjectID) ([]model.IDOnly, error) {
	criteria := exp.Equal("userId", userID)
	return service.QueryIDOnly(session, criteria, option.SortAsc("createDate"))
}

// ExportDocument returns a single MerchantAccount as a JSON string, for a User's data export
func (service *MerchantAccount) ExportDocument(session data.Session, userID primitive.ObjectID, merchantAccountID primitive.ObjectID) (string, error) {

	const location = "service.MerchantAccount.ExportDocument"

	// Load the MerchantAccount
	merchantAccount := model.NewMerchantAccount()
	if err := service.LoadByUserAndID(session, userID, merchantAccountID, &merchantAccount); err != nil {
		return "", derp.Wrap(err, location, "Loading MerchantAccount", merchantAccount.MerchantAccountID)
	}

	// RULE: The vault stays home. A Stripe Connect vault holds the domain's platform key,
	// which belongs to the operator, not to the merchant whose export this is (BUG-303).
	export := mapof.Any{
		"MerchantAccountID":    merchantAccount.MerchantAccountID.Hex(),
		"UserID":               merchantAccount.UserID,
		"Type":                 merchantAccount.Type,
		"StateID":              merchantAccount.StateID.Value(),
		"Name":                 merchantAccount.Name,
		"Description":          merchantAccount.Description,
		"Plaintext":            merchantAccount.Plaintext,
		"APIKeyExpirationDate": merchantAccount.APIKeyExpirationDate,
		"LiveMode":             merchantAccount.LiveMode,
		"Journal":              merchantAccount.Journal,
	}

	// Marshal the MerchantAccount as JSON
	result, err := json.Marshal(export)

	if err != nil {
		return "", derp.Wrap(err, location, "Marshaling MerchantAccount", merchantAccount.MerchantAccountID)
	}

	// Success
	return string(result), nil
}

package model

import (
	"github.com/benpate/data/journal"
	"github.com/benpate/delta"
	"github.com/benpate/form"
	"github.com/benpate/rosetta/mapof"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// MerchantAccount represents a User's account with a specific payment service.
// This account will be accessed on the User's behalf to charge Purchases for their merchant accounts
type MerchantAccount struct {
	MerchantAccountID    primitive.ObjectID `json:"merchantAccountId"    bson:"_id"`                  // Unique ID for the payment processor connection
	ConnectionID         primitive.ObjectID `json:"connectionId"         bson:"connectionId"`         // Unique ID of the Connection that this MerchantAccount uses to access the payment processor
	UserID               primitive.ObjectID `json:"userId"               bson:"userId"`               // Unique ID of the user who owns the account with this payment processor
	Type                 string             `json:"type"                 bson:"type"`                 // Internal identifier of the payment processor (STRIPE-CONNECT, etc.)
	StateID              delta.String       `json:"stateId"              bson:"stateId"`              // One of the MerchantAccountState* constants; empty only on records saved before states existed
	Name                 string             `json:"name"                 bson:"name"`                 // Human-friendly name for the payment processor account
	Description          string             `json:"description"          bson:"description"`          // Human-friendly Description of the payment processor account
	Vault                Vault              `json:"-"                    bson:"vault"`                // Vault data that is stored in the database (encrypted)
	Plaintext            mapof.String       `json:"plaintext"            bson:"plaintext"`            // Plaintext data that is stored in the database (not encrypted)
	APIKeyExpirationDate int64              `json:"apiKeyExpirationDate" bson:"apiKeyExpirationDate"` // Unix epoch SECONDS when the API key expires (written as time.Now().Unix() + expires_in)
	LiveMode             bool               `json:"liveMode"             bson:"liveMode"`             // True if this is a live account, false if it is a test/sandbox account

	// Embed journal to track changes
	journal.Journal `json:"-" bson:",inline"`
}

// NewMerchantAccount returns a fully initialized MerchantAccount object
func NewMerchantAccount() MerchantAccount {
	return MerchantAccount{
		MerchantAccountID: primitive.NewObjectID(),
		Vault:             NewVault(),
		Plaintext:         mapof.NewString(),
	}
}

// ID returns the unique ID of this MerchantAccount
func (merchantAccount MerchantAccount) ID() string {
	return merchantAccount.MerchantAccountID.Hex()
}

// Fields returns the database fields required to populate a MerchantAccount
func (merchantAccount MerchantAccount) Fields() []string {
	return []string{
		"_id",
		"type",
		"stateId",
		"name",
		"description",
		"liveMode",
	}
}

// IsPending returns TRUE if onboarding at the payment provider has not finished.
// An empty state is not pending: it belongs to a record saved before states existed (see model/AGENTS.md)
func (merchantAccount MerchantAccount) IsPending() bool {
	return merchantAccount.StateID.Value() == MerchantAccountStatePending
}

/******************************************
 * AccessLister Interface
 ******************************************/

// State returns the current state of this MerchantAccount.
// It is part of the AccessLister interface
func (merchantAccount *MerchantAccount) State() string {
	return "default"
}

// IsAuthor returns TRUE if the provided UserID the author of this MerchantAccount
// It is part of the AccessLister interface
func (merchantAccount *MerchantAccount) IsAuthor(authorID primitive.ObjectID) bool {
	return false
}

// IsMyself returns TRUE if this object directly represents the provided UserID
// It is part of the AccessLister interface
func (merchantAccount *MerchantAccount) IsMyself(userID primitive.ObjectID) bool {
	return !userID.IsZero() && merchantAccount.UserID == userID
}

// RolesToGroupIDs returns a slice of Group IDs that grant access to any of the requested roles.
// It is part of the AccessLister interface
func (merchantAccount *MerchantAccount) RolesToGroupIDs(roleIDs ...string) Permissions {
	return defaultRolesToGroupIDs(merchantAccount.UserID, roleIDs...)
}

// RolesToPrivilegeIDs returns a slice of Privileges that grant access to any of the requested roles.
// It is part of the AccessLister interface
func (merchantAccount *MerchantAccount) RolesToPrivilegeIDs(roleIDs ...string) Permissions {
	return NewPermissions()
}

/******************************************
 * API URL Getters
 ******************************************/

// Icon returns the name of the icon that represents this MerchantAccount's payment provider
func (merchantAccount MerchantAccount) Icon() string {

	switch merchantAccount.Type {

	// case ConnectionProviderStripe:
	//	return "stripe"

	case ConnectionProviderStripeConnect:
		return "stripe"
	}

	return ""
}

// ProductURL returns the URL to the product page for this MerchantAccount.
func (merchantAccount MerchantAccount) ProductURL() string {

	switch merchantAccount.Type {

	// case ConnectionProviderStripe:
	//	return "https://dashboard.stripe.com/products?active=true"

	case ConnectionProviderStripeConnect:
		return "https://dashboard.stripe.com/products?active=true"
	}

	return ""
}

// APIKeyURL returns the URL to the API key management page for this MerchantAccount.
func (merchantAccount MerchantAccount) APIKeyURL() string {

	switch merchantAccount.Type {

	// case ConnectionProviderStripe:
	//	return "https://dashboard.stripe.com/apikeys"

	case ConnectionProviderStripeConnect:
		return "https://dashboard.stripe.com/apikeys"
	}

	return ""
}

// HelpURL returns the URL to the help page for this MerchantAccount.
func (merchantAccount MerchantAccount) HelpURL() string {

	switch merchantAccount.Type {

	// case ConnectionProviderStripe:
	//	return "https://emissary.dev/stripe"

	case ConnectionProviderStripeConnect:
		return "https://emissary.dev/stripe"
	}

	return ""
}

/******************************************
 * Other Methods
 ******************************************/

// LookupCode returns this MerchantAccount as a form.LookupCode, so it can be listed in a picker
func (merchantAccount MerchantAccount) LookupCode() form.LookupCode {

	return form.LookupCode{
		Value:       merchantAccount.MerchantAccountID.Hex(),
		Label:       merchantAccount.Name,
		Description: merchantAccount.Description,
	}
}

package model

import (
	"crypto/subtle"
	"net/mail"
	"time"

	"github.com/benpate/rosetta/convert"
	"github.com/benpate/rosetta/mapof"
	"github.com/golang-jwt/jwt/v5"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// RegistrationTxn represents the data that is submitted when a User registers for a new account
type RegistrationTxn struct {
	DisplayName    string `json:"displayName"    form:"displayName"`    // required: User's DisplayName
	EmailAddress   string `json:"emailAddress"   form:"emailAddress"`   // required: User's EmailAddress
	Username       string `json:"username"       form:"username"`       // optional: User's Username
	StateID        string `json:"stateId"        form:"stateId"`        // optional: User's StateID
	InboxTemplate  string `json:"inboxTemplate"  form:"inboxTemplate"`  // optional: User's InboxTemplate
	OutboxTemplate string `json:"outboxTemplate" form:"outboxTemplate"` // optional: User's OutboxTemplate
	AddGroups      string `json:"addGroups"      form:"addGroups"`      // optional: Comma-separated list of GroupIDs to add the User to
	RemoveGroups   string `json:"removeGroups"   form:"removeGroups"`   // optional: Comma-separated list of GroupIDs to remove the User from
	Secret         string `json:"-"              form:"secret"`         // optional: Secret typed into the registration form. Never written into Claims
	Terms1         string `json:"-"              form:"terms1"`         // optional: Checkbox for the Domain's first Terms of Service line
	Terms2         string `json:"-"              form:"terms2"`         // optional: Checkbox for the Domain's second Terms of Service line
	Terms3         string `json:"-"              form:"terms3"`         // optional: Checkbox for the Domain's third Terms of Service line
	Terms4         string `json:"-"              form:"terms4"`         // optional: Checkbox for the Domain's fourth Terms of Service line

	// Internal values assigned by the server. No binder tag, because echo binds `form:"-"` to a field named "-" (BUG-006285)
	UserID string `json:"-"` // Unique identifier for the User to be created, minted by NewRegistrationTxn.  Prevents replay/reuse attacks
}

// NewRegistrationTxn returns a fully initialized RegistrationTxn object
func NewRegistrationTxn() RegistrationTxn {
	return RegistrationTxn{
		UserID: primitive.NewObjectID().Hex(),
	}
}

// ParseRegistrationFromClaims rebuilds a RegistrationTxn from the claims in a signed JWT
func ParseRegistrationFromClaims(claims jwt.MapClaims) RegistrationTxn {
	return RegistrationTxn{
		UserID:         convert.String(claims["userId"]),
		DisplayName:    convert.String(claims["displayName"]),
		EmailAddress:   convert.String(claims["emailAddress"]),
		Username:       convert.String(claims["username"]),
		StateID:        convert.String(claims["stateId"]),
		InboxTemplate:  convert.String(claims["inboxTemplate"]),
		OutboxTemplate: convert.String(claims["outboxTemplate"]),
		AddGroups:      convert.String(claims["addGroups"]),
		RemoveGroups:   convert.String(claims["removeGroups"]),
	}
}

// Claims returns this RegistrationTxn as JWT claims that expire in 24 hours.
// Anyone holding the signed token can read every claim, so it carries no password or secret.
func (txn RegistrationTxn) Claims() jwt.MapClaims {

	// Create a new JWT token that expires in 24 hours
	now := time.Now()
	exp := now.Add(time.Hour * 24)

	// Create a jwt.Claims wtih required fields
	result := jwt.MapClaims{
		"userId":       txn.UserID,
		"displayName":  txn.DisplayName,
		"emailAddress": txn.EmailAddress,
		"username":     txn.Username,
		"iat":          now.Unix(),
		"exp":          exp.Unix(),
	}

	if txn.StateID != "" {
		result["stateId"] = txn.StateID
	}

	if txn.InboxTemplate != "" {
		result["inboxTemplate"] = txn.InboxTemplate
	}

	if txn.OutboxTemplate != "" {
		result["outboxTemplate"] = txn.OutboxTemplate
	}

	if txn.AddGroups != "" {
		result["addGroups"] = txn.AddGroups
	}

	if txn.RemoveGroups != "" {
		result["removeGroups"] = txn.RemoveGroups
	}

	return result
}

// IsValid returns TRUE if all of the required fields are present and valid.
// It does not check the Domain's secret; MatchesSecret does that.
func (txn RegistrationTxn) IsValid() bool {

	// DisplayName is required
	if txn.DisplayName == "" {
		return false
	}

	// Username is required
	if txn.Username == "" {
		return false
	}

	// EmailAddress is required
	if txn.EmailAddress == "" {
		return false
	}

	// EmailAddress must parse as a valid email address
	if _, err := mail.ParseAddress(txn.EmailAddress); err != nil {
		return false
	}

	// UserID must be a primitive.ObjectID
	if _, err := primitive.ObjectIDFromHex(txn.UserID); err != nil {
		return false
	}

	// Otherwise, rock on.
	return true
}

// IsInvalid is the inverse of `IsValid`.  It returns TRUE if the transaction is NOT VALID
func (txn RegistrationTxn) IsInvalid() bool {
	return !txn.IsValid()
}

// MatchesSecret returns TRUE if the Domain requires no secret (an empty value),
// or if this transaction carries the secret that it requires.
func (txn RegistrationTxn) MatchesSecret(secret string) bool {

	// An empty secret means the Domain does not require one
	if secret == "" {
		return true
	}

	// RULE: Compare in constant time, so that timing an answer cannot refine a guess
	return subtle.ConstantTimeCompare([]byte(txn.Secret), []byte(secret)) == 1
}

// AcceptsTerms returns TRUE if this transaction ticks the checkbox for every
// Terms of Service line (terms1 through terms4) that is set in registrationData
func (txn RegistrationTxn) AcceptsTerms(registrationData mapof.String) bool {

	checkboxes := map[string]string{
		"terms1": txn.Terms1,
		"terms2": txn.Terms2,
		"terms3": txn.Terms3,
		"terms4": txn.Terms4,
	}

	// RULE: The form shows a checkbox for each line that is not empty, and a ticked box sends a value
	for termID, checkbox := range checkboxes {
		if (registrationData.GetString(termID) != "") && (checkbox == "") {
			return false
		}
	}

	// I have read and agree to the terms. (Nobody has ever read the terms.)
	return true
}

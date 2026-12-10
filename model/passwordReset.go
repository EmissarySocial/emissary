package model

import (
	"time"

	"github.com/benpate/rosetta/schema"
	"github.com/labstack/gommon/random"
)

// PasswordResetDurationReset is how long a user-requested password reset code remains valid.
// The email-user-password-reset body states this lifetime as plain text.
const PasswordResetDurationReset = 1 * time.Hour

// PasswordResetDurationWelcome is how long an invitation code remains valid.
// The email-user-invitation body states this lifetime as plain text.
const PasswordResetDurationWelcome = 24 * time.Hour

// PasswordReset represents a single password reset request.
// Only one password reset request is allowed per user.
type PasswordReset struct {
	AuthCode     string `json:"-"`
	EmailAddress string `json:"-" bson:"emailAddress,omitempty"` // The address this code was mailed to, which a completed reset proves the User owns (BUG-006025)
	// NOTE: these are plain fields (NOT the journal), written with time.Now().Unix(), so unlike the
	// journal's millisecond CreateDate/UpdateDate these are SECONDS.
	CreateDate int64 `json:"createDate"` // Unix epoch SECONDS when this reset code was created
	ExpireDate int64 `json:"expireDate"` // Unix epoch SECONDS when this reset code expires (checked via ExpireDate < now)
}

// NewPasswordReset returns a fully initialized PasswordReset object that expires after the provided duration.
func NewPasswordReset(duration time.Duration) PasswordReset {

	result := PasswordReset{
		AuthCode: random.String(64),
	}

	result.RefreshExpireDate(duration)

	return result
}

// PasswordResetSchema returns the data schema for PasswordReset objects
func PasswordResetSchema() schema.Element {
	return schema.Object{
		Properties: schema.ElementMap{
			"authCode":   schema.String{Format: "unsafe-any", MaxLength: 128},
			"createDate": schema.Integer{},
			"expireDate": schema.Integer{},
		},
	}
}

// RefreshExpireDate extends the expiration date of the password reset code by the provided duration.
func (reset *PasswordReset) RefreshExpireDate(duration time.Duration) {
	reset.CreateDate = time.Now().Unix()
	reset.ExpireDate = time.Now().Add(duration).Unix()
}

// IsActive returns TRUE if this code exists and has not expired (i.e. people can still use it to reset their password)
func (reset PasswordReset) IsActive() bool {

	if reset.AuthCode == "" {
		return false
	}

	if reset.IsExpired() {
		return false
	}

	return true
}

// NotActive returns TRUE if this code does not exist, or has expired (i.e. people cannot use it to reset their password)
func (reset PasswordReset) NotActive() bool {
	return !reset.IsActive()
}

// IsValid returns TRUE if the password reset code is valid and has not expired.
func (reset PasswordReset) IsValid(code string) bool {
	return (code != "") && (reset.AuthCode == code) && !reset.IsExpired()
}

// WasSentTo returns TRUE when this code was mailed to the provided address, ignoring case and whitespace
func (reset PasswordReset) WasSentTo(emailAddress string) bool {

	sentTo := NormalizeEmailAddress(reset.EmailAddress)

	if sentTo == "" {
		return false
	}

	return sentTo == NormalizeEmailAddress(emailAddress)
}

// IsExpired returns TRUE if the password reset has expired
func (reset PasswordReset) IsExpired() bool {
	return reset.ExpireDate < time.Now().Unix()
}

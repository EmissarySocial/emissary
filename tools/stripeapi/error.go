package stripeapi

import (
	"errors"

	"github.com/benpate/derp"
)

// APIError is the reason Stripe gives for refusing a request, which both API versions send in the same shape.
// https://docs.stripe.com/api/errors
type APIError struct {
	StatusCode int    `json:"-"       bson:"statusCode"` // HTTP status of Stripe's answer
	Type       string `json:"type"    bson:"type"`       // Kind of error, such as invalid_request_error
	Code       string `json:"code"    bson:"code"`       // Stripe's stable code, when it gives one
	Message    string `json:"message" bson:"message"`    // Stripe's sentence for a developer
	Param      string `json:"param"   bson:"param"`      // The request parameter at fault, when one is
	cause      error  // The transport error that carried this answer
}

// Error returns Stripe's message, with its code when there is one
func (apiError APIError) Error() string {

	if apiError.Code == "" {
		return "Stripe: " + apiError.Message
	}

	return "Stripe (" + apiError.Code + "): " + apiError.Message
}

// Unwrap returns the transport error that carried Stripe's answer
func (apiError APIError) Unwrap() error {
	return apiError.cause
}

// errorBody is the envelope Stripe wraps an APIError in
type errorBody struct {
	Error APIError `json:"error"`
}

// wrapError wraps a failed Stripe call, keeping Stripe's reason when its answer gave one
func wrapError(err error, failure errorBody, location string, message string) error {

	// RULE: An answer that is not Stripe's error shape (a timeout, a proxy page) has no reason to keep
	if (failure.Error.Message == "") && (failure.Error.Code == "") {
		return derp.Wrap(err, location, message, derp.WithInternal())
	}

	apiError := failure.Error
	apiError.StatusCode = derp.ErrorCode(err)
	apiError.cause = err

	return derp.Wrap(apiError, location, message, derp.WithInternal())
}

// ErrorCode returns the code Stripe gave for refusing a request, or "" when err carries none
func ErrorCode(err error) string {

	var apiError APIError

	if errors.As(err, &apiError) {
		return apiError.Code
	}

	return ""
}

// IsAccountsV2Blocked returns TRUE if Stripe refused a request because the platform cannot use Accounts v2
// https://docs.stripe.com/api/v2/core/accounts/create
func IsAccountsV2Blocked(err error) bool {

	switch ErrorCode(err) {

	case "accounts_v2_access_blocked",
		"non_connect_platform_accounts_v2_access_blocked":
		return true
	}

	return false
}

package mailchimp

import (
	"net/http"

	"github.com/benpate/derp"
)

// isNotFound returns TRUE if a failed request reported that the resource does not exist
func isNotFound(err error) bool {
	return derp.ErrorCode(err) == http.StatusNotFound
}

// describeError converts a failed Mailchimp request into an error that keeps Mailchimp's status,
// with a sentence for the User at its root
func describeError(err error, location string, message string) error {

	// RULE: the four statuses below are the User's input being wrong, or a wait, so each answers
	// with a sentence at the ROOT of the chain, where the connect task reads it for the settings
	// page. Each keeps its status, which chooses the connection's state and lets a 429 be retried.
	switch statusCode := derp.ErrorCode(err); statusCode {

	case http.StatusUnauthorized, http.StatusForbidden:
		return derp.Internal(location, "Mailchimp did not accept this API key. Check that you copied all of it, and that it is still listed in your Mailchimp account.", derp.WithCode(statusCode))

	case http.StatusNotFound:
		return derp.NotFound(location, "Mailchimp has no account in this data center. Check the value at the start of your own Mailchimp web address, such as 'us6' in 'us6.admin.mailchimp.com'.")

	case http.StatusTooManyRequests:
		return derp.TooManyRequests(location, "Mailchimp is rate limiting this account right now, so Emissary will wait a few minutes and try again.")
	}

	// Mailchimp refused the request itself, which retrying will not change
	if derp.IsClientError(err) {
		return derp.Wrap(err, location, message)
	}

	// Anything else is Mailchimp's problem or the network's, so it keeps its cause and is retried
	return derp.Wrap(err, location, message, derp.WithBadGateway())
}

// describeMemberError converts a failed member request into an error that keeps Mailchimp's
// own status code, so the queue can tell a retry from a permanent failure
func describeMemberError(err error, location string, message string) error {

	statusCode := derp.ErrorCode(err)

	// RULE: a transport failure carries no status of its own, and is always worth retrying
	if statusCode < 400 {
		return derp.BadGateway(location, message)
	}

	// RULE: keep the status code, which `requeue` and `mailchimp_reportMemberError` read, and
	// drop the failed transaction: its URL contains the SubscriberHash, and its response body
	// can quote the member's email address. The README has the details.
	return derp.Internal(location, message, derp.WithCode(statusCode))
}

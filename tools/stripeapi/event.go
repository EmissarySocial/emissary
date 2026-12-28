package stripeapi

import (
	"encoding/json"

	"github.com/benpate/derp"
	"github.com/stripe/stripe-go/v78"
	"github.com/stripe/stripe-go/v78/webhook"
)

// ConstructEvent verifies a webhook payload's signature and returns its event, whatever API version
// the sending webhook endpoint uses
func ConstructEvent(payload []byte, signatureHeader string, secret string) (stripe.Event, error) {

	const location = "tools.stripeapi.ConstructEvent"

	// RULE: An endpoint's API version is fixed when it is created, so an older or newer one is
	// accepted.  Callers read only the event fields that every version shares.
	options := webhook.ConstructEventOptions{IgnoreAPIVersionMismatch: true}
	event, err := webhook.ConstructEventWithOptions(payload, signatureHeader, secret, options)

	if err != nil {
		return stripe.Event{}, derp.Wrap(err, location, "Verifying webhook signature", derp.WithBadRequest())
	}

	// Verified and versatile
	return event, nil
}

// EventObject holds the fields of a webhook event's object that every Stripe API version shares
type EventObject struct {
	ID       string            `json:"id"`
	Status   string            `json:"status"`
	Metadata map[string]string `json:"metadata"`
}

// ParseEventObject reads the shared fields of a webhook event's object, and refuses one without an ID
func ParseEventObject(event stripe.Event) (EventObject, error) {

	const location = "tools.stripeapi.ParseEventObject"

	// RULE: The event must carry its data
	if event.Data == nil {
		return EventObject{}, derp.BadRequest(location, "Event has no data", event.ID)
	}

	// Decode only the shared fields, so a field that changed shape in another API version is never read
	result := EventObject{}

	if err := json.Unmarshal(event.Data.Raw, &result); err != nil {
		return EventObject{}, derp.Wrap(err, location, "Unmarshalling event object", event.ID, derp.WithBadRequest())
	}

	// RULE: Every object that Emissary reads from an event names itself
	if result.ID == "" {
		return EventObject{}, derp.BadRequest(location, "Event object has no ID", event.ID)
	}

	// Just the facts, ma'am
	return result, nil
}

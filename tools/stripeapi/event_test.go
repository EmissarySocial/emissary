package stripeapi

import (
	"net/http"
	"testing"

	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"github.com/stripe/stripe-go/v78"
	"github.com/stripe/stripe-go/v78/webhook"
)

// testEventSecret signs the payloads in these tests
const testEventSecret = "whsec_event_test" // #nosec G101 -- test fixture, not a credential

// testEventPayload returns a subscription event in the given API version
func testEventPayload(apiVersion string) []byte {
	return []byte(`{"id":"evt_test","object":"event","api_version":"` + apiVersion + `","type":"customer.subscription.deleted","data":{"object":{"id":"sub_test","status":"canceled"}}}`)
}

// testSignature returns the Stripe-Signature header for a payload signed with the secret
func testSignature(payload []byte, secret string) string {
	return webhook.GenerateTestSignedPayload(&webhook.UnsignedPayload{Payload: payload, Secret: secret}).Header
}

// TestConstructEvent confirms that a signed event is accepted in any API version, and an unsigned one in none
func TestConstructEvent(t *testing.T) {

	tests := []struct {
		name       string
		apiVersion string
		secret     string
		accepted   bool
	}{
		{name: "pinned version", apiVersion: stripe.APIVersion, secret: testEventSecret, accepted: true},
		{name: "newer version", apiVersion: "2026-11-18.endive", secret: testEventSecret, accepted: true},
		{name: "older version", apiVersion: "2023-10-16", secret: testEventSecret, accepted: true},
		{name: "wrong secret", apiVersion: stripe.APIVersion, secret: "whsec_attacker"},
		{name: "no signature", apiVersion: stripe.APIVersion},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {

			payload := testEventPayload(test.apiVersion)
			header := ""

			if test.secret != "" {
				header = testSignature(payload, test.secret)
			}

			event, err := ConstructEvent(payload, header, testEventSecret)

			if test.accepted {
				require.NoError(t, err)
				require.Equal(t, test.apiVersion, event.APIVersion)
				require.Equal(t, stripe.EventType("customer.subscription.deleted"), event.Type)
				return
			}

			require.Error(t, err)
			require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err))
			require.Empty(t, event.Type)
		})
	}
}

// TestParseEventObject confirms that only the shared fields are read, and that an object without an ID is refused
func TestParseEventObject(t *testing.T) {

	event := func(raw string) stripe.Event {
		return stripe.Event{ID: "evt_test", Data: &stripe.EventData{Raw: []byte(raw)}}
	}

	// The shared fields are read, and a field in a shape this version does not know is skipped
	object, err := ParseEventObject(event(`{"id":"cs_test","status":"complete","metadata":{"productId":"abc"},"items":"a changed shape","total_details":[1,2]}`))
	require.NoError(t, err)
	require.Equal(t, "cs_test", object.ID)
	require.Equal(t, "complete", object.Status)
	require.Equal(t, map[string]string{"productId": "abc"}, object.Metadata)

	// Every refusal is the sender's fault
	refused := func(name string, value stripe.Event) {
		t.Helper()
		_, err := ParseEventObject(value)
		require.Error(t, err, name)
		require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err), name)
	}

	refused("no data", stripe.Event{ID: "evt_test"})
	refused("object is a string", event(`"not-an-object"`))
	refused("object is an array", event(`[1,2,3]`))
	refused("object without an ID", event(`{"status":"active"}`))
	refused("ID of the wrong type", event(`{"id":42}`))
}

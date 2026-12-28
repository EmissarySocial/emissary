package handler

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"github.com/stripe/stripe-go/v78"
	"github.com/stripe/stripe-go/v78/webhook"
)

// stripeTestSecret is a webhook signing secret used only by these tests
const stripeTestSecret = "test-signing-secret" // #nosec G101 -- test fixture, not a credential

// stripeTestEvent returns a customer.subscription.deleted event body that ConstructEvent accepts
func stripeTestEvent() []byte {
	return stripeTestEventVersion(stripe.APIVersion)
}

// stripeTestEventVersion returns a customer.subscription.deleted event body in the given API version
func stripeTestEventVersion(apiVersion string) []byte {
	return []byte(`{"id":"evt_test","object":"event","api_version":"` + apiVersion + `","type":"customer.subscription.deleted","data":{"object":{"id":"sub_test","status":"canceled"}}}`)
}

// stripeTestRequest builds a webhook POST, signed with the secret when one is given
func stripeTestRequest(body []byte, signingSecret string, sign bool) *http.Request {

	request := httptest.NewRequest(http.MethodPost, "/.stripe-connect/webhook/checkout", bytes.NewReader(body))

	if sign {
		signed := webhook.GenerateTestSignedPayload(&webhook.UnsignedPayload{Payload: body, Secret: signingSecret})
		request.Header.Set("Stripe-Signature", signed.Header)
	}

	return request
}

// TestStripeUnmarshalEvent confirms that every webhook event is signature-verified, whatever the connection's mode
func TestStripeUnmarshalEvent(t *testing.T) {

	oversized := append(stripeTestEvent(), []byte(strings.Repeat(" ", 70000))...)

	tests := []struct {
		name          string
		body          []byte
		signingSecret string
		sign          bool
		storedSecret  string
		accepted      bool
	}{
		{name: "valid signature", body: stripeTestEvent(), signingSecret: stripeTestSecret, sign: true, storedSecret: stripeTestSecret, accepted: true},
		{name: "newer API version", body: stripeTestEventVersion("2026-11-18.endive"), signingSecret: stripeTestSecret, sign: true, storedSecret: stripeTestSecret, accepted: true},
		{name: "older API version", body: stripeTestEventVersion("2023-10-16"), signingSecret: stripeTestSecret, sign: true, storedSecret: stripeTestSecret, accepted: true},
		{name: "newer API version, wrong secret", body: stripeTestEventVersion("2026-11-18.endive"), signingSecret: "attacker-secret", sign: true, storedSecret: stripeTestSecret},
		{name: "no signature", body: stripeTestEvent(), storedSecret: stripeTestSecret},
		{name: "wrong secret", body: stripeTestEvent(), signingSecret: "attacker-secret", sign: true, storedSecret: stripeTestSecret},
		{name: "empty stored secret, signed with empty secret", body: stripeTestEvent(), signingSecret: "", sign: true, storedSecret: ""},
		{name: "empty stored secret, no signature", body: stripeTestEvent(), storedSecret: ""},
		{name: "body over the size limit", body: oversized, signingSecret: stripeTestSecret, sign: true, storedSecret: stripeTestSecret},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {

			request := stripeTestRequest(test.body, test.signingSecret, test.sign)
			event, err := stripe_UnmarshalEvent(request, test.storedSecret)

			if test.accepted {
				require.NoError(t, err)
				require.Equal(t, stripe.EventType("customer.subscription.deleted"), event.Type)
				return
			}

			require.Error(t, err)
			require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err))
			require.Empty(t, event.Type)
		})
	}
}

package stripe

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/steranko"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
	"github.com/stripe/stripe-go/v78"
	"github.com/stripe/stripe-go/v78/webhook"
)

// testWebhookSecret signs every payload these tests send
const testWebhookSecret = "whsec_test_secret"

// newSignupDomain returns a Domain that is configured to receive signup webhooks
func newSignupDomain() model.Domain {
	domain := model.NewDomain()
	domain.RegistrationID = "registration-test"
	domain.RegistrationData["stripe_webhook_secret"] = testWebhookSecret
	domain.RegistrationData["stripe_restricted_key"] = "rk_test_key"
	return domain
}

// newEventPayload returns the JSON for a Stripe event of the given type, wrapped around the given object
func newEventPayload(t *testing.T, eventType stripe.EventType, object any) []byte {
	t.Helper()

	payload, err := json.Marshal(map[string]any{
		"id":          "evt_test",
		"object":      "event",
		"api_version": stripe.APIVersion,
		"type":        eventType,
		"data":        map[string]any{"object": object},
	})

	require.NoError(t, err)
	return payload
}

// signPayload returns the Stripe-Signature header that verifies the payload under the secret
func signPayload(payload []byte, secret string) string {
	signed := webhook.GenerateTestSignedPayload(&webhook.UnsignedPayload{Payload: payload, Secret: secret})
	return signed.Header
}

// stubSession is a data.Session that panics on any call, through its nil embedded interface
type stubSession struct {
	data.Session
}

// postSignupWebhook sends one request to the handler.  The factory is empty and the session panics
// on use, so a test that passes proves the handler stopped before it touched the database.
func postSignupWebhook(domain model.Domain, payload []byte, signature string) (*httptest.ResponseRecorder, error) {

	request := httptest.NewRequest(http.MethodPost, "/.stripe-connect/webhook/signup", bytes.NewReader(payload))
	request.Header.Set("Stripe-Signature", signature)

	recorder := httptest.NewRecorder()
	ctx := &steranko.Context{Context: echo.New().NewContext(request, recorder)}

	err := PostSignupWebhook(ctx, &service.Factory{}, stubSession{}, &domain)
	return recorder, err
}

// TestIsSubscriptionEvent pins the filter to the event names that Stripe really sends
func TestIsSubscriptionEvent(t *testing.T) {

	test := func(eventType stripe.EventType, expected bool) {
		t.Helper()
		require.Equal(t, expected, isSubscriptionEvent(eventType), "event type %q", eventType)
	}

	// Every subscription event that stripe-go names
	test(stripe.EventTypeCustomerSubscriptionCreated, true)
	test(stripe.EventTypeCustomerSubscriptionUpdated, true)
	test(stripe.EventTypeCustomerSubscriptionDeleted, true)
	test(stripe.EventTypeCustomerSubscriptionPaused, true)
	test(stripe.EventTypeCustomerSubscriptionResumed, true)
	test(stripe.EventTypeCustomerSubscriptionTrialWillEnd, true)
	test(stripe.EventTypeCustomerSubscriptionPendingUpdateApplied, true)
	test(stripe.EventTypeCustomerSubscriptionPendingUpdateExpired, true)

	// Events that carry some other object
	test(stripe.EventTypeCustomerCreated, false)
	test(stripe.EventTypeCustomerUpdated, false)
	test(stripe.EventTypeCustomerDeleted, false)
	test(stripe.EventTypeCheckoutSessionCompleted, false)
	test(stripe.EventTypeInvoicePaid, false)
	test(stripe.EventTypeProductUpdated, false)
	test(stripe.EventTypeSubscriptionScheduleCreated, false)

	// The family that BUG-207 filtered on, which Stripe does not have
	test("customer.product.created", false)

	// Malformed and near-miss names
	test("", false)
	test("customer.subscription", false)
	test("customer.subscriptions.created", false)
	test("CUSTOMER.SUBSCRIPTION.CREATED", false)
	test(" customer.subscription.created", false)
	test("x.customer.subscription.created", false)
}

// TestPostSignupWebhook_NotConfigured refuses the request before reading it when the Domain is not set up
func TestPostSignupWebhook_NotConfigured(t *testing.T) {

	payload := newEventPayload(t, stripe.EventTypeCustomerSubscriptionCreated, map[string]any{})
	signature := signPayload(payload, testWebhookSecret)

	// No registration form
	domain := newSignupDomain()
	domain.RegistrationID = ""
	_, err := postSignupWebhook(domain, payload, signature)
	require.True(t, derp.IsNotFound(err))

	// No webhook secret
	domain = newSignupDomain()
	delete(domain.RegistrationData, "stripe_webhook_secret")
	_, err = postSignupWebhook(domain, payload, signature)
	require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))

	// No restricted key
	domain = newSignupDomain()
	delete(domain.RegistrationData, "stripe_restricted_key")
	_, err = postSignupWebhook(domain, payload, signature)
	require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
}

// TestPostSignupWebhook_BadSignature refuses a subscription event that the secret does not verify
func TestPostSignupWebhook_BadSignature(t *testing.T) {

	payload := newEventPayload(t, stripe.EventTypeCustomerSubscriptionCreated, map[string]any{})

	test := func(name string, body []byte, signature string) {
		t.Helper()
		_, err := postSignupWebhook(newSignupDomain(), body, signature)
		require.Error(t, err, name)
	}

	test("no signature", payload, "")
	test("garbage signature", payload, "not-a-signature")
	test("wrong secret", payload, signPayload(payload, "whsec_some_other_secret"))
	test("tampered body", append([]byte(" "), payload...), signPayload(payload, testWebhookSecret))
	test("empty body", nil, signPayload(payload, testWebhookSecret))
	test("body that is not JSON", []byte("hello"), signPayload([]byte("hello"), testWebhookSecret))
}

// TestPostSignupWebhook_OversizedBody reads no more than the cap, so a correctly signed giant body fails to verify
func TestPostSignupWebhook_OversizedBody(t *testing.T) {

	padding := strings.Repeat("x", signupMaxBodyBytes)
	payload := newEventPayload(t, stripe.EventTypeCustomerSubscriptionCreated, map[string]any{"padding": padding})
	require.Greater(t, len(payload), signupMaxBodyBytes)

	_, err := postSignupWebhook(newSignupDomain(), payload, signPayload(payload, testWebhookSecret))
	require.Error(t, err)
}

// TestPostSignupWebhook_IgnoredEvent acknowledges a verified event that is not about a subscription
func TestPostSignupWebhook_IgnoredEvent(t *testing.T) {

	test := func(eventType stripe.EventType) {
		t.Helper()

		payload := newEventPayload(t, eventType, map[string]any{"id": "cus_test"})
		recorder, err := postSignupWebhook(newSignupDomain(), payload, signPayload(payload, testWebhookSecret))

		require.NoError(t, err, "event type %q", eventType)
		require.Equal(t, http.StatusOK, recorder.Code, "event type %q", eventType)
	}

	test(stripe.EventTypeCustomerCreated)
	test(stripe.EventTypeCheckoutSessionCompleted)
	test("customer.product.created")
}

// TestPostSignupWebhook_FailureIsReturned answers a subscription event that cannot be applied
// with an error, so that Stripe sends it again
func TestPostSignupWebhook_FailureIsReturned(t *testing.T) {

	test := func(name string, eventType stripe.EventType, object any) {
		t.Helper()

		payload := newEventPayload(t, eventType, object)
		recorder, err := postSignupWebhook(newSignupDomain(), payload, signPayload(payload, testWebhookSecret))

		require.Error(t, err, name)
		require.False(t, recorder.Flushed, name)
		require.Zero(t, recorder.Body.Len(), name)
		require.GreaterOrEqual(t, derp.ErrorCode(err), http.StatusBadRequest, name)
	}

	// A subscription with nothing priced in it
	test("no items", stripe.EventTypeCustomerSubscriptionCreated, map[string]any{"id": "sub_test", "status": "active"})
	test("empty items", stripe.EventTypeCustomerSubscriptionUpdated, map[string]any{"id": "sub_test", "items": map[string]any{"data": []any{}}})
	test("item without a price", stripe.EventTypeCustomerSubscriptionDeleted, map[string]any{"id": "sub_test", "items": map[string]any{"data": []any{map[string]any{"id": "si_test"}}}})

	// A priced item whose product has no ID, which stops before the Stripe API is called
	test("product without an ID", stripe.EventTypeCustomerSubscriptionCreated, map[string]any{
		"id":    "sub_test",
		"items": map[string]any{"data": []any{map[string]any{"price": map[string]any{"id": "price_test", "product": map[string]any{}}}}},
	})

	// An object that is not a subscription at all
	test("object is a string", stripe.EventTypeCustomerSubscriptionCreated, "not-an-object")
	test("object is an array", stripe.EventTypeCustomerSubscriptionCreated, []any{1, 2, 3})
}

// TestPostSignupWebhook_ErrorNamesTheSubscription keeps the subscription's contents out of the error
func TestPostSignupWebhook_ErrorNamesTheSubscription(t *testing.T) {

	object := map[string]any{"id": "sub_test", "status": "active", "description": "private-detail-in-the-subscription"}
	payload := newEventPayload(t, stripe.EventTypeCustomerSubscriptionCreated, object)

	_, err := postSignupWebhook(newSignupDomain(), payload, signPayload(payload, testWebhookSecret))
	require.Error(t, err)

	stored, marshalErr := json.Marshal(err)
	require.NoError(t, marshalErr)
	require.Contains(t, string(stored), "sub_test")
	require.NotContains(t, string(stored), "private-detail-in-the-subscription")
}

// TestGetSubscriptionPrice returns the first price in a subscription, or nil
func TestGetSubscriptionPrice(t *testing.T) {

	first := &stripe.Price{ID: "price_first"}
	second := &stripe.Price{ID: "price_second"}

	// Nothing to find
	require.Nil(t, getSubscriptionPrice(&stripe.Subscription{}))
	require.Nil(t, getSubscriptionPrice(&stripe.Subscription{Items: &stripe.SubscriptionItemList{}}))
	require.Nil(t, getSubscriptionPrice(&stripe.Subscription{Items: &stripe.SubscriptionItemList{Data: []*stripe.SubscriptionItem{{}}}}))

	// The first priced item wins, and an unpriced item ahead of it is skipped
	subscription := stripe.Subscription{Items: &stripe.SubscriptionItemList{Data: []*stripe.SubscriptionItem{{}, {Price: first}, {Price: second}}}}
	require.Same(t, first, getSubscriptionPrice(&subscription))
}

// TestSetPublic changes the User only when the Product asks for it
func TestSetPublic(t *testing.T) {

	optedIn := &stripe.Product{Metadata: map[string]string{"set_public": "true"}}
	optedOut := &stripe.Product{Metadata: map[string]string{"set_public": "false"}}

	// A Product that opts in sets the flag either way
	user := model.NewUser()
	setPublic(&user, optedIn, true)
	require.True(t, user.IsPublic)

	setPublic(&user, optedIn, false)
	require.False(t, user.IsPublic)

	// Any other Product leaves the flag alone
	setPublic(&user, optedOut, true)
	require.False(t, user.IsPublic)

	setPublic(&user, &stripe.Product{}, true)
	require.False(t, user.IsPublic)

	setPublic(&user, nil, true)
	require.False(t, user.IsPublic)

	// A nil User does not panic
	require.NotPanics(t, func() { setPublic(nil, optedIn, true) })
}

// TestGroups_NilArguments does nothing, and reaches for no service, without a User or a Product
func TestGroups_NilArguments(t *testing.T) {

	user := model.NewUser()

	require.NotPanics(t, func() {
		addGroups(nil, nil, nil, &stripe.Product{}, "add_groups")
		addGroups(nil, nil, &user, nil, "add_groups")
		removeGroups(nil, nil, nil, &stripe.Product{}, "add_groups")
		removeGroups(nil, nil, &user, nil, "add_groups")
	})

	require.Empty(t, user.GroupIDs)
}

// TestStripeLoaders_Guards refuses a missing record or ID before any call to the Stripe API
func TestStripeLoaders_Guards(t *testing.T) {

	user := model.NewUser()

	require.True(t, derp.IsBadRequest(loadUser(&service.User{}, stubSession{}, nil, &user)))
	require.True(t, derp.IsBadRequest(loadStripeCustomer("rk_test_key", nil)))
	require.True(t, derp.IsBadRequest(loadStripeCustomer("rk_test_key", &stripe.Customer{})))
	require.True(t, derp.IsBadRequest(loadStripeProduct("rk_test_key", nil)))
	require.True(t, derp.IsBadRequest(loadStripeProduct("rk_test_key", &stripe.Product{})))
}

// FuzzPostSignupWebhook_Unsigned feeds arbitrary bodies and signature headers to the handler.
// None can verify, so every one must be refused without a panic and without a 200.
func FuzzPostSignupWebhook_Unsigned(f *testing.F) {

	f.Add([]byte(""), "")
	f.Add([]byte("{}"), "t=1,v1=abc")
	f.Add([]byte(`{"type":"customer.subscription.created"}`), "t=,v1=")
	f.Add([]byte("\xff\xfe\x00"), "t=99999999999999999999,v1=00")
	f.Add([]byte(strings.Repeat("a", 70000)), "v1")

	f.Fuzz(func(t *testing.T, body []byte, signature string) {
		recorder, err := postSignupWebhook(newSignupDomain(), body, signature)
		require.Error(t, err)
		require.Zero(t, recorder.Body.Len())
	})
}

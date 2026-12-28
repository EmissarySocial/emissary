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
	"github.com/EmissarySocial/emissary/tools/id"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/steranko"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
	"github.com/stripe/stripe-go/v78"
	"github.com/stripe/stripe-go/v78/webhook"
	"go.mongodb.org/mongo-driver/bson/primitive"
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
	return newEventPayloadVersion(t, stripe.APIVersion, eventType, object)
}

// newEventPayloadVersion returns the JSON for a Stripe event in the given API version
func newEventPayloadVersion(t *testing.T, apiVersion string, eventType stripe.EventType, object any) []byte {
	t.Helper()

	payload, err := json.Marshal(map[string]any{
		"id":          "evt_test",
		"object":      "event",
		"api_version": apiVersion,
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

// groupSession is a data.Session that hands out one groupCollection, and panics on any other call
type groupSession struct {
	data.Session
	collection groupCollection
}

// Collection returns this session's only collection, whatever the name
func (session groupSession) Collection(string) data.Collection {
	return session.collection
}

// groupCollection loads model.Group records by criteria, and panics on any call but Load
type groupCollection struct {
	data.Collection
	records []model.Group
	err     error // When present, every read fails with this error
}

// Load copies the first Group that matches the criteria into the target
func (collection groupCollection) Load(criteria exp.Expression, target data.Object, _ ...option.Option) error {

	if collection.err != nil {
		return collection.err
	}

	group, isGroup := target.(*model.Group)

	if !isGroup {
		return derp.Internal("test", "unexpected target type")
	}

	for _, record := range collection.records {
		if matchesGroup(criteria, record) {
			*group = record
			return nil
		}
	}

	return derp.NotFound("test", "Group not found")
}

// matchesGroup reports whether a Group satisfies equality criteria on _id, token, and deleteDate
func matchesGroup(criteria exp.Expression, record model.Group) bool {

	return criteria.Match(func(predicate exp.Predicate) bool {

		if predicate.Operator != exp.OperatorEqual {
			return false
		}

		switch predicate.Field {

		case "_id":
			value, ok := predicate.Value.(primitive.ObjectID)
			return ok && record.GroupID == value

		case "token":
			value, ok := predicate.Value.(string)
			return ok && record.Token == value

		case "deleteDate":
			value, ok := predicate.Value.(int)
			return ok && record.DeleteDate == int64(value)
		}

		return false
	})
}

// newTestGroup returns a Group with the provided token
func newTestGroup(token string) model.Group {
	group := model.NewGroup()
	group.Token = token
	return group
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

	test := func(name string, object any, stripeSubscription string) {
		t.Helper()

		routes := map[string]fakeStripeAnswer{}

		if stripeSubscription != "" {
			routes["GET /v1/subscriptions/sub_test"] = fakeStripeAnswer{status: http.StatusOK, body: stripeSubscription}
		}

		useFakeStripe(t, routes)

		payload := newEventPayload(t, stripe.EventTypeCustomerSubscriptionCreated, object)
		recorder, err := postSignupWebhook(newSignupDomain(), payload, signPayload(payload, testWebhookSecret))

		require.Error(t, err, name)
		require.False(t, recorder.Flushed, name)
		require.Zero(t, recorder.Body.Len(), name)
		require.GreaterOrEqual(t, derp.ErrorCode(err), http.StatusBadRequest, name)
	}

	subscription := map[string]any{"id": "sub_test"}

	// An event object that names no subscription, which stops before the Stripe API is called
	test("object is a string", "not-an-object", "")
	test("object is an array", []any{1, 2, 3}, "")
	test("object without an ID", map[string]any{"status": "active"}, "")

	// A subscription that Stripe does not have
	test("unknown subscription", subscription, "")

	// A subscription with nothing priced in it, as Stripe reports it
	test("no items", subscription, `{"id":"sub_test","object":"subscription","status":"active"}`)
	test("empty items", subscription, `{"id":"sub_test","object":"subscription","items":{"data":[]}}`)
	test("item without a price", subscription, `{"id":"sub_test","object":"subscription","items":{"data":[{"id":"si_test"}]}}`)

	// A priced item whose product has no ID, which stops before the product is loaded
	test("product without an ID", subscription, `{"id":"sub_test","object":"subscription","items":{"data":[{"price":{"id":"price_test","product":{}}}]}}`)
}

// TestPostSignupWebhook_ReloadsTheSubscription accepts an event in any API version, and reads the
// subscription from Stripe in the version that stripe-go decodes, never from the event
func TestPostSignupWebhook_ReloadsTheSubscription(t *testing.T) {

	fake := useFakeStripe(t, map[string]fakeStripeAnswer{})

	object := map[string]any{"id": "sub_test", "status": "active", "items": map[string]any{"data": "a shape this version does not know"}}
	payload := newEventPayloadVersion(t, "2026-11-18.endive", stripe.EventTypeCustomerSubscriptionUpdated, object)

	_, err := postSignupWebhook(newSignupDomain(), payload, signPayload(payload, testWebhookSecret))
	require.Error(t, err, "the fake Stripe API does not have the subscription")

	requests := fake.received()
	require.Len(t, requests, 1)
	require.Equal(t, "GET /v1/subscriptions/sub_test", requests[0].route)
	require.Equal(t, stripe.APIVersion, requests[0].version)
}

// TestPostSignupWebhook_ErrorNamesTheSubscription keeps the subscription's contents out of the error
func TestPostSignupWebhook_ErrorNamesTheSubscription(t *testing.T) {

	useFakeStripe(t, map[string]fakeStripeAnswer{
		"GET /v1/subscriptions/sub_test": {status: http.StatusOK, body: `{"id":"sub_test","object":"subscription","status":"active","description":"private-detail-in-the-subscription"}`},
	})

	object := map[string]any{"id": "sub_test", "status": "active", "description": "private-detail-in-the-event"}
	payload := newEventPayload(t, stripe.EventTypeCustomerSubscriptionCreated, object)

	_, err := postSignupWebhook(newSignupDomain(), payload, signPayload(payload, testWebhookSecret))
	require.Error(t, err)

	stored, marshalErr := json.Marshal(err)
	require.NoError(t, marshalErr)
	require.Contains(t, string(stored), "sub_test")
	require.NotContains(t, string(stored), "private-detail-in-the-subscription")
	require.NotContains(t, string(stored), "private-detail-in-the-event")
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
		require.NoError(t, addGroups(nil, nil, nil, &stripe.Product{}, "add_groups"))
		require.NoError(t, addGroups(nil, nil, &user, nil, "add_groups"))
		require.NoError(t, removeGroups(nil, nil, nil, &stripe.Product{}, "add_groups"))
		require.NoError(t, removeGroups(nil, nil, &user, nil, "add_groups"))
	})

	require.Empty(t, user.GroupIDs)
}

// TestProductGroupIDs_EmptyTokensNameNoGroup finds nothing for a missing key or an empty entry,
// even where Groups were saved with no token
func TestProductGroupIDs_EmptyTokensNameNoGroup(t *testing.T) {

	groupService := &service.Group{}
	session := groupSession{collection: groupCollection{records: []model.Group{newTestGroup(""), newTestGroup("")}}}

	test := func(metadata map[string]string) {
		t.Helper()

		groupIDs, err := productGroupIDs(groupService, session, &stripe.Product{Metadata: metadata}, "add_groups")

		require.NoError(t, err, "metadata %v", metadata)
		require.Empty(t, groupIDs, "metadata %v", metadata)
	}

	test(nil)
	test(map[string]string{})
	test(map[string]string{"remove_groups": "members"})
	test(map[string]string{"add_groups": ""})
	test(map[string]string{"add_groups": " "})
	test(map[string]string{"add_groups": ","})
	test(map[string]string{"add_groups": " , ,\t, "})
}

// TestGroups_ChangeOnlyNamedGroups joins and leaves only the Groups a Product names, and never
// a Group that was saved with no token
func TestGroups_ChangeOnlyNamedGroups(t *testing.T) {

	publishers := newTestGroup("")
	members := newTestGroup("members")
	former := newTestGroup("former")
	groupService := &service.Group{}
	session := groupSession{collection: groupCollection{records: []model.Group{publishers, members, former}}}

	product := func(metadata map[string]string) *stripe.Product {
		return &stripe.Product{Metadata: metadata}
	}

	// A Product with no remove_groups key removes nothing
	user := model.NewUser()
	user.AddGroup(publishers.GroupID)
	require.NoError(t, addGroups(groupService, session, &user, product(map[string]string{"add_groups": "members"}), "add_groups"))
	require.NoError(t, removeGroups(groupService, session, &user, product(map[string]string{"add_groups": "members"}), "remove_groups"))
	require.Equal(t, id.Slice{publishers.GroupID, members.GroupID}, user.GroupIDs)

	// A Product with no add_groups key adds nothing
	user = model.NewUser()
	require.NoError(t, addGroups(groupService, session, &user, product(map[string]string{"remove_groups": "former"}), "add_groups"))
	require.Empty(t, user.GroupIDs)

	// A stray comma, spaces, and an unknown token add only the Groups that exist
	user = model.NewUser()
	require.NoError(t, addGroups(groupService, session, &user, product(map[string]string{"add_groups": " members , ,missing,former,"}), "add_groups"))
	require.Equal(t, id.Slice{members.GroupID, former.GroupID}, user.GroupIDs)

	// A Group is also named by its ID
	user = model.NewUser()
	require.NoError(t, addGroups(groupService, session, &user, product(map[string]string{"add_groups": members.GroupID.Hex()}), "add_groups"))
	require.Equal(t, id.Slice{members.GroupID}, user.GroupIDs)

	// Removing leaves every Group the Product does not name
	user = model.NewUser()
	user.AddGroup(publishers.GroupID)
	user.AddGroup(members.GroupID)
	user.AddGroup(former.GroupID)
	require.NoError(t, removeGroups(groupService, session, &user, product(map[string]string{"add_groups": "members,former,"}), "add_groups"))
	require.Equal(t, id.Slice{publishers.GroupID}, user.GroupIDs)
}

// TestGroups_ReadFailureIsReturned returns a failed Group read, so that the webhook fails and
// Stripe sends the event again, and leaves the User unchanged
func TestGroups_ReadFailureIsReturned(t *testing.T) {

	members := newTestGroup("members")
	groupService := &service.Group{}
	session := groupSession{collection: groupCollection{err: derp.Internal("test", "Database unavailable")}}
	product := &stripe.Product{Metadata: map[string]string{"add_groups": "members"}}

	user := model.NewUser()
	err := addGroups(groupService, session, &user, product, "add_groups")
	require.Error(t, err)
	require.False(t, derp.IsNotFound(err))
	require.Empty(t, user.GroupIDs)

	user.AddGroup(members.GroupID)
	err = removeGroups(groupService, session, &user, product, "add_groups")
	require.Error(t, err)
	require.False(t, derp.IsNotFound(err))
	require.Equal(t, id.Slice{members.GroupID}, user.GroupIDs)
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

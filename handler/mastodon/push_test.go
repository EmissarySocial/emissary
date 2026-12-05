package mastodon

import (
	"net/http"
	"reflect"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// m0SetEveryBool sets every bool field of the struct that target points at
func m0SetEveryBool(target any, value bool) {

	fields := reflect.ValueOf(target).Elem()

	for index := range fields.NumField() {
		if field := fields.Field(index); field.Kind() == reflect.Bool {
			field.SetBool(value)
		}
	}
}

// TestAllAlertsEnabled confirms every alert flag the response has is turned on
func TestAllAlertsEnabled(t *testing.T) {

	want := object.WebPushSubscriptionAlerts{}
	m0SetEveryBool(&want, true)

	require.Equal(t, want, allAlertsEnabled())
	require.Equal(t, reflect.TypeOf(want).NumField(), 12, "a new alert type needs a line in allAlertsEnabled and both copy functions")
}

// TestRequestedAlerts confirms each requested flag is copied to the field of the same name
func TestRequestedAlerts(t *testing.T) {

	t.Run("nothing requested", func(t *testing.T) {
		require.Equal(t, object.WebPushSubscriptionAlerts{}, requestedAlerts(txn.PostPushSubscription{}))
	})

	t.Run("everything requested", func(t *testing.T) {
		transaction := txn.PostPushSubscription{}
		m0SetEveryBool(&transaction.Data.Alerts, true)
		require.Equal(t, allAlertsEnabled(), requestedAlerts(transaction))
	})

	t.Run("one flag at a time", func(t *testing.T) {

		alertType := reflect.TypeOf(object.WebPushSubscriptionAlerts{})

		for index := range alertType.NumField() {

			name := alertType.Field(index).Name

			transaction := txn.PostPushSubscription{}
			reflect.ValueOf(&transaction.Data.Alerts).Elem().FieldByName(name).SetBool(true)

			want := object.WebPushSubscriptionAlerts{}
			reflect.ValueOf(&want).Elem().FieldByName(name).SetBool(true)

			require.Equal(t, want, requestedAlerts(transaction), name)
		}
	})
}

// TestUpdatedAlerts confirms each requested flag is copied to the field of the same name
func TestUpdatedAlerts(t *testing.T) {

	t.Run("nothing requested", func(t *testing.T) {
		require.Equal(t, object.WebPushSubscriptionAlerts{}, updatedAlerts(txn.PutPushSubscription{}))
	})

	t.Run("everything requested", func(t *testing.T) {
		transaction := txn.PutPushSubscription{}
		m0SetEveryBool(&transaction.Data.Alerts, true)
		require.Equal(t, allAlertsEnabled(), updatedAlerts(transaction))
	})

	t.Run("one flag at a time", func(t *testing.T) {

		alertType := reflect.TypeOf(object.WebPushSubscriptionAlerts{})

		for index := range alertType.NumField() {

			name := alertType.Field(index).Name

			transaction := txn.PutPushSubscription{}
			reflect.ValueOf(&transaction.Data.Alerts).Elem().FieldByName(name).SetBool(true)

			want := object.WebPushSubscriptionAlerts{}
			reflect.ValueOf(&want).Elem().FieldByName(name).SetBool(true)

			require.Equal(t, want, updatedAlerts(transaction), name)
		}
	})
}

// TestPushSubscription walks one app's subscription through create, read, update and delete
func TestPushSubscription(t *testing.T) {

	site := m0NewSite(t)
	broken := m0BrokenSite(t)

	_, alice := site.user(t, "alice")
	alice.OAuthUserTokenID = primitive.NewObjectID()

	// A second app that the same User has signed in to
	otherApp := alice
	otherApp.OAuthUserTokenID = primitive.NewObjectID()

	// subscribe builds a request for one endpoint
	subscribe := func(host string, endpoint string) txn.PostPushSubscription {
		transaction := txn.PostPushSubscription{Host: host}
		transaction.Subscription.Endpoint = endpoint
		transaction.Subscription.Keys.P256dh = "client-public-key"
		transaction.Subscription.Keys.Auth = "client-auth-secret"
		transaction.Data.Alerts.Mention = true
		transaction.Data.Alerts.AdminReport = true
		return transaction
	}

	t.Run("hosts this server does not serve", func(t *testing.T) {
		_, err := PostPushSubscription(site.server)(alice, subscribe(m0UnknownHost, "https://push.test/1"))
		m0RequireMisdirected(t, err)

		_, err = GetPushSubscription(site.server)(alice, txn.GetPushSubscription{Host: m0UnknownHost})
		m0RequireMisdirected(t, err)

		_, err = PutPushSubscription(site.server)(alice, txn.PutPushSubscription{Host: m0UnknownHost})
		m0RequireMisdirected(t, err)

		_, err = DeletePushSubscription(site.server)(alice, txn.DeletePushSubscription{Host: m0UnknownHost})
		m0RequireMisdirected(t, err)
	})

	t.Run("a failing database", func(t *testing.T) {
		_, err := PostPushSubscription(broken.server)(alice, subscribe(broken.host, "https://push.test/1"))
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))

		_, err = GetPushSubscription(broken.server)(alice, txn.GetPushSubscription{Host: broken.host})
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))

		_, err = PutPushSubscription(broken.server)(alice, txn.PutPushSubscription{Host: broken.host})
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))

		_, err = DeletePushSubscription(broken.server)(alice, txn.DeletePushSubscription{Host: broken.host})
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
	})

	t.Run("a token with no grant can neither subscribe nor unsubscribe", func(t *testing.T) {
		noGrant := model.Authorization{UserID: alice.UserID}

		_, err := PostPushSubscription(site.server)(noGrant, subscribe(site.host, "https://push.test/1"))
		require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err))

		_, err = DeletePushSubscription(site.server)(noGrant, txn.DeletePushSubscription{Host: site.host})
		require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err))

		_, err = GetPushSubscription(site.server)(noGrant, txn.GetPushSubscription{Host: site.host})
		require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err))

		_, err = PutPushSubscription(site.server)(noGrant, txn.PutPushSubscription{Host: site.host})
		require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err))
	})

	t.Run("no subscription yet", func(t *testing.T) {
		_, err := GetPushSubscription(site.server)(alice, txn.GetPushSubscription{Host: site.host})
		require.True(t, derp.IsNotFound(err))

		_, err = PutPushSubscription(site.server)(alice, txn.PutPushSubscription{Host: site.host})
		require.True(t, derp.IsNotFound(err))

		_, err = DeletePushSubscription(site.server)(alice, txn.DeletePushSubscription{Host: site.host})
		require.NoError(t, err, "removing a subscription that is not there succeeds")
	})

	var serverKey string

	t.Run("subscribing echoes the requested alerts", func(t *testing.T) {
		subscription, err := PostPushSubscription(site.server)(alice, subscribe(site.host, "https://push.test/1"))
		require.NoError(t, err)

		serverKey = subscription.ServerKey
		require.NotEmpty(t, serverKey)

		require.Equal(t, object.WebPushSubscription{
			ID:        "https://push.test/1",
			Endpoint:  "https://push.test/1",
			Standard:  true,
			Alerts:    object.WebPushSubscriptionAlerts{Mention: true, AdminReport: true},
			ServerKey: serverKey,
		}, subscription)

		// Confirm what was stored
		stored := model.NewPushSubscription()
		require.NoError(t, site.factory.PushSubscription().LoadByOAuthUserToken(site.session(t), alice.UserID, alice.OAuthUserTokenID, &stored))
		require.Equal(t, "client-public-key", stored.P256DH)
		require.Equal(t, "client-auth-secret", stored.Auth)
		require.Equal(t, model.PushSubscriptionFormatMobile, stored.Format)
	})

	t.Run("reading reports every alert as on, whatever was requested", func(t *testing.T) {
		subscription, err := GetPushSubscription(site.server)(alice, txn.GetPushSubscription{Host: site.host})
		require.NoError(t, err)
		require.Equal(t, "https://push.test/1", subscription.Endpoint)
		require.Equal(t, allAlertsEnabled(), subscription.Alerts)
		require.Equal(t, serverKey, subscription.ServerKey, "the server key never changes")
	})

	t.Run("updating echoes the new alerts and stores nothing", func(t *testing.T) {
		transaction := txn.PutPushSubscription{Host: site.host}
		transaction.Data.Alerts.Poll = true

		subscription, err := PutPushSubscription(site.server)(alice, transaction)
		require.NoError(t, err)
		require.Equal(t, object.WebPushSubscriptionAlerts{Poll: true}, subscription.Alerts)
		require.Equal(t, "https://push.test/1", subscription.ID)

		again, err := GetPushSubscription(site.server)(alice, txn.GetPushSubscription{Host: site.host})
		require.NoError(t, err)
		require.Equal(t, allAlertsEnabled(), again.Alerts)
	})

	t.Run("another app and another User have no subscription", func(t *testing.T) {
		_, err := GetPushSubscription(site.server)(otherApp, txn.GetPushSubscription{Host: site.host})
		require.True(t, derp.IsNotFound(err))

		stranger := model.Authorization{UserID: primitive.NewObjectID(), OAuthUserTokenID: alice.OAuthUserTokenID}
		_, err = GetPushSubscription(site.server)(stranger, txn.GetPushSubscription{Host: site.host})
		require.True(t, derp.IsNotFound(err), "the grant alone is not enough; the User must match")
	})

	t.Run("subscribing again replaces the endpoint", func(t *testing.T) {
		_, err := PostPushSubscription(site.server)(alice, subscribe(site.host, "https://push.test/2"))
		require.NoError(t, err)

		subscription, err := GetPushSubscription(site.server)(alice, txn.GetPushSubscription{Host: site.host})
		require.NoError(t, err)
		require.Equal(t, "https://push.test/2", subscription.Endpoint)
	})

	t.Run("an empty endpoint is refused", func(t *testing.T) {
		subscription, err := PostPushSubscription(site.server)(otherApp, subscribe(site.host, ""))
		require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
		require.Equal(t, object.WebPushSubscription{}, subscription)
	})

	t.Run("unsubscribing removes only the calling app's subscription", func(t *testing.T) {
		_, err := PostPushSubscription(site.server)(otherApp, subscribe(site.host, "https://push.test/other"))
		require.NoError(t, err)

		_, err = DeletePushSubscription(site.server)(alice, txn.DeletePushSubscription{Host: site.host})
		require.NoError(t, err)

		_, err = GetPushSubscription(site.server)(alice, txn.GetPushSubscription{Host: site.host})
		require.True(t, derp.IsNotFound(err))

		kept, err := GetPushSubscription(site.server)(otherApp, txn.GetPushSubscription{Host: site.host})
		require.NoError(t, err)
		require.Equal(t, "https://push.test/other", kept.Endpoint)
	})
}

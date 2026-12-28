package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestPushSubscription_OmitsSecretsFromErrors requires that no failure reports a browser's push secrets
func TestPushSubscription_OmitsSecretsFromErrors(t *testing.T) {

	// BUG-191: these errors attached the whole subscription, whose Auth secret and Endpoint
	// capability URL together let anyone push to that browser.
	const auth = "push-auth-s3cret"
	const endpoint = "https://push.example/send/capability-t0ken"
	service := PushSubscription{}

	// requireSite fails unless err came from the named site, carrying neither secret
	requireSite := func(t *testing.T, err error, location string, message string) {
		t.Helper()
		require.Equal(t, location, derp.Location(err))
		require.Equal(t, message, derp.Message(err))
		secretcheck.RequireAbsent(t, err, auth)
		secretcheck.RequireAbsent(t, err, endpoint)
	}

	t.Run("Save fails validation", func(t *testing.T) {
		sub := newTestPushSubscription(endpoint, auth)
		sub.P256DH = ""
		err := service.Save(brokenSession{}, &sub, "test")
		requireSite(t, err, "service.PushSubscription.Save", "Validating PushSubscription")
	})

	t.Run("Save fails to write", func(t *testing.T) {
		sub := newTestPushSubscription(endpoint, auth)
		err := service.Save(brokenSession{}, &sub, "test")
		requireSite(t, err, "service.PushSubscription.Save", "Saving PushSubscription")
	})

	t.Run("Delete fails to write", func(t *testing.T) {
		sub := newTestPushSubscription(endpoint, auth)
		err := service.Delete(brokenSession{}, &sub, "test")
		requireSite(t, err, "service.PushSubscription.Delete", "Deleting PushSubscription")
	})
}

// newTestPushSubscription returns a valid PushSubscription with the provided endpoint and auth secret
func newTestPushSubscription(endpoint string, auth string) model.PushSubscription {
	sub := model.NewPushSubscription()
	sub.UserID = primitive.NewObjectID()
	sub.Endpoint = endpoint
	sub.P256DH = "push-public-key"
	sub.Auth = auth
	return sub
}

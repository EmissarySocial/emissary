package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// These tests move a MerchantAccount between two Users in a real MongoDB. They skip when none is reachable.

// TestMerchantAccountImport_RoundTrip confirms that a connected account can be exported and imported, and
// that it arrives unfinished, with nothing that belongs to the other server's Stripe platform
func TestMerchantAccountImport_RoundTrip(t *testing.T) {

	service, _, session := newStripeConnectTestService(t)
	fake := newFakeStripeConnect()
	fake.ready = true
	user := model.NewUser()

	// An account that finished onboarding on the other server
	source := newTestMerchantAccount()
	source.Name = "My Shop"
	source.Description = "Paintings"
	source.Plaintext.SetString(stripeConnectAccountID, "acct_SOMEBODY_ELSE")
	source.Plaintext.SetString(stripeConnectAccountsAPI, stripeConnectAccountsV1)
	require.NoError(t, session.Collection("MerchantAccount").Save(&source, "test"))

	document, err := service.ExportDocument(session, source.UserID, source.MerchantAccountID)
	require.NoError(t, err)

	importItem := model.NewImportItem()
	require.NoError(t, service.Import(session, nil, &importItem, &user, []byte(document)))
	require.Equal(t, source.MerchantAccountID, importItem.RemoteID, "imported Products find the account by its old ID")

	imported := loadOnlyMerchantAccount(t, service, session, user.UserID)
	require.Equal(t, importItem.LocalID, imported.MerchantAccountID)
	require.Equal(t, "My Shop", imported.Name)
	require.Equal(t, "Paintings", imported.Description)
	require.True(t, imported.IsPending())
	require.Empty(t, imported.Plaintext, "the other server's Stripe account is not trusted")
	require.False(t, imported.Vault.HasString("restrictedKey"))

	// "Continue Setup" creates a Stripe account on this server's platform, and stores its key
	_, err = service.beginStripeConnect(session, fake, testStripePlatform, user.UserID, imported.MerchantAccountID)
	require.NoError(t, err)
	require.NotContains(t, fake.links, "acct_SOMEBODY_ELSE")

	require.NoError(t, service.refreshStripeConnectState(session, fake, testStripePlatform, user.UserID, imported.MerchantAccountID))

	connected := loadOnlyMerchantAccount(t, service, session, user.UserID)
	require.False(t, connected.IsPending())
	require.Equal(t, testStripePlatform.liveMode, connected.LiveMode)

	restrictedKey, err := service.stripe_getRestrictedKey(&connected)
	require.NoError(t, err)
	require.Equal(t, testStripePlatform.restrictedKey, restrictedKey)
}

// TestMerchantAccountImport_UntrustedDocument confirms that a document cannot choose the Stripe account,
// the key, or the state of the record it creates
func TestMerchantAccountImport_UntrustedDocument(t *testing.T) {

	service, _, session := newStripeConnectTestService(t)
	user := model.NewUser()
	importItem := model.NewImportItem()

	document := `{"MerchantAccountID":"` + newHexID() + `","UserID":"` + newHexID() + `","Type":"STRIPE-CONNECT","StateID":"READY",` +
		`"Plaintext":{"accountId":"acct_VICTIM"},"Vault":{"restrictedKey":"rk_live_FORGED"},"LiveMode":true,"APIKeyExpirationDate":99999999999}`

	require.NoError(t, service.Import(session, nil, &importItem, &user, []byte(document)))

	imported := loadOnlyMerchantAccount(t, service, session, user.UserID)
	require.True(t, imported.IsPending())
	require.Empty(t, imported.Plaintext)
	require.False(t, imported.Vault.HasString("restrictedKey"))
	require.False(t, imported.LiveMode)
	require.Zero(t, imported.APIKeyExpirationDate)
}

// TestMerchantAccountImport_KeepsUnfinishedAccount confirms that an import does not replace, or later
// undo, an account that the User is already setting up
func TestMerchantAccountImport_KeepsUnfinishedAccount(t *testing.T) {

	service, _, session := newStripeConnectTestService(t)
	user := model.NewUser()

	_, err := service.beginStripeConnect(session, newFakeStripeConnect(), testStripePlatform, user.UserID, primitive.NilObjectID)
	require.NoError(t, err)

	started := loadOnlyMerchantAccount(t, service, session, user.UserID)

	importItem := model.NewImportItem()
	importItem.UserID = user.UserID
	document := []byte(`{"MerchantAccountID":"` + newHexID() + `","Type":"STRIPE-CONNECT","Name":"Shop"}`)

	err = service.Import(session, nil, &importItem, &user, document)
	require.True(t, derp.IsBadRequest(err), "the User is told why, before the database refuses the record")
	require.NoError(t, service.UndoImport(session, &importItem))
	require.Equal(t, started.MerchantAccountID, loadOnlyMerchantAccount(t, service, session, user.UserID).MerchantAccountID)
}

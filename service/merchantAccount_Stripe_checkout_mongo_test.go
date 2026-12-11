package service

import (
	"context"
	"sync"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	querysync "github.com/EmissarySocial/emissary/queries/sync"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"github.com/stripe/stripe-go/v78"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

/******************************************
 * Stripe Checkout Fulfillment (BUG-003345)
 *
 * A Checkout Session grants its Privilege only once its payment
 * clears, and only once, whether the buyer's return URL or the
 * webhook arrives first, and however often either repeats.
 ******************************************/

// checkoutTestBuyer is the email address that every test Checkout Session reports
const checkoutTestBuyer = "buyer@example.com"

// checkoutFixture holds the database and records that one checkout test runs against
type checkoutFixture struct {
	database        *mongo.Database
	merchantAccount model.MerchantAccount
	product         model.Product
}

// newCheckoutFixture stores a Stripe Connect MerchantAccount and one Product it sells, in a throwaway
// replica-set database that holds the real Privilege and Identity indexes
func newCheckoutFixture(t *testing.T) checkoutFixture {

	t.Helper()

	database := newDomainTestDatabase(t)
	require.NoError(t, querysync.Privilege(context.Background(), database))
	require.NoError(t, querysync.Identity(context.Background(), database))

	session := newOAuthClientSession(t, database)

	merchantAccount := model.NewMerchantAccount()
	merchantAccount.UserID = primitive.NewObjectID()
	merchantAccount.Type = model.ConnectionProviderStripeConnect
	merchantAccount.Vault = newSealedVault(t, "restrictedKey", "rk_test_1")
	merchantAccount.Plaintext.SetString("accountId", "acct_1")
	require.NoError(t, session.Collection("MerchantAccount").Save(&merchantAccount, "Stored for test"))

	product := model.NewProduct()
	product.UserID = merchantAccount.UserID
	product.MerchantAccountID = merchantAccount.MerchantAccountID
	product.RemoteID = "price_1"
	product.Name = "Local Name"
	require.NoError(t, session.Collection("Product").Save(&product, "Stored for test"))

	return checkoutFixture{
		database:        database,
		merchantAccount: merchantAccount,
		product:         product,
	}
}

// server returns one server's MerchantAccount service and session, wired to the services that a
// checkout reaches
func (fixture checkoutFixture) server(t *testing.T) (*MerchantAccount, data.Session) {

	t.Helper()

	identityService := Identity{}
	circleService := Circle{}
	productService := Product{}
	privilegeService := Privilege{identityService: &identityService, circleService: &circleService}
	identityService.privilegeService = &privilegeService
	circleService.privilegeService = &privilegeService

	merchantAccountService := MerchantAccount{
		identityService:  &identityService,
		privilegeService: &privilegeService,
		productService:   &productService,
		encryptionKey:    testDomainCipher,
	}

	return &merchantAccountService, newOAuthClientSession(t, fixture.database)
}

// livePrivileges counts the live Privileges that record a purchase
func (fixture checkoutFixture) livePrivileges(t *testing.T, remotePurchaseID string) int64 {

	t.Helper()

	count, err := fixture.database.Collection("Privilege").CountDocuments(context.Background(), bson.M{"remotePurchaseId": remotePurchaseID, "deleteDate": 0})
	require.NoError(t, err)
	return count
}

// identities counts the Identities in the database
func (fixture checkoutFixture) identities(t *testing.T) int64 {

	t.Helper()

	count, err := fixture.database.Collection("Identity").CountDocuments(context.Background(), bson.M{})
	require.NoError(t, err)
	return count
}

// paidCheckoutSession returns a complete, paid, one-time Checkout Session that sells priceID
func paidCheckoutSession(checkoutSessionID string, priceID string) stripe.CheckoutSession {

	return stripe.CheckoutSession{
		ID:              checkoutSessionID,
		Status:          stripe.CheckoutSessionStatusComplete,
		PaymentStatus:   stripe.CheckoutSessionPaymentStatusPaid,
		Customer:        &stripe.Customer{ID: "cus_1"},
		CustomerDetails: &stripe.CheckoutSessionCustomerDetails{Email: checkoutTestBuyer, Name: "Buyer"},
		LineItems: &stripe.LineItemList{
			Data: []*stripe.LineItem{{
				ID: "li_1",
				Price: &stripe.Price{
					ID:         priceID,
					Currency:   "usd",
					UnitAmount: 500,
					Product:    &stripe.Product{ID: "prod_1", Name: "Stripe Name"},
				},
			}},
		},
	}
}

// TestStripeFulfill_GrantsAPaidSessionOnce confirms a paid session grants one Privilege, and that every
// later call returns that same Privilege without granting another
func TestStripeFulfill_GrantsAPaidSessionOnce(t *testing.T) {

	fixture := newCheckoutFixture(t)
	service, session := fixture.server(t)
	checkoutSession := paidCheckoutSession("cs_test_1", "price_1")

	first, err := service.stripe_fulfillCheckoutSession(session, &fixture.merchantAccount, &fixture.product, checkoutSession)
	require.NoError(t, err)
	require.Equal(t, CheckoutStatusGranted, first.Status)
	require.True(t, first.IsGranted())

	privilege := first.Privilege
	require.Equal(t, "cs_test_1", privilege.RemotePurchaseID)
	require.Equal(t, "cus_1", privilege.RemotePersonID)
	require.Equal(t, "price_1", privilege.RemoteProductID)
	require.Equal(t, "Stripe Name", privilege.Name)
	require.Equal(t, model.PrivilegeRecurringTypeOnetime, privilege.RecurringType)
	require.Equal(t, fixture.product.ProductID, privilege.ProductID)
	require.Equal(t, fixture.merchantAccount.MerchantAccountID, privilege.MerchantAccountID)
	require.Equal(t, checkoutTestBuyer, privilege.IdentifierValue)
	require.False(t, privilege.IdentityID.IsZero())

	// A replayed return URL, or a webhook after the return URL, grants nothing more
	for range 3 {
		again, err := service.stripe_fulfillCheckoutSession(session, &fixture.merchantAccount, &fixture.product, checkoutSession)
		require.NoError(t, err)
		require.Equal(t, CheckoutStatusExisting, again.Status)
		require.True(t, again.IsGranted())
		require.Equal(t, privilege.PrivilegeID, again.Privilege.PrivilegeID)
	}

	require.Equal(t, int64(1), fixture.livePrivileges(t, "cs_test_1"))
}

// TestStripeFulfill_PendingPaymentGrantsNothing confirms a session whose payment has not cleared
// grants nothing, and creates no Identity
func TestStripeFulfill_PendingPaymentGrantsNothing(t *testing.T) {

	fixture := newCheckoutFixture(t)
	service, session := fixture.server(t)

	checkoutSession := paidCheckoutSession("cs_test_1", "price_1")
	checkoutSession.PaymentStatus = stripe.CheckoutSessionPaymentStatusUnpaid

	result, err := service.stripe_fulfillCheckoutSession(session, &fixture.merchantAccount, &fixture.product, checkoutSession)
	require.NoError(t, err)
	require.Equal(t, CheckoutStatusPending, result.Status)
	require.False(t, result.IsGranted())

	require.Zero(t, fixture.livePrivileges(t, "cs_test_1"))
	require.Zero(t, fixture.identities(t), "no Identity is created for an unpaid session")

	// When the payment clears, the same session is granted
	checkoutSession.PaymentStatus = stripe.CheckoutSessionPaymentStatusPaid

	result, err = service.stripe_fulfillCheckoutSession(session, &fixture.merchantAccount, &fixture.product, checkoutSession)
	require.NoError(t, err)
	require.Equal(t, CheckoutStatusGranted, result.Status)
}

// TestStripeFulfill_NoPaymentRequiredIsGranted confirms a session that needed no payment, such as a
// free trial, is granted
func TestStripeFulfill_NoPaymentRequiredIsGranted(t *testing.T) {

	fixture := newCheckoutFixture(t)
	service, session := fixture.server(t)

	checkoutSession := paidCheckoutSession("cs_test_1", "price_1")
	checkoutSession.PaymentStatus = stripe.CheckoutSessionPaymentStatusNoPaymentRequired

	result, err := service.stripe_fulfillCheckoutSession(session, &fixture.merchantAccount, &fixture.product, checkoutSession)
	require.NoError(t, err)
	require.Equal(t, CheckoutStatusGranted, result.Status)
}

// TestStripeFulfill_Refusals confirms a session that is unfinished, sells another product, or lacks
// its customer is refused, and grants nothing
func TestStripeFulfill_Refusals(t *testing.T) {

	testCases := map[string]func(*stripe.CheckoutSession){
		"Open": func(checkoutSession *stripe.CheckoutSession) {
			checkoutSession.Status = stripe.CheckoutSessionStatusOpen
		},
		"Expired": func(checkoutSession *stripe.CheckoutSession) {
			checkoutSession.Status = stripe.CheckoutSessionStatusExpired
		},
		"OtherProduct": func(checkoutSession *stripe.CheckoutSession) {
			checkoutSession.LineItems.Data[0].Price.ID = "price_other"
		},
		"NoLineItems":     func(checkoutSession *stripe.CheckoutSession) { checkoutSession.LineItems = nil },
		"NoCustomer":      func(checkoutSession *stripe.CheckoutSession) { checkoutSession.Customer = nil },
		"NoCustomerEmail": func(checkoutSession *stripe.CheckoutSession) { checkoutSession.CustomerDetails = nil },
	}

	fixture := newCheckoutFixture(t)
	service, session := fixture.server(t)

	for name, mutate := range testCases {

		t.Run(name, func(t *testing.T) {

			checkoutSession := paidCheckoutSession("cs_test_"+name, "price_1")
			mutate(&checkoutSession)

			_, err := service.stripe_fulfillCheckoutSession(session, &fixture.merchantAccount, &fixture.product, checkoutSession)
			require.Error(t, err)
			require.Equal(t, 400, derp.ErrorCode(err))
			require.Zero(t, fixture.livePrivileges(t, "cs_test_"+name))
		})
	}
}

// TestStripeFulfill_RevokedStaysRevoked confirms a purchase that was revoked is not granted again by
// a replayed return URL or webhook
func TestStripeFulfill_RevokedStaysRevoked(t *testing.T) {

	fixture := newCheckoutFixture(t)
	service, session := fixture.server(t)
	checkoutSession := paidCheckoutSession("cs_test_1", "price_1")

	granted, err := service.stripe_fulfillCheckoutSession(session, &fixture.merchantAccount, &fixture.product, checkoutSession)
	require.NoError(t, err)

	require.NoError(t, service.privilegeService.Delete(session, &granted.Privilege, "Refunded"))

	again, err := service.stripe_fulfillCheckoutSession(session, &fixture.merchantAccount, &fixture.product, checkoutSession)
	require.NoError(t, err)
	require.Equal(t, CheckoutStatusRevoked, again.Status)
	require.False(t, again.IsGranted())
	require.Equal(t, granted.Privilege.PrivilegeID, again.Privilege.PrivilegeID)
	require.Zero(t, fixture.livePrivileges(t, "cs_test_1"))
}

// TestStripeFulfill_Subscriptions confirms a subscription is recorded by its own ID, and that one that
// is no longer active is not granted
func TestStripeFulfill_Subscriptions(t *testing.T) {

	fixture := newCheckoutFixture(t)
	service, session := fixture.server(t)

	t.Run("Active", func(t *testing.T) {

		checkoutSession := paidCheckoutSession("cs_test_active", "price_1")
		checkoutSession.Subscription = &stripe.Subscription{ID: "sub_active", Status: stripe.SubscriptionStatusActive}

		result, err := service.stripe_fulfillCheckoutSession(session, &fixture.merchantAccount, &fixture.product, checkoutSession)
		require.NoError(t, err)
		require.Equal(t, CheckoutStatusGranted, result.Status)
		require.Equal(t, "sub_active", result.Privilege.RemotePurchaseID)
	})

	t.Run("Canceled", func(t *testing.T) {

		checkoutSession := paidCheckoutSession("cs_test_canceled", "price_1")
		checkoutSession.Subscription = &stripe.Subscription{ID: "sub_canceled", Status: stripe.SubscriptionStatusCanceled}

		_, err := service.stripe_fulfillCheckoutSession(session, &fixture.merchantAccount, &fixture.product, checkoutSession)
		require.Error(t, err)
		require.Zero(t, fixture.livePrivileges(t, "sub_canceled"))
	})
}

// TestStripeFulfill_TwoServersGrantOnce confirms that servers fulfilling one session at once grant
// one Privilege between them, and that every one of them reports it
func TestStripeFulfill_TwoServersGrantOnce(t *testing.T) {

	const servers = 8

	fixture := newCheckoutFixture(t)

	// The buyer's Identity already exists, so the race is over the Privilege alone
	identityService, identitySession := fixture.server(t)
	_, err := identityService.identityService.LoadOrCreate(identitySession, "Buyer", model.IdentifierTypeEmail, checkoutTestBuyer)
	require.NoError(t, err)

	for round := range 5 {

		checkoutSession := paidCheckoutSession("cs_test_race_"+primitive.NewObjectID().Hex(), "price_1")

		services := make([]*MerchantAccount, servers)
		sessions := make([]data.Session, servers)

		for index := range servers {
			services[index], sessions[index] = fixture.server(t)
		}

		start := make(chan struct{})
		results := make([]CheckoutResult, servers)
		errors := make([]error, servers)

		var wait sync.WaitGroup

		for index := range servers {
			wait.Add(1)
			go func() {
				defer wait.Done()
				<-start
				results[index], errors[index] = services[index].stripe_fulfillCheckoutSession(sessions[index], &fixture.merchantAccount, &fixture.product, checkoutSession)
			}()
		}

		close(start)
		wait.Wait()

		granted := 0

		for index := range servers {
			require.NoError(t, errors[index], "round %d, server %d", round, index)
			require.True(t, results[index].IsGranted(), "round %d, server %d", round, index)
			require.Equal(t, results[0].Privilege.PrivilegeID, results[index].Privilege.PrivilegeID, "round %d, server %d", round, index)

			if results[index].Status == CheckoutStatusGranted {
				granted++
			}
		}

		require.Equal(t, 1, granted, "round %d: exactly one server grants, so one signin link is sent", round)
		require.Equal(t, int64(1), fixture.livePrivileges(t, checkoutSession.ID), "round %d", round)
	}
}

// TestStripeRevoke confirms a failed payment revokes what was granted for it, and that a session Stripe
// reports as paid is never revoked
func TestStripeRevoke(t *testing.T) {

	fixture := newCheckoutFixture(t)
	service, session := fixture.server(t)

	checkoutSession := paidCheckoutSession("cs_test_1", "price_1")

	granted, err := service.stripe_fulfillCheckoutSession(session, &fixture.merchantAccount, &fixture.product, checkoutSession)
	require.NoError(t, err)

	// A paid session is left alone, whatever the event said
	result, err := service.stripe_revokeCheckoutSession(session, checkoutSession)
	require.NoError(t, err)
	require.Empty(t, result.Status)
	require.Equal(t, int64(1), fixture.livePrivileges(t, "cs_test_1"))

	// An unpaid one is revoked
	checkoutSession.PaymentStatus = stripe.CheckoutSessionPaymentStatusUnpaid

	result, err = service.stripe_revokeCheckoutSession(session, checkoutSession)
	require.NoError(t, err)
	require.Equal(t, CheckoutStatusRevoked, result.Status)
	require.Equal(t, granted.Privilege.PrivilegeID, result.Privilege.PrivilegeID)
	require.Zero(t, fixture.livePrivileges(t, "cs_test_1"))

	// And revoking it again finds nothing to do
	result, err = service.stripe_revokeCheckoutSession(session, checkoutSession)
	require.NoError(t, err)
	require.Empty(t, result.Status)
}

// TestStripeLoadCheckoutMetadata confirms the webhook acts only on a session that this server created,
// for a Product that the sending Stripe account's MerchantAccount sells
func TestStripeLoadCheckoutMetadata(t *testing.T) {

	fixture := newCheckoutFixture(t)
	service, session := fixture.server(t)

	// A Product that another MerchantAccount sells
	otherProduct := model.NewProduct()
	otherProduct.MerchantAccountID = primitive.NewObjectID()
	otherProduct.RemoteID = "price_1"
	require.NoError(t, session.Collection("Product").Save(&otherProduct, "Stored for test"))

	metadata := func(merchantAccountID string, productID string) map[string]string {
		return map[string]string{
			stripeCheckoutMetadataMerchantAccountID: merchantAccountID,
			stripeCheckoutMetadataProductID:         productID,
		}
	}

	merchantAccountID := fixture.merchantAccount.MerchantAccountID.Hex()
	productID := fixture.product.ProductID.Hex()

	t.Run("Found", func(t *testing.T) {
		merchantAccount, product, err := service.stripe_loadCheckoutMetadata(session, metadata(merchantAccountID, productID), "acct_1")
		require.NoError(t, err)
		require.Equal(t, fixture.merchantAccount.MerchantAccountID, merchantAccount.MerchantAccountID)
		require.Equal(t, fixture.product.ProductID, product.ProductID)
	})

	refusals := map[string]struct {
		metadata  map[string]string
		accountID string
	}{
		"NoMetadata":          {nil, "acct_1"},
		"BadMerchantAccount":  {metadata("not-an-id", productID), "acct_1"},
		"BadProduct":          {metadata(merchantAccountID, "not-an-id"), "acct_1"},
		"UnknownMerchant":     {metadata(primitive.NewObjectID().Hex(), productID), "acct_1"},
		"UnknownProduct":      {metadata(merchantAccountID, primitive.NewObjectID().Hex()), "acct_1"},
		"OtherAccount":        {metadata(merchantAccountID, productID), "acct_other"},
		"PlatformAccount":     {metadata(merchantAccountID, productID), ""},
		"OtherMerchantsGoods": {metadata(merchantAccountID, otherProduct.ProductID.Hex()), "acct_1"},
	}

	for name, refusal := range refusals {
		t.Run(name, func(t *testing.T) {
			_, _, err := service.stripe_loadCheckoutMetadata(session, refusal.metadata, refusal.accountID)
			require.True(t, derp.IsNotFound(err), "got %v", err)
		})
	}
}

// TestReceiveStripeCheckoutEvent_IgnoresOtherEvents confirms an event that does not concern a payment
// changes nothing, and that a payment event without data is refused before Stripe is called
func TestReceiveStripeCheckoutEvent_IgnoresOtherEvents(t *testing.T) {

	fixture := newCheckoutFixture(t)
	service, session := fixture.server(t)

	result, err := service.ReceiveStripeCheckoutEvent(session, stripe.Event{Type: stripe.EventTypeCheckoutSessionExpired})
	require.NoError(t, err)
	require.Empty(t, result.Status)

	_, err = service.ReceiveStripeCheckoutEvent(session, stripe.Event{Type: stripe.EventTypeCheckoutSessionCompleted})
	require.Equal(t, 400, derp.ErrorCode(err))

	_, err = service.ReceiveStripeCheckoutEvent(session, stripe.Event{
		Type: stripe.EventTypeCheckoutSessionCompleted,
		Data: &stripe.EventData{Raw: []byte(`{"id":"cs_test_1","metadata":{}}`)},
	})
	require.True(t, derp.IsNotFound(err), "a session this server did not create is ignored")
}

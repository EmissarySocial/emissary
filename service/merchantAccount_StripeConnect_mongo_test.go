package service

import (
	"context"
	"strings"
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
 * Stripe Connect Onboarding (BUG-006128)
 ******************************************/

// fakeStripeConnect is a stripeConnectAPI that answers from memory.  Like Stripe, it answers a
// repeated idempotency key with the account it created the first time.
type fakeStripeConnect struct {
	lock         sync.Mutex
	accounts     map[string]string // idempotency key -> account ID
	ready        bool              // what Account reports for every account
	failCreate   bool              // AccountCreate fails when TRUE
	creates      int               // calls to AccountCreate, including repeats
	reads        int               // calls to Account
	links        []string          // the account ID of each link created, in order
	refreshURLs  []string
	returnURLs   []string
	usedAPIKeyOK bool // every call used the platform's key
}

// newFakeStripeConnect returns a fakeStripeConnect with no accounts
func newFakeStripeConnect() *fakeStripeConnect {
	return &fakeStripeConnect{
		accounts:     make(map[string]string),
		usedAPIKeyOK: true,
	}
}

// Account reports whether an account has finished onboarding
func (fake *fakeStripeConnect) Account(restrictedKey string, accountID string) (stripe.Account, error) {
	fake.lock.Lock()
	defer fake.lock.Unlock()
	fake.checkKey(restrictedKey)
	fake.reads++
	return stripe.Account{ID: accountID, DetailsSubmitted: fake.ready, ChargesEnabled: fake.ready}, nil
}

// AccountCreate creates an account, or returns the one already created with this idempotency key
func (fake *fakeStripeConnect) AccountCreate(restrictedKey string, idempotencyKey string) (stripe.Account, error) {
	fake.lock.Lock()
	defer fake.lock.Unlock()
	fake.checkKey(restrictedKey)
	fake.creates++

	if fake.failCreate {
		return stripe.Account{}, derp.BadGateway("fakeStripeConnect.AccountCreate", "Stripe is unavailable")
	}

	if accountID, exists := fake.accounts[idempotencyKey]; exists {
		return stripe.Account{ID: accountID}, nil
	}

	accountID := "acct_" + primitive.NewObjectID().Hex()
	fake.accounts[idempotencyKey] = accountID
	return stripe.Account{ID: accountID}, nil
}

// AccountLinkCreate records the link it was asked for
func (fake *fakeStripeConnect) AccountLinkCreate(restrictedKey string, accountID string, refreshURL string, returnURL string) (stripe.AccountLink, error) {
	fake.lock.Lock()
	defer fake.lock.Unlock()
	fake.checkKey(restrictedKey)
	fake.links = append(fake.links, accountID)
	fake.refreshURLs = append(fake.refreshURLs, refreshURL)
	fake.returnURLs = append(fake.returnURLs, returnURL)
	return stripe.AccountLink{URL: "https://connect.stripe.test/setup/" + accountID}, nil
}

// checkKey records whether a call used the platform's key.  The caller holds the lock.
func (fake *fakeStripeConnect) checkKey(restrictedKey string) {
	if restrictedKey != testStripePlatform.restrictedKey {
		fake.usedAPIKeyOK = false
	}
}

// accountCount returns how many distinct Stripe accounts were created
func (fake *fakeStripeConnect) accountCount() int {
	fake.lock.Lock()
	defer fake.lock.Unlock()
	return len(fake.accounts)
}

// testStripePlatform is the domain's Stripe Connect configuration in these tests
var testStripePlatform = stripeConnectPlatform{restrictedKey: "rk_test_platform", liveMode: true}

// newStripeConnectTestService returns a MerchantAccount service on a throwaway replica-set database
// that holds the real indexes
func newStripeConnectTestService(t *testing.T) (*MerchantAccount, *mongo.Database, data.Session) {

	t.Helper()

	database := newDomainTestDatabase(t)
	require.NoError(t, querysync.MerchantAccount(context.Background(), database))

	return newStripeConnectServer(), database, newOAuthClientSession(t, database)
}

// newStripeConnectServer returns one server's MerchantAccount service
func newStripeConnectServer() *MerchantAccount {
	return &MerchantAccount{encryptionKey: testDomainCipher, host: "https://shop.example.test"}
}

// countMerchantAccounts returns how many live MerchantAccounts a User holds
func countMerchantAccounts(t *testing.T, database *mongo.Database, userID primitive.ObjectID) int64 {

	t.Helper()

	count, err := database.Collection("MerchantAccount").CountDocuments(context.Background(), bson.M{"userId": userID, "deleteDate": 0})
	require.NoError(t, err)
	return count
}

// loadOnlyMerchantAccount loads the one MerchantAccount a User holds
func loadOnlyMerchantAccount(t *testing.T, service *MerchantAccount, session data.Session, userID primitive.ObjectID) model.MerchantAccount {

	t.Helper()

	accounts, err := service.QueryByUser(session, userID)
	require.NoError(t, err)
	require.Len(t, accounts, 1)

	result := model.NewMerchantAccount()
	require.NoError(t, service.LoadByUserAndID(session, userID, accounts[0].MerchantAccountID, &result))
	return result
}

// TestBeginStripeConnect_FirstVisit confirms that a first visit stores one PENDING account, creates one
// Stripe account keyed on the record's ID, and links back to that record
func TestBeginStripeConnect_FirstVisit(t *testing.T) {

	service, database, session := newStripeConnectTestService(t)
	fake := newFakeStripeConnect()
	userID := primitive.NewObjectID()

	onboardingURL, err := service.beginStripeConnect(session, fake, testStripePlatform, userID, primitive.NilObjectID)
	require.NoError(t, err)

	require.Equal(t, int64(1), countMerchantAccounts(t, database, userID))
	merchantAccount := loadOnlyMerchantAccount(t, service, session, userID)
	id := merchantAccount.MerchantAccountID.Hex()

	require.True(t, merchantAccount.IsPending())
	require.Equal(t, model.ConnectionProviderStripeConnect, merchantAccount.Type)
	require.True(t, merchantAccount.LiveMode)
	require.Contains(t, fake.accounts, "merchantAccount-"+id)
	require.Equal(t, fake.accounts["merchantAccount-"+id], merchantAccount.Plaintext.GetString("accountId"))
	require.Equal(t, "https://connect.stripe.test/setup/"+merchantAccount.Plaintext.GetString("accountId"), onboardingURL)
	require.Equal(t, []string{"https://shop.example.test/.stripe-connect/connect?merchantAccountId=" + id}, fake.refreshURLs)
	require.Equal(t, []string{"https://shop.example.test/.stripe-connect/return?merchantAccountId=" + id}, fake.returnURLs)
	require.True(t, fake.usedAPIKeyOK)

	// The platform key is still copied into the account, because product listings read it from there
	vault, err := service.DecryptVault(&merchantAccount, "restrictedKey")
	require.NoError(t, err)
	require.Equal(t, testStripePlatform.restrictedKey, vault.GetString("restrictedKey"))
}

// TestBeginStripeConnect_SecondVisitResumes confirms that clicking the Stripe card again, with or without
// the account's ID, resumes the same account rather than creating another (the tester's steps)
func TestBeginStripeConnect_SecondVisitResumes(t *testing.T) {

	service, database, session := newStripeConnectTestService(t)
	fake := newFakeStripeConnect()
	userID := primitive.NewObjectID()

	_, err := service.beginStripeConnect(session, fake, testStripePlatform, userID, primitive.NilObjectID)
	require.NoError(t, err)

	merchantAccount := loadOnlyMerchantAccount(t, service, session, userID)

	// "Connect Another" names no account; Stripe's refresh_url names this one
	_, err = service.beginStripeConnect(session, fake, testStripePlatform, userID, primitive.NilObjectID)
	require.NoError(t, err)

	_, err = service.beginStripeConnect(session, fake, testStripePlatform, userID, merchantAccount.MerchantAccountID)
	require.NoError(t, err)

	require.Equal(t, int64(1), countMerchantAccounts(t, database, userID))
	require.Equal(t, 1, fake.creates, "only the first visit creates a Stripe account")
	require.Len(t, fake.links, 3, "every visit gets a fresh link")

	for _, accountID := range fake.links {
		require.Equal(t, merchantAccount.Plaintext.GetString("accountId"), accountID)
	}
}

// TestBeginStripeConnect_FailedCreateIsResumed confirms that a Stripe failure after the record is saved
// leaves that record to resume, and that the retry reaches the same idempotency key
func TestBeginStripeConnect_FailedCreateIsResumed(t *testing.T) {

	service, database, session := newStripeConnectTestService(t)
	fake := newFakeStripeConnect()
	fake.failCreate = true
	userID := primitive.NewObjectID()

	_, err := service.beginStripeConnect(session, fake, testStripePlatform, userID, primitive.NilObjectID)
	require.Error(t, err)

	merchantAccount := loadOnlyMerchantAccount(t, service, session, userID)
	require.True(t, merchantAccount.IsPending())
	require.Empty(t, merchantAccount.Plaintext.GetString("accountId"))

	fake.failCreate = false

	_, err = service.beginStripeConnect(session, fake, testStripePlatform, userID, primitive.NilObjectID)
	require.NoError(t, err)

	require.Equal(t, int64(1), countMerchantAccounts(t, database, userID))
	require.Contains(t, fake.accounts, "merchantAccount-"+merchantAccount.MerchantAccountID.Hex())
	require.Equal(t, 1, fake.accountCount())
}

// TestBeginStripeConnect_FinishedAccountGoesToSettings confirms that a link to an account that has
// finished onboarding returns the User to their settings, and calls Stripe for nothing
func TestBeginStripeConnect_FinishedAccountGoesToSettings(t *testing.T) {

	service, database, session := newStripeConnectTestService(t)
	fake := newFakeStripeConnect()
	userID := primitive.NewObjectID()

	merchantAccount := model.NewMerchantAccount()
	merchantAccount.UserID = userID
	merchantAccount.Type = model.ConnectionProviderStripeConnect
	merchantAccount.StateID.Set(model.MerchantAccountStateReady)
	require.NoError(t, service.Save(session, &merchantAccount, "Stored for test"))

	onboardingURL, err := service.beginStripeConnect(session, fake, testStripePlatform, userID, merchantAccount.MerchantAccountID)
	require.NoError(t, err)

	require.Equal(t, "https://shop.example.test/@me/settings/payments", onboardingURL)
	require.Zero(t, fake.creates)
	require.Empty(t, fake.links)
	require.Equal(t, int64(1), countMerchantAccounts(t, database, userID))

	// And a visit that names no account starts a new one beside it, because only a PENDING one is resumed
	_, err = service.beginStripeConnect(session, fake, testStripePlatform, userID, primitive.NilObjectID)
	require.NoError(t, err)
	require.Equal(t, int64(2), countMerchantAccounts(t, database, userID))
}

// TestBeginStripeConnect_OtherUsersAccount confirms that a link naming another User's account is refused
func TestBeginStripeConnect_OtherUsersAccount(t *testing.T) {

	service, _, session := newStripeConnectTestService(t)
	fake := newFakeStripeConnect()
	owner := primitive.NewObjectID()

	_, err := service.beginStripeConnect(session, fake, testStripePlatform, owner, primitive.NilObjectID)
	require.NoError(t, err)
	merchantAccount := loadOnlyMerchantAccount(t, service, session, owner)

	_, err = service.beginStripeConnect(session, fake, testStripePlatform, primitive.NewObjectID(), merchantAccount.MerchantAccountID)
	require.True(t, derp.IsNotFound(err), "got %v", err)
	require.Len(t, fake.links, 1, "no link is made for the other User")
}

// TestBeginStripeConnect_TwoServersCreateOne races eight servers that share nothing but the database,
// each starting onboarding for one User, and confirms that idx_MerchantAccount_OnePending leaves one
// account, and that Stripe's idempotency key leaves one Stripe account
func TestBeginStripeConnect_TwoServersCreateOne(t *testing.T) {

	const servers = 8

	_, database, _ := newStripeConnectTestService(t)

	for round := range 5 {

		fake := newFakeStripeConnect()
		userID := primitive.NewObjectID()
		sessions := make([]data.Session, servers)
		services := make([]*MerchantAccount, servers)

		for index := range servers {
			sessions[index] = newOAuthClientSession(t, database)
			services[index] = newStripeConnectServer()
		}

		start := make(chan struct{})
		results := make([]string, servers)
		errors := make([]error, servers)

		var wait sync.WaitGroup

		for index := range servers {
			wait.Add(1)
			go func() {
				defer wait.Done()
				<-start
				results[index], errors[index] = services[index].beginStripeConnect(sessions[index], fake, testStripePlatform, userID, primitive.NilObjectID)
			}()
		}

		close(start)
		wait.Wait()

		for index := range servers {
			require.NoError(t, errors[index], "round %d, server %d", round, index)
			require.Equal(t, results[0], results[index], "round %d: every server must link to the one Stripe account", round)
		}

		require.Equal(t, int64(1), countMerchantAccounts(t, database, userID), "round %d", round)
		require.Equal(t, 1, fake.accountCount(), "round %d", round)
	}
}

// TestRefreshStripeConnectState confirms that an account becomes READY only once Stripe says it can take
// payments, and that an account with nothing to ask about makes no call
func TestRefreshStripeConnectState(t *testing.T) {

	service, _, session := newStripeConnectTestService(t)
	fake := newFakeStripeConnect()
	userID := primitive.NewObjectID()

	_, err := service.beginStripeConnect(session, fake, testStripePlatform, userID, primitive.NilObjectID)
	require.NoError(t, err)
	merchantAccountID := loadOnlyMerchantAccount(t, service, session, userID).MerchantAccountID

	// Stripe says onboarding is unfinished, so the account stays PENDING
	require.NoError(t, service.refreshStripeConnectState(session, fake, testStripePlatform, userID, merchantAccountID))
	require.True(t, loadOnlyMerchantAccount(t, service, session, userID).IsPending())

	// Stripe says it is finished, so the account becomes READY
	fake.ready = true
	require.NoError(t, service.refreshStripeConnectState(session, fake, testStripePlatform, userID, merchantAccountID))

	merchantAccount := loadOnlyMerchantAccount(t, service, session, userID)
	require.False(t, merchantAccount.IsPending())
	require.Equal(t, model.MerchantAccountStateReady, merchantAccount.StateID.Value())

	// A finished account is never asked about again
	require.NoError(t, service.refreshStripeConnectState(session, fake, testStripePlatform, userID, merchantAccountID))
	require.Equal(t, 2, fake.reads)

	// Another User cannot refresh this account
	err = service.refreshStripeConnectState(session, fake, testStripePlatform, primitive.NewObjectID(), merchantAccountID)
	require.True(t, derp.IsNotFound(err), "got %v", err)
}

// TestRefreshStripeConnectState_NoStripeAccount confirms that an account whose Stripe account was never
// created is left PENDING without asking Stripe
func TestRefreshStripeConnectState_NoStripeAccount(t *testing.T) {

	service, _, session := newStripeConnectTestService(t)
	fake := newFakeStripeConnect()
	fake.failCreate = true
	userID := primitive.NewObjectID()

	_, err := service.beginStripeConnect(session, fake, testStripePlatform, userID, primitive.NilObjectID)
	require.Error(t, err)
	merchantAccountID := loadOnlyMerchantAccount(t, service, session, userID).MerchantAccountID

	fake.ready = true
	require.NoError(t, service.refreshStripeConnectState(session, fake, testStripePlatform, userID, merchantAccountID))
	require.True(t, loadOnlyMerchantAccount(t, service, session, userID).IsPending())
	require.Zero(t, fake.reads)
}

// TestMerchantAccount_SaveRefusesAStateBackToPending confirms that Save allows only the moves onboarding makes
func TestMerchantAccount_SaveRefusesAStateBackToPending(t *testing.T) {

	service, _, session := newStripeConnectTestService(t)

	merchantAccount := model.NewMerchantAccount()
	merchantAccount.UserID = primitive.NewObjectID()
	merchantAccount.Type = model.ConnectionProviderStripeConnect
	merchantAccount.StateID.Set(model.MerchantAccountStateReady)
	require.NoError(t, service.Save(session, &merchantAccount, "Stored for test"))

	// The saved state is the baseline, so saving the same copy again is not a move
	require.NoError(t, service.Save(session, &merchantAccount, "Saved again"))

	merchantAccount.StateID.Set(model.MerchantAccountStatePending)
	err := service.Save(session, &merchantAccount, "Moved back")
	require.True(t, derp.IsBadRequest(err), "got %v", err)
}

// TestMerchantAccount_SaveFinishesARecordWithNoState confirms that a record saved before states existed,
// or of a type with no onboarding, is stored as READY rather than refused for its missing state
func TestMerchantAccount_SaveFinishesARecordWithNoState(t *testing.T) {

	service, _, session := newStripeConnectTestService(t)

	merchantAccount := model.NewMerchantAccount()
	merchantAccount.UserID = primitive.NewObjectID()
	merchantAccount.Type = model.ConnectionProviderStripeConnect
	require.NoError(t, service.Save(session, &merchantAccount, "Saved with no state"))

	stored := loadOnlyMerchantAccount(t, service, session, merchantAccount.UserID)
	require.Equal(t, model.MerchantAccountStateReady, stored.StateID.Value())
}

// TestMerchantAccount_QueryConnectedByUser confirms that an unfinished account is left out of the accounts
// that products are read from, while one saved before states existed is kept
func TestMerchantAccount_QueryConnectedByUser(t *testing.T) {

	service, database, session := newStripeConnectTestService(t)
	userID := primitive.NewObjectID()

	insert := func(stateID string) primitive.ObjectID {
		merchantAccountID := primitive.NewObjectID()
		record := bson.M{"_id": merchantAccountID, "userId": userID, "type": model.ConnectionProviderStripeConnect, "deleteDate": 0}
		if stateID != "" {
			record["stateId"] = stateID
		}
		_, err := database.Collection("MerchantAccount").InsertOne(context.Background(), record)
		require.NoError(t, err)
		return merchantAccountID
	}

	legacy := insert("")
	ready := insert(model.MerchantAccountStateReady)
	insert(model.MerchantAccountStatePending)

	result, err := service.QueryConnectedByUser(session, userID)
	require.NoError(t, err)

	ids := make([]string, 0, len(result))
	for _, merchantAccount := range result {
		ids = append(ids, merchantAccount.MerchantAccountID.Hex())
	}

	require.ElementsMatch(t, []string{legacy.Hex(), ready.Hex()}, ids, "got "+strings.Join(ids, ", "))
}

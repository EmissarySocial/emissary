package service

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

/******************************************
 * subStore — an in-memory data.Collection that matches PushSubscriptions on the
 * fields Upsert queries: endpoint, userId, deleteDate.
 *
 * Hand-built for the same reason as collectionItem_test.go: benpate/data-mock matches on the raw
 * bson tag string, and PushSubscription.UserAgent carries `,omitempty`.
 *
 * NOTE: a fake cannot enforce a real unique index, so these tests pin the SERVICE's decisions --
 * the ownership rule, and its reaction to a duplicate-key error -- not the index itself.  The index
 * lives in queries/sync/pushSubscription.go and needs a live database to exercise.
 ******************************************/

// subStore is an in-memory data.Collection of PushSubscriptions, used by the tests in this file
type subStore struct {
	records []*model.PushSubscription

	// duplicateKeyOnce simulates losing a creation race: the next insert fails with a duplicate-key
	// error, exactly as the unique endpoint index would report it.
	duplicateKeyOnce bool
}

// Context implements the interface, returning a background context
func (c *subStore) Context() context.Context { return context.Background() }

// Count implements the data.Collection interface. Unused by these tests.
func (c *subStore) Count(criteria exp.Expression, _ ...option.Option) (int64, error) {
	var count int64
	for _, record := range c.records {
		if matchesSub(criteria, record) {
			count = count + 1
		}
	}
	return count, nil
}

// Query implements the data.Collection interface. Unused by these tests.
func (c *subStore) Query(any, exp.Expression, ...option.Option) error {
	return derp.NotFound("test", "unused")
}

// Iterator implements the data.Collection interface. Unused by these tests.
func (c *subStore) Iterator(exp.Expression, ...option.Option) (data.Iterator, error) {
	return nil, derp.NotFound("test", "unused")
}

// Load implements the data.Collection interface, backed by this stub's in-memory records
func (c *subStore) Load(criteria exp.Expression, target data.Object, _ ...option.Option) error {

	for _, record := range c.records {
		if matchesSub(criteria, record) {
			sub, ok := target.(*model.PushSubscription)
			if !ok {
				return derp.Internal("test", "unexpected target type")
			}
			*sub = *record
			return nil
		}
	}

	return derp.NotFound("test", "not found")
}

// Save implements the data.Collection interface, backed by this stub's in-memory records
func (c *subStore) Save(object data.Object, _ string) error {

	sub, ok := object.(*model.PushSubscription)

	if !ok {
		return derp.Internal("test", "unexpected object type")
	}

	// Update in place when this record already exists.
	for index, record := range c.records {
		if record.PushSubscriptionID == sub.PushSubscriptionID {
			saved := *sub
			c.records[index] = &saved
			return nil
		}
	}

	// Otherwise INSERT. The unique endpoint index rejects a second live row for the same endpoint.
	if c.duplicateKeyOnce {
		c.duplicateKeyOnce = false
		return duplicateKeyError()
	}

	saved := *sub
	saved.CreateDate = 1 // mark as persisted (IsNew keys off CreateDate)
	c.records = append(c.records, &saved)
	return nil
}

// Delete implements the data.Collection interface. Unused by these tests.
func (c *subStore) Delete(data.Object, string) error { return nil }

// HardDelete implements the data.Collection interface. Unused by these tests.
func (c *subStore) HardDelete(criteria exp.Expression) error {
	remaining := make([]*model.PushSubscription, 0, len(c.records))
	for _, record := range c.records {
		if !matchesSub(criteria, record) {
			remaining = append(remaining, record)
		}
	}
	c.records = remaining
	return nil
}

// matchesSub reports whether a record satisfies an equality criteria on endpoint/userId/oauthUserTokenId/_id,
// or a not-equal criteria on endpoint.
func matchesSub(criteria exp.Expression, record *model.PushSubscription) bool {

	// Any unsupported field or operator conservatively counts as "no match".
	return criteria.Match(func(predicate exp.Predicate) bool {

		if (predicate.Operator == exp.OperatorNotEqual) && (predicate.Field == "endpoint") {
			value, ok := predicate.Value.(string)
			return ok && record.Endpoint != value
		}

		if predicate.Operator != exp.OperatorEqual {
			return false
		}

		switch predicate.Field {

		case "oauthUserTokenId":
			value, ok := predicate.Value.(primitive.ObjectID)
			return ok && record.OAuthUserTokenID == value

		case "endpoint":
			value, ok := predicate.Value.(string)
			return ok && record.Endpoint == value

		case "userId":
			value, ok := predicate.Value.(primitive.ObjectID)
			return ok && record.UserID == value

		case "_id":
			value, ok := predicate.Value.(primitive.ObjectID)
			return ok && record.PushSubscriptionID == value

		case "deleteDate":
			// Nothing is ever soft-deleted (PushSubscriptions are hard-deleted), so the
			// notDeleted() guard that every read carries always holds.
			return true
		}

		return false
	})
}

// subSession is a data.Session that hands out a single subStore
type subSession struct {
	collection *subStore
}

// Collection implements the data.Session interface, returning this stub's single collection
func (s subSession) Collection(string) data.Collection { return s.collection }

// Context implements the interface, returning a background context
func (s subSession) Context() context.Context { return context.Background() }

// Close implements the interface. The stub holds no resources to release.
func (s subSession) Close() {}

// newSubService returns a PushSubscription service backed by the provided store
func newSubService(store *subStore) (*PushSubscription, subSession) {
	service := NewPushSubscription()
	return &service, subSession{collection: store}
}

// seed puts a live subscription for `userID` at `endpoint` directly into the store.
func (c *subStore) seed(userID primitive.ObjectID, endpoint string) *model.PushSubscription {
	sub := model.NewPushSubscription()
	sub.UserID = userID
	sub.Endpoint = endpoint
	sub.P256DH = "seed-p256dh"
	sub.Auth = "seed-auth"
	sub.CreateDate = 1
	c.records = append(c.records, &sub)
	return &sub
}

/******************************************
 * Upsert: the ownership rule
 ******************************************/

// TestPushSubscription_Upsert_RefusesAnotherUsersEndpoint pins the reported vulnerability
//
// The endpoint is globally unique, so an unchecked upsert TRANSFERS the single row and the victim
// silently loses push delivery.
func TestPushSubscription_Upsert_RefusesAnotherUsersEndpoint(t *testing.T) {

	store := &subStore{}
	service, session := newSubService(store)

	victim := primitive.NewObjectID()
	attacker := primitive.NewObjectID()
	const endpoint = "https://push.example.test/victim-endpoint"

	store.seed(victim, endpoint)

	err := service.Upsert(session, attacker, endpoint, "attacker-p256dh", "attacker-auth", "attacker-agent", model.PushSubscriptionFormatWeb, primitive.NilObjectID)

	require.NotNil(t, err, "claiming another User's endpoint must be refused")
	require.Equal(t, http.StatusConflict, derp.ErrorCode(err), "must be Conflict: the browser re-registers on Conflict, but must leave a Forbidden endpoint alone")

	// The victim's row must be untouched: same owner, same keys.
	require.Len(t, store.records, 1)
	require.Equal(t, victim, store.records[0].UserID, "the victim must still own this subscription")
	require.Equal(t, "seed-p256dh", store.records[0].P256DH, "the attacker's keys must not have been written")

	// The handler wraps this error and errorHandler uses derp.ErrorCode as the literal HTTP status,
	// so a 409 lost in the wrap would show the browser a 500 and never fire its recovery path.
	wrapped := derp.Wrap(err, "handler.PostPushSubscription", "Saving push subscription")
	require.Equal(t, http.StatusConflict, derp.ErrorCode(wrapped), "the 409 must survive derp.Wrap")
}

// TestPushSubscription_Upsert_InsertsNewEndpoint confirms the guard does not block the normal case
func TestPushSubscription_Upsert_InsertsNewEndpoint(t *testing.T) {

	store := &subStore{}
	service, session := newSubService(store)

	userID := primitive.NewObjectID()

	require.Nil(t, service.Upsert(session, userID, "https://push.example.test/new", "p", "a", "agent", model.PushSubscriptionFormatWeb, primitive.NilObjectID))

	require.Len(t, store.records, 1)
	require.Equal(t, userID, store.records[0].UserID)
}

// TestPushSubscription_Upsert_SameUserRefreshesKeys confirms a User re-registering their OWN
// endpoint still updates in place
//
// This is the ordinary path -- a browser re-subscribing rotates its keys -- so the ownership guard
// must not catch it.
func TestPushSubscription_Upsert_SameUserRefreshesKeys(t *testing.T) {

	store := &subStore{}
	service, session := newSubService(store)

	userID := primitive.NewObjectID()
	const endpoint = "https://push.example.test/mine"

	seeded := store.seed(userID, endpoint)

	require.Nil(t, service.Upsert(session, userID, endpoint, "fresh-p256dh", "fresh-auth", "fresh-agent", model.PushSubscriptionFormatWeb, primitive.NilObjectID))

	require.Len(t, store.records, 1, "must update in place, not insert a second row")
	require.Equal(t, seeded.PushSubscriptionID, store.records[0].PushSubscriptionID)
	require.Equal(t, "fresh-p256dh", store.records[0].P256DH)
	require.Equal(t, "fresh-auth", store.records[0].Auth)
}

/******************************************
 * Upsert: losing a creation race
 ******************************************/

// TestPushSubscription_Upsert_RaceWithSameUserFolds confirms the SAME User losing a creation race
// folds onto the winner's record instead of erroring
func TestPushSubscription_Upsert_RaceWithSameUserFolds(t *testing.T) {

	store := &subStore{}
	service, session := newSubService(store)

	userID := primitive.NewObjectID()
	const endpoint = "https://push.example.test/raced"

	// The winner's row lands between our Load and our Save, so the insert hits the unique index.
	winner := store.seed(userID, endpoint)
	store.duplicateKeyOnce = true

	require.Nil(t, service.Upsert(session, userID, endpoint, "fresh-p256dh", "fresh-auth", "agent", model.PushSubscriptionFormatWeb, primitive.NilObjectID))

	require.Len(t, store.records, 1)
	require.Equal(t, winner.PushSubscriptionID, store.records[0].PushSubscriptionID)
	require.Equal(t, "fresh-p256dh", store.records[0].P256DH)
}

// TestPushSubscription_Upsert_RaceWithOtherUserConflicts is the security half of the race
//
// Losing to a DIFFERENT User must re-apply the ownership rule.  A blind retry would hand the loser
// the winner's subscription -- the very transfer the guard exists to stop.
func TestPushSubscription_Upsert_RaceWithOtherUserConflicts(t *testing.T) {

	store := &subStore{}
	service, session := newSubService(store)

	victim := primitive.NewObjectID()
	attacker := primitive.NewObjectID()
	const endpoint = "https://push.example.test/raced"

	// Nothing exists when the attacker's Upsert Loads; the victim's row lands before its Save.
	store.duplicateKeyOnce = true
	seeded := store.seed(victim, endpoint)

	err := service.Upsert(session, attacker, endpoint, "attacker-p256dh", "attacker-auth", "agent", model.PushSubscriptionFormatWeb, primitive.NilObjectID)

	require.NotNil(t, err)
	require.Equal(t, http.StatusConflict, derp.ErrorCode(err))

	require.Len(t, store.records, 1)
	require.Equal(t, victim, store.records[0].UserID, "the race winner must keep their subscription")
	require.Equal(t, seeded.PushSubscriptionID, store.records[0].PushSubscriptionID)
	require.Equal(t, "seed-p256dh", store.records[0].P256DH)
}

/******************************************
 * Mastodon subscriptions: one per OAuth grant
 ******************************************/

// TestPushSubscription_DeleteByOAuthUserToken_LeavesOtherApps confirms one app unsubscribing
// leaves the User's other apps and browsers subscribed
func TestPushSubscription_DeleteByOAuthUserToken_LeavesOtherApps(t *testing.T) {

	store := &subStore{}
	service, session := newSubService(store)

	userID := primitive.NewObjectID()
	iceCubes := primitive.NewObjectID()
	officialApp := primitive.NewObjectID()

	require.Nil(t, service.ReplaceForOAuthUserToken(session, userID, iceCubes, "https://relay.example.test/ice", "p", "a"))
	require.Nil(t, service.ReplaceForOAuthUserToken(session, userID, officialApp, "https://relay.example.test/official", "p", "a"))
	require.Nil(t, service.Upsert(session, userID, "https://push.example.test/browser", "p", "a", "agent", model.PushSubscriptionFormatWeb, primitive.NilObjectID))
	require.Len(t, store.records, 3)

	require.Nil(t, service.DeleteByOAuthUserToken(session, userID, officialApp, "test"))

	require.Len(t, store.records, 2)
	require.Equal(t, "https://relay.example.test/ice", store.records[0].Endpoint)
	require.Equal(t, "https://push.example.test/browser", store.records[1].Endpoint)
}

// TestPushSubscription_ReplaceForOAuthUserToken_ReplacesOldEndpoint confirms a grant that subscribes
// again with a new endpoint keeps only the new one, as in Mastodon
func TestPushSubscription_ReplaceForOAuthUserToken_ReplacesOldEndpoint(t *testing.T) {

	store := &subStore{}
	service, session := newSubService(store)

	userID := primitive.NewObjectID()
	grantID := primitive.NewObjectID()

	require.Nil(t, service.ReplaceForOAuthUserToken(session, userID, grantID, "https://relay.example.test/old", "p", "a"))
	require.Nil(t, service.ReplaceForOAuthUserToken(session, userID, grantID, "https://relay.example.test/new", "p2", "a2"))

	require.Len(t, store.records, 1)
	require.Equal(t, "https://relay.example.test/new", store.records[0].Endpoint)
	require.Equal(t, grantID, store.records[0].OAuthUserTokenID)
	require.True(t, store.records[0].IsMobile())

	sub := model.NewPushSubscription()
	require.Nil(t, service.LoadByOAuthUserToken(session, userID, grantID, &sub))
	require.Equal(t, "https://relay.example.test/new", sub.Endpoint)
}

// TestPushSubscription_ReplaceForOAuthUserToken_AdoptsEndpointFromOldGrant confirms an app that
// signs in again (a new grant) takes over its device's endpoint instead of conflicting with itself
func TestPushSubscription_ReplaceForOAuthUserToken_AdoptsEndpointFromOldGrant(t *testing.T) {

	store := &subStore{}
	service, session := newSubService(store)

	userID := primitive.NewObjectID()
	oldGrant := primitive.NewObjectID()
	newGrant := primitive.NewObjectID()
	const endpoint = "https://relay.example.test/device"

	require.Nil(t, service.ReplaceForOAuthUserToken(session, userID, oldGrant, endpoint, "p", "a"))
	require.Nil(t, service.ReplaceForOAuthUserToken(session, userID, newGrant, endpoint, "p2", "a2"))

	require.Len(t, store.records, 1)
	require.Equal(t, newGrant, store.records[0].OAuthUserTokenID)
}

// TestPushSubscription_GrantScoping_RefusesEmptyGrant confirms an empty grant is refused rather
// than matching every browser subscription the User has
func TestPushSubscription_GrantScoping_RefusesEmptyGrant(t *testing.T) {

	store := &subStore{}
	service, session := newSubService(store)

	userID := primitive.NewObjectID()
	require.Nil(t, service.Upsert(session, userID, "https://push.example.test/browser", "p", "a", "agent", model.PushSubscriptionFormatWeb, primitive.NilObjectID))

	require.NotNil(t, service.DeleteByOAuthUserToken(session, userID, primitive.NilObjectID, "test"))
	require.NotNil(t, service.ReplaceForOAuthUserToken(session, userID, primitive.NilObjectID, "https://relay.example.test/x", "p", "a"))

	sub := model.NewPushSubscription()
	require.NotNil(t, service.LoadByOAuthUserToken(session, userID, primitive.NilObjectID, &sub))

	require.Len(t, store.records, 1, "the browser subscription must be untouched")
}

/******************************************
 * Against a real MongoDB
 *
 * The tests above run on a fake whose "race" seeds
 * the winner before Upsert loads, so they never
 * reach upsertOntoRaceWinner.  These lose the race
 * for real: the first load misses the winner, and
 * the first save answers with a duplicate key.
 ******************************************/

// svcaSaveSub stores a PushSubscription for a User straight into the collection
func svcaSaveSub(t *testing.T, session data.Session, userID primitive.ObjectID, endpoint string, grantID primitive.ObjectID) model.PushSubscription {

	t.Helper()

	sub := model.NewPushSubscription()
	sub.UserID = userID
	sub.Endpoint = endpoint
	sub.P256DH = "stored-p256dh"
	sub.Auth = "stored-auth"
	sub.OAuthUserTokenID = grantID
	require.NoError(t, session.Collection("PushSubscription").Save(&sub, "test setup"))

	return sub
}

// svcaSubEndpoints returns the endpoint of each PushSubscription, in the order given
func svcaSubEndpoints(subs []model.PushSubscription) []string {

	result := make([]string, 0, len(subs))

	for _, sub := range subs {
		result = append(result, sub.Endpoint)
	}

	return result
}

// TestPushSubscription_Lifecycle verifies that the lifecycle methods do nothing
func TestPushSubscription_Lifecycle(t *testing.T) {

	service := NewPushSubscription()
	service.Refresh(nil)
	service.Close()

	require.Equal(t, PushSubscription{}, service)
}

// TestPushSubscription_Mongo_Queries runs every read and delete against a real MongoDB
func TestPushSubscription_Mongo_Queries(t *testing.T) {

	session := svcaMongo(t)
	service := NewPushSubscription()

	alice := primitive.NewObjectID()
	bob := primitive.NewObjectID()
	grant := primitive.NewObjectID()

	const browser = "https://push.example.test/alice-browser"
	const phone = "https://push.example.test/alice-phone"
	const other = "https://push.example.test/bob"

	// Upsert stores every field it is given
	require.NoError(t, service.Upsert(session, alice, browser, "p256dh", "auth", "agent/1.0", model.PushSubscriptionFormatWeb, primitive.NilObjectID))
	require.NoError(t, service.ReplaceForOAuthUserToken(session, alice, grant, phone, "phone-p256dh", "phone-auth"))
	require.NoError(t, service.Upsert(session, bob, other, "p256dh", "auth", "", "", primitive.NilObjectID))

	loaded := model.NewPushSubscription()
	require.NoError(t, service.LoadByEndpoint(session, browser, &loaded))
	require.Equal(t, alice, loaded.UserID)
	require.Equal(t, "p256dh", loaded.P256DH)
	require.Equal(t, "auth", loaded.Auth)
	require.Equal(t, "agent/1.0", loaded.UserAgent)
	require.Equal(t, model.PushSubscriptionFormatWeb, loaded.Format)
	require.True(t, loaded.OAuthUserTokenID.IsZero())

	// A grant's subscription is mobile, and has no user agent
	byGrant := model.NewPushSubscription()
	require.NoError(t, service.LoadByOAuthUserToken(session, alice, grant, &byGrant))
	require.Equal(t, phone, byGrant.Endpoint)
	require.Equal(t, model.PushSubscriptionFormatMobile, byGrant.Format)
	require.Empty(t, byGrant.UserAgent)

	// Another User cannot load it through the same grant
	err := service.LoadByOAuthUserToken(session, bob, grant, &byGrant)
	require.True(t, derp.IsNotFound(err))

	// Count, Query, List and Range agree
	count, err := service.Count(session, exp.Equal("userId", alice))
	require.NoError(t, err)
	require.Equal(t, int64(2), count)

	queried, err := service.Query(session, exp.Equal("userId", alice), option.SortAsc("endpoint"))
	require.NoError(t, err)
	require.Equal(t, []string{browser, phone}, svcaSubEndpoints(queried))

	iterator, err := service.List(session, exp.All())
	require.NoError(t, err)
	require.Equal(t, 3, iterator.Count())
	require.NoError(t, iterator.Close())

	ranged, err := service.Range(session, exp.Equal("userId", bob))
	require.NoError(t, err)
	require.Equal(t, []string{other}, svcaSubEndpoints(slices.Collect(ranged)))

	mine, err := service.RangeByUserID(session, alice)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{browser, phone}, svcaSubEndpoints(slices.Collect(mine)))

	// A range that stops early yields only what was asked for
	early, err := service.RangeByUserID(session, alice)
	require.NoError(t, err)
	seen := 0
	for range early {
		seen++
		break
	}
	require.Equal(t, 1, seen)

	// Replacing a grant's endpoint removes its old one, and leaves the browser
	const newPhone = "https://push.example.test/alice-new-phone"
	require.NoError(t, service.ReplaceForOAuthUserToken(session, alice, grant, newPhone, "p", "a"))
	err = service.LoadByEndpoint(session, phone, &loaded)
	require.True(t, derp.IsNotFound(err))
	require.NoError(t, service.LoadByEndpoint(session, browser, &loaded))

	// DeleteByOAuthUserToken removes only the grant's subscription
	require.NoError(t, service.DeleteByOAuthUserToken(session, alice, grant, "test"))
	err = service.LoadByEndpoint(session, newPhone, &loaded)
	require.True(t, derp.IsNotFound(err))

	// Delete removes one record for good
	require.NoError(t, service.LoadByEndpoint(session, browser, &loaded))
	require.NoError(t, service.Delete(session, &loaded, "test"))
	raw, err := session.Collection("PushSubscription").Count(exp.Equal("_id", loaded.PushSubscriptionID))
	require.NoError(t, err)
	require.Zero(t, raw, "the delete is physical")

	// DeleteByEndpoint is idempotent
	require.NoError(t, service.DeleteByEndpoint(session, other, "gone"))
	require.NoError(t, service.DeleteByEndpoint(session, other, "gone"))
	require.NoError(t, service.DeleteByEndpoint(session, "", "gone"))

	// DeleteByUserID removes all of one User's subscriptions
	svcaSaveSub(t, session, alice, "https://push.example.test/a1", primitive.NilObjectID)
	svcaSaveSub(t, session, alice, "https://push.example.test/a2", primitive.NilObjectID)
	keep := svcaSaveSub(t, session, bob, "https://push.example.test/b1", primitive.NilObjectID)
	require.NoError(t, service.DeleteByUserID(session, alice, "account closed"))

	remaining, err := service.Query(session, exp.All())
	require.NoError(t, err)
	require.Equal(t, []string{keep.Endpoint}, svcaSubEndpoints(remaining))
}

// TestPushSubscription_Mongo_OwnershipRule verifies against a real MongoDB that an endpoint never changes owner
func TestPushSubscription_Mongo_OwnershipRule(t *testing.T) {

	session := svcaMongo(t)
	service := NewPushSubscription()

	victim := primitive.NewObjectID()
	attacker := primitive.NewObjectID()
	const endpoint = "https://push.example.test/victim"

	stored := svcaSaveSub(t, session, victim, endpoint, primitive.NilObjectID)

	err := service.Upsert(session, attacker, endpoint, "attacker", "attacker", "", model.PushSubscriptionFormatWeb, primitive.NilObjectID)
	require.Equal(t, http.StatusConflict, derp.ErrorCode(err))
	require.Equal(t, "service.PushSubscription.Upsert", derp.Location(err))

	// The mobile path wraps the same refusal
	err = service.ReplaceForOAuthUserToken(session, attacker, primitive.NewObjectID(), endpoint, "attacker", "attacker")
	require.Error(t, err)
	require.True(t, derp.IsConflict(err))

	loaded := model.NewPushSubscription()
	require.NoError(t, service.LoadByEndpoint(session, endpoint, &loaded))
	require.Equal(t, victim, loaded.UserID)
	require.Equal(t, stored.PushSubscriptionID, loaded.PushSubscriptionID)
	require.Equal(t, "stored-p256dh", loaded.P256DH)

	// The owner refreshes the same record in place
	require.NoError(t, service.Upsert(session, victim, endpoint, "fresh", "fresh", "agent", model.PushSubscriptionFormatWeb, primitive.NilObjectID))
	require.NoError(t, service.LoadByEndpoint(session, endpoint, &loaded))
	require.Equal(t, stored.PushSubscriptionID, loaded.PushSubscriptionID)
	require.Equal(t, "fresh", loaded.P256DH)
}

// TestPushSubscription_Upsert_LostRace verifies what Upsert does when another server inserts the endpoint first
func TestPushSubscription_Upsert_LostRace(t *testing.T) {

	service := NewPushSubscription()
	const endpoint = "https://push.example.test/raced"

	// lostRace returns a session in which the first load misses the winner, and the first save is refused as a duplicate
	lostRace := func(t *testing.T, winner primitive.ObjectID) (svcaSession, model.PushSubscription) {
		t.Helper()
		session := svcaMongo(t)
		stored := svcaSaveSub(t, session, winner, endpoint, primitive.NilObjectID)
		session.failWith("PushSubscription.Load", derp.NotFound("test", "Not inserted yet"), 0, 1)
		session.failWith("PushSubscription.Save", duplicateKeyError(), 0, 1)
		return session, stored
	}

	t.Run("the same User folds onto the winner's record", func(t *testing.T) {

		userID := primitive.NewObjectID()
		session, winner := lostRace(t, userID)

		require.NoError(t, service.Upsert(session, userID, endpoint, "fresh-p256dh", "fresh-auth", "agent", model.PushSubscriptionFormatWeb, primitive.NilObjectID))

		all, err := service.Query(session, exp.All())
		require.NoError(t, err)
		require.Len(t, all, 1)
		require.Equal(t, winner.PushSubscriptionID, all[0].PushSubscriptionID)
		require.Equal(t, "fresh-p256dh", all[0].P256DH)
		require.Equal(t, "fresh-auth", all[0].Auth)
		require.Equal(t, winner.CreateDate, all[0].CreateDate, "the winner's journal is kept")
	})

	t.Run("a different User is refused, and the winner keeps the endpoint", func(t *testing.T) {

		victim := primitive.NewObjectID()
		session, winner := lostRace(t, victim)

		err := service.Upsert(session, primitive.NewObjectID(), endpoint, "attacker", "attacker", "agent", model.PushSubscriptionFormatWeb, primitive.NilObjectID)
		require.Equal(t, http.StatusConflict, derp.ErrorCode(err))
		require.Equal(t, "service.PushSubscription.upsertOntoRaceWinner", derp.Location(err))

		all, err := service.Query(session, exp.All())
		require.NoError(t, err)
		require.Len(t, all, 1)
		require.Equal(t, victim, all[0].UserID)
		require.Equal(t, winner.PushSubscriptionID, all[0].PushSubscriptionID)
		require.Equal(t, "stored-p256dh", all[0].P256DH)
	})

	t.Run("a winner that cannot be loaded is an error", func(t *testing.T) {

		userID := primitive.NewObjectID()
		session, _ := lostRace(t, userID)
		session.failWith("PushSubscription.Load", derp.NotFound("test", "Still not there"), 0, 0)

		err := service.Upsert(session, userID, endpoint, "p", "a", "", model.PushSubscriptionFormatWeb, primitive.NilObjectID)
		require.Error(t, err)
		require.Equal(t, "service.PushSubscription.upsertOntoRaceWinner", derp.Location(err))
		require.Equal(t, "Re-loading PushSubscription after duplicate-key conflict", derp.Message(err))
	})

	t.Run("a second failed save is an error", func(t *testing.T) {

		userID := primitive.NewObjectID()
		session, _ := lostRace(t, userID)
		session.failWith("PushSubscription.Save", duplicateKeyError(), 0, 0)

		err := service.Upsert(session, userID, endpoint, "p", "a", "", model.PushSubscriptionFormatWeb, primitive.NilObjectID)
		require.Error(t, err)
		require.Equal(t, "service.PushSubscription.upsertOntoRaceWinner", derp.Location(err))
		require.Equal(t, "Saving PushSubscription after duplicate-key conflict", derp.Message(err))
	})
}

// TestPushSubscription_Save_Validation verifies that Save and Upsert refuse a record that the schema refuses
func TestPushSubscription_Save_Validation(t *testing.T) {

	session := svcaMemory(t)
	service := NewPushSubscription()
	userID := primitive.NewObjectID()

	// checkErr defines one Upsert that the schema refuses
	checkErr := func(name string, endpoint string, p256dh string, auth string, userAgent string, format string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			err := service.Upsert(session, userID, endpoint, p256dh, auth, userAgent, format, primitive.NilObjectID)
			require.Error(t, err)
			require.Equal(t, "service.PushSubscription.Upsert", derp.Location(err))
			require.False(t, derp.IsConflict(err))
		})
	}

	const endpoint = "https://push.example.test/x"

	checkErr("an empty endpoint is refused", "", "p", "a", "", model.PushSubscriptionFormatWeb)
	checkErr("an endpoint over 2048 characters is refused", endpoint+strings.Repeat("x", 2048), "p", "a", "", model.PushSubscriptionFormatWeb)
	checkErr("an empty key is refused", endpoint, "", "a", "", model.PushSubscriptionFormatWeb)
	checkErr("a key over 256 characters is refused", endpoint, strings.Repeat("p", 257), "a", "", model.PushSubscriptionFormatWeb)
	checkErr("an empty auth secret is refused", endpoint, "p", "", "", model.PushSubscriptionFormatWeb)
	checkErr("an unknown format is refused", endpoint, "p", "a", "", "CARRIER-PIGEON")
	checkErr("a user agent over 512 characters is refused", endpoint, "p", "a", strings.Repeat("u", 513), model.PushSubscriptionFormatWeb)

	// Save itself names the same refusal
	sub := model.NewPushSubscription()
	err := service.Save(session, &sub, "test")
	require.Error(t, err)
	require.Equal(t, "service.PushSubscription.Save", derp.Location(err))
}

// TestPushSubscription_DatabaseErrors verifies that each database failure is wrapped and returned
func TestPushSubscription_DatabaseErrors(t *testing.T) {

	service := NewPushSubscription()
	userID := primitive.NewObjectID()
	grantID := primitive.NewObjectID()
	const endpoint = "https://push.example.test/x"

	// checkErr defines one call that must report the failed method, from the named location
	checkErr := func(name string, fault string, wantLocation string, call func(session svcaSession) error) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			err := call(svcaMemory(t).fail(fault))
			svcaRequireFault(t, err)
			require.Equal(t, wantLocation, derp.Location(err))
		})
	}

	checkErr("Count returns a failed count", "PushSubscription.Count", "service.svcaSession", func(session svcaSession) error {
		_, err := service.Count(session, exp.All())
		return err
	})

	checkErr("Query returns a failed query", "PushSubscription.Query", "service.svcaSession", func(session svcaSession) error {
		result, err := service.Query(session, exp.All())
		require.Empty(t, result)
		return err
	})

	checkErr("Range wraps a failed iterator", "PushSubscription.Iterator", "service.PushSubscription.Range", func(session svcaSession) error {
		result, err := service.RangeByUserID(session, userID)
		require.Nil(t, result)
		return err
	})

	checkErr("Load wraps a failed load", "PushSubscription.Load", "service.PushSubscription.Load", func(session svcaSession) error {
		sub := model.NewPushSubscription()
		return service.LoadByEndpoint(session, endpoint, &sub)
	})

	checkErr("Upsert reports a failed lookup", "PushSubscription.Load", "service.PushSubscription.Upsert", func(session svcaSession) error {
		return service.Upsert(session, userID, endpoint, "p", "a", "", model.PushSubscriptionFormatWeb, primitive.NilObjectID)
	})

	checkErr("Upsert reports a failed save", "PushSubscription.Save", "service.PushSubscription.Upsert", func(session svcaSession) error {
		return service.Upsert(session, userID, endpoint, "p", "a", "", model.PushSubscriptionFormatWeb, primitive.NilObjectID)
	})

	checkErr("Delete wraps a failed delete", "PushSubscription.HardDelete", "service.PushSubscription.Delete", func(session svcaSession) error {
		sub := model.NewPushSubscription()
		return service.Delete(session, &sub, "test")
	})

	checkErr("DeleteByEndpoint wraps a failed delete", "PushSubscription.HardDelete", "service.PushSubscription.DeleteByEndpoint", func(session svcaSession) error {
		return service.DeleteByEndpoint(session, endpoint, "test")
	})

	checkErr("DeleteByUserID wraps a failed delete", "PushSubscription.HardDelete", "service.PushSubscription.DeleteByUserID", func(session svcaSession) error {
		return service.DeleteByUserID(session, userID, "test")
	})

	checkErr("DeleteByOAuthUserToken wraps a failed delete", "PushSubscription.HardDelete", "service.PushSubscription.DeleteByOAuthUserToken", func(session svcaSession) error {
		return service.DeleteByOAuthUserToken(session, userID, grantID, "test")
	})

	checkErr("ReplaceForOAuthUserToken wraps a failed delete", "PushSubscription.HardDelete", "service.PushSubscription.ReplaceForOAuthUserToken", func(session svcaSession) error {
		return service.ReplaceForOAuthUserToken(session, userID, grantID, endpoint, "p", "a")
	})

	t.Run("ReplaceForOAuthUserToken wraps a failed save", func(t *testing.T) {
		err := service.ReplaceForOAuthUserToken(svcaMongo(t).fail("PushSubscription.Save"), userID, grantID, endpoint, "p", "a")
		svcaRequireFault(t, err)
		require.Equal(t, "service.PushSubscription.ReplaceForOAuthUserToken", derp.Location(err))
	})
}

// TestErrEndpointConflict verifies that the refusal is a 409 that names the caller's location
func TestErrEndpointConflict(t *testing.T) {

	err := errEndpointConflict("service.Somewhere", "https://push.example.test/x")

	require.Equal(t, http.StatusConflict, derp.ErrorCode(err))
	require.Equal(t, "service.Somewhere", derp.Location(err))
	require.Equal(t, "This push endpoint is already registered to a different User", derp.Message(err))
	require.True(t, derp.IsConflict(err))
	require.False(t, derp.IsForbidden(err))
}

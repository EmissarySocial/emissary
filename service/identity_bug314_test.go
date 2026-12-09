package service

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

/******************************************
 * BUG-314: a guest link never changes an Identity it did not name
 ******************************************/

// userFakeCollection is an in-memory data.Collection that holds model.User records, matched on emailAddress alone
type userFakeCollection struct {
	records []model.User
}

// Context implements the data.Collection interface, returning a background context
func (c *userFakeCollection) Context() context.Context { return context.Background() }

// Count implements the data.Collection interface. Unused by these tests.
func (c *userFakeCollection) Count(exp.Expression, ...option.Option) (int64, error) {
	return 0, derp.Internal("test", "unused")
}

// Query implements the data.Collection interface. Unused by these tests.
func (c *userFakeCollection) Query(any, exp.Expression, ...option.Option) error {
	return derp.Internal("test", "unused")
}

// Iterator returns every User whose address matches, ignoring case as the real lookup does
func (c *userFakeCollection) Iterator(criteria exp.Expression, _ ...option.Option) (data.Iterator, error) {

	result := make([]model.User, 0)

	for _, record := range c.records {

		matched := criteria.Match(func(predicate exp.Predicate) bool {

			switch predicate.Field {

			case "emailAddress":
				value, ok := predicate.Value.(string)
				return ok && strings.EqualFold(record.EmailAddress, value)

			case "deleteDate":
				return record.DeleteDate == 0
			}

			return false
		})

		if matched {
			result = append(result, record)
		}
	}

	return &identityFakeIterator[model.User]{records: result}, nil
}

// Load implements the data.Collection interface. Unused by these tests.
func (c *userFakeCollection) Load(exp.Expression, data.Object, ...option.Option) error {
	return derp.Internal("test", "unused")
}

// Save implements the data.Collection interface. Unused by these tests.
func (c *userFakeCollection) Save(data.Object, string) error {
	return derp.Internal("test", "unused")
}

// Delete implements the data.Collection interface. Unused by these tests.
func (c *userFakeCollection) Delete(data.Object, string) error {
	return derp.Internal("test", "unused")
}

// HardDelete implements the data.Collection interface. Unused by these tests.
func (c *userFakeCollection) HardDelete(exp.Expression) error {
	return derp.Internal("test", "unused")
}

// newGuest stores a guest Identity holding the provided values
func newGuest(session identityFakeSession, name string, emailAddress string, actor string) model.Identity {

	guest := model.NewIdentity()
	guest.Name = name
	guest.EmailAddress = emailAddress
	guest.ActivityPubActor = actor

	if actor != "" {
		guest.WebfingerUsername = "@" + strings.ToLower(name) + "@good.example"
	}

	session.identities.records = append(session.identities.records, guest)
	return guest
}

// newPrivilege stores a Privilege for a circle, keyed on one identifier and bound to an Identity
func newPrivilege(session identityFakeSession, identifierType string, identifierValue string, identityID primitive.ObjectID) model.Privilege {

	privilege := model.NewPrivilege()
	privilege.IdentifierType = identifierType
	privilege.IdentifierValue = identifierValue
	privilege.IdentityID = identityID
	privilege.CircleID = primitive.NewObjectID()

	session.privileges.records = append(session.privileges.records, privilege)
	return privilege
}

// findPrivilege returns the stored copy of a Privilege by its ID
func findPrivilege(t *testing.T, session identityFakeSession, privilegeID primitive.ObjectID) model.Privilege {

	t.Helper()

	for _, record := range session.privileges.records {
		if record.PrivilegeID == privilegeID {
			return record
		}
	}

	require.FailNow(t, "privilege not found", privilegeID.Hex())
	return model.Privilege{}
}

// TestSave_StoresCurrentPrivilegeIDs pins BUG-314 §7b: the stored PrivilegeIDs are computed before the
// write, so a new Identity's stored list already holds the Privileges keyed on its address
func TestSave_StoresCurrentPrivilegeIDs(t *testing.T) {

	service, session := newIdentityTestService(bobLoader())
	privilege := newPrivilege(session, model.IdentifierTypeEmail, "carol@example.com", primitive.NilObjectID)

	identity := model.NewIdentity()
	identity.EmailAddress = "carol@example.com"

	require.NoError(t, service.Save(session, &identity, "test"))

	stored := session.identities.find(t, identity.IdentityID)
	require.True(t, stored.PrivilegeIDs.Contains(privilege.CircleID), "the stored list must not lag a save behind")
}

// TestFillIdentifier_MergesFromAnotherGuest pins D2: an address held by another guest moves, with
// its Privileges, to the Identity that proved it, and both stored lists are current afterwards
func TestFillIdentifier_MergesFromAnotherGuest(t *testing.T) {

	service, session := newIdentityTestService(bobLoader())

	requester := newGuest(session, "Bob", "", "https://good.example/@bob")
	other := newGuest(session, "Carol", "carol@example.com", "https://good.example/@carol")

	emailPrivilege := newPrivilege(session, model.IdentifierTypeEmail, "carol@example.com", other.IdentityID)
	actorPrivilege := newPrivilege(session, model.IdentifierTypeActivityPub, "https://good.example/@carol", other.IdentityID)
	require.NoError(t, service.RefreshPrivileges(session, other.IdentityID))

	require.NoError(t, service.FillIdentifier(session, &requester, model.IdentifierTypeEmail, "carol@example.com"))

	storedRequester := session.identities.find(t, requester.IdentityID)
	require.Equal(t, "carol@example.com", storedRequester.EmailAddress)
	require.True(t, storedRequester.PrivilegeIDs.Contains(emailPrivilege.CircleID))
	require.False(t, storedRequester.PrivilegeIDs.Contains(actorPrivilege.CircleID), "a merge moves nothing keyed on the other identifier")

	storedOther := session.identities.find(t, other.IdentityID)
	require.Empty(t, storedOther.EmailAddress)
	require.Equal(t, "https://good.example/@carol", storedOther.ActivityPubActor)
	require.False(t, storedOther.PrivilegeIDs.Contains(emailPrivilege.CircleID), "the source's stored list must not still grant the moved Privilege")
	require.True(t, storedOther.PrivilegeIDs.Contains(actorPrivilege.CircleID))

	require.Equal(t, requester.IdentityID, findPrivilege(t, session, emailPrivilege.PrivilegeID).IdentityID)
	require.Equal(t, other.IdentityID, findPrivilege(t, session, actorPrivilege.PrivilegeID).IdentityID)
}

// TestFillIdentifier_MergeDeletesAnEmptiedGuest pins that a guest left with no identifier is deleted
func TestFillIdentifier_MergeDeletesAnEmptiedGuest(t *testing.T) {

	service, session := newIdentityTestService(bobLoader())

	requester := newGuest(session, "Bob", "", "https://good.example/@bob")
	other := newGuest(session, "Carol", "carol@example.com", "")

	require.NoError(t, service.FillIdentifier(session, &requester, model.IdentifierTypeEmail, "carol@example.com"))
	require.NotZero(t, session.identities.find(t, other.IdentityID).DeleteDate)
}

// TestFillIdentifier_Controls pins each refusal in BUG-314 §7, and that nothing is written when one fires
func TestFillIdentifier_Controls(t *testing.T) {

	type fixture struct {
		service  *Identity
		session  identityFakeSession
		identity model.Identity
	}

	newFixture := func(emailAddress string, actor string) fixture {
		service, session := newIdentityTestService(bobLoader())
		identity := newGuest(session, "Bob", emailAddress, actor)
		return fixture{service: service, session: session, identity: identity}
	}

	t.Run("an owned Identity refuses every add", func(t *testing.T) {
		f := newFixture("", "https://good.example/@bob")
		f.identity.UserID = primitive.NewObjectID()
		err := f.service.FillIdentifier(f.session, &f.identity, model.IdentifierTypeEmail, "bob@example.com")
		require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))
	})

	t.Run("a filled slot is never replaced", func(t *testing.T) {
		f := newFixture("bob@example.com", "")
		err := f.service.FillIdentifier(f.session, &f.identity, model.IdentifierTypeEmail, "attacker@evil.example")
		require.Equal(t, http.StatusConflict, derp.ErrorCode(err))
		require.Equal(t, "bob@example.com", f.session.identities.find(t, f.identity.IdentityID).EmailAddress)
	})

	t.Run("the same value again changes nothing", func(t *testing.T) {
		f := newFixture("bob@example.com", "")
		require.NoError(t, f.service.FillIdentifier(f.session, &f.identity, model.IdentifierTypeEmail, "Bob@Example.com"))
	})

	t.Run("a handle is never taken as input", func(t *testing.T) {
		f := newFixture("bob@example.com", "")
		err := f.service.FillIdentifier(f.session, &f.identity, model.IdentifierTypeWebfinger, "@bob@good.example")
		require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err))
	})

	t.Run("an actor on this server belongs to a member", func(t *testing.T) {
		f := newFixture("bob@example.com", "")
		err := f.service.FillIdentifier(f.session, &f.identity, model.IdentifierTypeActivityPub, "https://a.example/@alice")
		require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))
	})

	t.Run("a value held by an owned Identity is refused", func(t *testing.T) {
		f := newFixture("", "https://good.example/@bob")
		member := newGuest(f.session, "Alice", "alice@example.com", "")
		f.session.identities.records[len(f.session.identities.records)-1].UserID = primitive.NewObjectID()

		err := f.service.FillIdentifier(f.session, &f.identity, model.IdentifierTypeEmail, "alice@example.com")
		require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))
		require.Equal(t, "alice@example.com", f.session.identities.find(t, member.IdentityID).EmailAddress)
	})

	t.Run("an address a User has verified is refused", func(t *testing.T) {
		f := newFixture("", "https://good.example/@bob")
		user := model.NewUser()
		user.EmailAddress = "alice@example.com"
		user.MarkEmailVerified()
		f.session.users.records = append(f.session.users.records, user)

		err := f.service.FillIdentifier(f.session, &f.identity, model.IdentifierTypeEmail, "alice@example.com")
		require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))
	})

	t.Run("an address a User has not verified is allowed", func(t *testing.T) {
		f := newFixture("", "https://good.example/@bob")
		user := model.NewUser()
		user.EmailAddress = "alice@example.com"
		f.session.users.records = append(f.session.users.records, user)

		require.NoError(t, f.service.FillIdentifier(f.session, &f.identity, model.IdentifierTypeEmail, "alice@example.com"))
	})
}

// TestSendGuestCode_AddCodeCarriesIdentity pins BUG-314 §6 item 6: an add code names its Identity, and a
// sign-in code does not
func TestSendGuestCode_AddCodeCarriesIdentity(t *testing.T) {

	service, session := newIdentityTestService(bobLoader())
	guest := newGuest(session, "Carol", "carol@example.com", "")

	readCode := func(t *testing.T, identity *model.Identity) jwt.MapClaims {

		t.Helper()

		code, err := service.makeGuestCode(identity, model.IdentifierTypeActivityPub, "https://good.example/@bob")
		require.NoError(t, err)

		claims := jwt.MapClaims{}
		_, err = jwt.ParseWithClaims(code, &claims, service.jwtService.FindKey)
		require.NoError(t, err)
		return claims
	}

	require.Equal(t, guest.IdentityID.Hex(), readCode(t, &guest)["I"])
	require.NotContains(t, readCode(t, nil), "I")

	// An add code for a slot already filled is refused before anything is sent
	err := service.checkAddCode(session, &guest, model.IdentifierTypeEmail, "other@example.com")
	require.Equal(t, http.StatusConflict, derp.ErrorCode(err))
}

// TestUniquify_NeverStripsAnOwnedIdentity pins that a guest sharing a member's value gives it up,
// and the member keeps it with its Privileges
func TestUniquify_NeverStripsAnOwnedIdentity(t *testing.T) {

	service, session := newIdentityTestService(bobLoader())

	member := newGuest(session, "Alice", "alice@example.com", "")
	session.identities.records[0].UserID = primitive.NewObjectID()
	privilege := newPrivilege(session, model.IdentifierTypeEmail, "alice@example.com", member.IdentityID)

	guest := model.NewIdentity()
	guest.Name = "Mallory"
	guest.EmailAddress = "alice@example.com"
	guest.ActivityPubActor = "https://good.example/@bob"
	guest.WebfingerUsername = "@bob@good.example"

	require.NoError(t, service.Save(session, &guest, "test"))

	require.Equal(t, "alice@example.com", session.identities.find(t, member.IdentityID).EmailAddress)
	require.Empty(t, session.identities.find(t, guest.IdentityID).EmailAddress)
	require.Equal(t, member.IdentityID, findPrivilege(t, session, privilege.PrivilegeID).IdentityID)
}

// TestRemoveSharedIdentifiers_EmptyHandleKeepsActor pins that an empty handle is never "shared", which
// once cleared the actor of every Identity whose actor had no preferredUsername
func TestRemoveSharedIdentifiers_EmptyHandleKeepsActor(t *testing.T) {

	target := model.NewIdentity()
	target.ActivityPubActor = "https://good.example/@nameless"

	source := model.NewIdentity()
	source.EmailAddress = "someone@example.com"

	require.False(t, removeSharedIdentifiers(&target, &source))
	require.Equal(t, "https://good.example/@nameless", target.ActivityPubActor)
}

/******************************************
 * BUG-314 §8: every User owns an Identity
 ******************************************/

// newOwnerTestUser returns a User of the test server, the way User.Save leaves one
func newOwnerTestUser(username string, emailAddress string) model.User {

	user := model.NewUser()
	user.Username = username
	user.DisplayName = strings.ToUpper(username[:1]) + username[1:]
	user.EmailAddress = emailAddress
	user.ProfileURL = "https://a.example/@" + user.UserID.Hex()

	return user
}

// TestLoadOrCreateForUser_EmailSlotFollowsVerification pins that the address fills the slot only while
// it is verified, and that a change of address empties it
func TestLoadOrCreateForUser_EmailSlotFollowsVerification(t *testing.T) {

	service, session := newIdentityTestService(bobLoader())
	user := newOwnerTestUser("alice", "alice@example.com")

	identity, err := service.LoadOrCreateForUser(session, &user)
	require.NoError(t, err)
	require.Empty(t, identity.EmailAddress, "an unverified User gets the actor and no address")
	require.Equal(t, user.ProfileURL, identity.ActivityPubActor)
	require.Equal(t, "@alice@a.example", identity.WebfingerUsername)
	require.Equal(t, "Alice", identity.Name)

	user.MarkEmailVerified()
	identity, err = service.LoadOrCreateForUser(session, &user)
	require.NoError(t, err)
	require.Equal(t, "alice@example.com", session.identities.find(t, identity.IdentityID).EmailAddress)

	user.EmailAddress = "alice@new.example"
	identity, err = service.LoadOrCreateForUser(session, &user)
	require.NoError(t, err)
	require.Empty(t, session.identities.find(t, identity.IdentityID).EmailAddress, "a changed address voids the proof")

	require.Len(t, session.identities.records, 1, "every call finds the same Identity")
}

// TestLoadOrCreateForUser_SharedAddressStaysWithTheFirstUser pins that two Users who share a verified
// address do not trade it between their Identities
func TestLoadOrCreateForUser_SharedAddressStaysWithTheFirstUser(t *testing.T) {

	service, session := newIdentityTestService(bobLoader())

	first := newOwnerTestUser("alice", "shared@example.com")
	first.MarkEmailVerified()
	second := newOwnerTestUser("bob", "shared@example.com")
	second.MarkEmailVerified()

	firstIdentity, err := service.LoadOrCreateForUser(session, &first)
	require.NoError(t, err)

	secondIdentity, err := service.LoadOrCreateForUser(session, &second)
	require.NoError(t, err)

	require.Equal(t, "shared@example.com", session.identities.find(t, firstIdentity.IdentityID).EmailAddress)
	require.Empty(t, session.identities.find(t, secondIdentity.IdentityID).EmailAddress)
}

// TestLoadOrCreateForUser_AdoptsByActor pins D3's second half: a guest that holds the User's own actor is adopted
func TestLoadOrCreateForUser_AdoptsByActor(t *testing.T) {

	service, session := newIdentityTestService(bobLoader())
	user := newOwnerTestUser("alice", "alice@example.com")
	guest := newGuest(session, "Alice", "", user.ProfileURL)

	identity, err := service.LoadOrCreateForUser(session, &user)
	require.NoError(t, err)
	require.Equal(t, guest.IdentityID, identity.IdentityID)
	require.Equal(t, user.UserID, session.identities.find(t, guest.IdentityID).UserID)
}

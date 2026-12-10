package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	mockdb "github.com/benpate/data-mock"
	"github.com/benpate/derp"
	"github.com/benpate/steranko"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
)

// TestSterankoUserServiceInterface confirms that SterankoUserService satisfies
// the steranko.UserService interface, including the LoadBySubject method added
// for session revalidation. This is a compile-time guarantee made explicit.
func TestSterankoUserServiceInterface(t *testing.T) {
	var service any = SterankoUserService{}
	_, ok := service.(steranko.UserService)
	require.True(t, ok)
}

// TestSterankoUserService_LoadBySubject_InvalidType confirms that LoadBySubject
// rejects a non-User pointer before doing any work.
func TestSterankoUserService_LoadBySubject_InvalidType(t *testing.T) {
	service := SterankoUserService{}

	// A nil/non-*model.User result is a programming error and must be reported.
	err := service.LoadBySubject("000000000000000000000000", nil)
	require.NotNil(t, err)
	require.True(t, derp.IsInternal(err))
}

// TestSterankoUserService_LoadBySubject_InvalidSubject confirms that a subject
// that is not a hex ObjectID is rejected before any database access. The "sub"
// claim must be the User's hex-encoded UserID (see claims()).
func TestSterankoUserService_LoadBySubject_InvalidSubject(t *testing.T) {
	service := SterankoUserService{}

	user := service.New() // a fresh *model.User

	err := service.LoadBySubject("not-a-hex-object-id", user)
	require.NotNil(t, err)
}

// newClaimsTestService returns a SterankoUserService whose Identity collection holds one guest
// Identity with the given address, backed by the in-memory fakes from identity_test.go
func newClaimsTestService(guestEmail string) (SterankoUserService, model.Identity) {

	identityService, session := newIdentityTestService(nil)

	guest := model.NewIdentity()
	guest.EmailAddress = guestEmail
	session.identities.records = append(session.identities.records, guest)

	jwtService := newTestJWT(mockdb.New())

	service := SterankoUserService{
		identityService: identityService,
		jwtService:      &jwtService,
		session:         session,
	}

	return service, guest
}

// TestSterankoUserService_Claims_NameThisDomain pins BUG-305: every session steranko signs, a
// masquerade included, names this domain as its issuer and audience
func TestSterankoUserService_Claims_NameThisDomain(t *testing.T) {

	service, _ := newClaimsTestService("guest@example.com")
	user := newClaimsTestUser("alice@example.com")

	session, err := service.Claims(&user)
	require.NoError(t, err)

	masquerade, err := service.MasqueradeAs(&user)
	require.NoError(t, err)

	for _, claims := range []jwt.Claims{session, masquerade} {

		issuer, err := claims.GetIssuer()
		require.NoError(t, err)
		require.Equal(t, testJWTHostname, issuer)

		audience, err := claims.GetAudience()
		require.NoError(t, err)
		require.Equal(t, jwt.ClaimStrings{testDomainID}, audience)
	}
}

// TestSterankoUserService_Claims_RequireADomain pins that a session is never signed without naming its domain
func TestSterankoUserService_Claims_RequireADomain(t *testing.T) {

	service, _ := newClaimsTestService("guest@example.com")
	service.jwtService = nil

	user := newClaimsTestUser("alice@example.com")

	_, err := service.Claims(&user)
	require.Error(t, err)
}

// newClaimsTestUser returns a User of this test server, the way User.Save leaves one
func newClaimsTestUser(emailAddress string) model.User {

	user := model.NewUser()
	user.Username = "alice"
	user.DisplayName = "Alice"
	user.EmailAddress = emailAddress
	user.ProfileURL = "https://a.example/@" + user.UserID.Hex()

	return user
}

// TestSterankoUserService_Claims_UnverifiedAddressBindsNothing pins BUG-006025 under BUG-314: a User whose
// address matches a guest Identity, but who has not proved that address, owns a new Identity that holds
// only their own actor, and the guest Identity is untouched
func TestSterankoUserService_Claims_UnverifiedAddressBindsNothing(t *testing.T) {

	service, guest := newClaimsTestService("guest@example.com")

	user := newClaimsTestUser("guest@example.com")

	authorization, err := service.claims(&user)
	require.NoError(t, err)
	require.Equal(t, user.UserID, authorization.UserID)
	require.NotEqual(t, guest.IdentityID, authorization.IdentityID, "an unproved address must not adopt the guest")

	session := service.session.(identityFakeSession)
	owned := session.identities.find(t, authorization.IdentityID)
	require.Equal(t, user.UserID, owned.UserID)
	require.Empty(t, owned.EmailAddress, "an unproved address never fills the email slot")
	require.Equal(t, user.ProfileURL, owned.ActivityPubActor)
	require.Equal(t, "@alice@a.example", owned.WebfingerUsername)

	stored := session.identities.find(t, guest.IdentityID)
	require.Equal(t, "guest@example.com", stored.EmailAddress)
	require.True(t, stored.IsGuest())
}

// TestSterankoUserService_Claims_ChangedAddressBindsNothing pins that a proof of one address does
// not carry over to the next: the attacker verifies their own address, then types the guest's
func TestSterankoUserService_Claims_ChangedAddressBindsNothing(t *testing.T) {

	service, guest := newClaimsTestService("guest@example.com")

	user := newClaimsTestUser("mallory@example.com")
	user.MarkEmailVerified()
	user.EmailAddress = "guest@example.com"

	authorization, err := service.claims(&user)
	require.NoError(t, err)
	require.NotEqual(t, guest.IdentityID, authorization.IdentityID, "a proof of another address must not adopt the guest")

	session := service.session.(identityFakeSession)
	require.Empty(t, session.identities.find(t, authorization.IdentityID).EmailAddress)
}

// TestSterankoUserService_Claims_VerifiedAddressBinds pins adoption (BUG-314 D3): a User who proved
// the address takes over the unowned guest Identity that holds it
func TestSterankoUserService_Claims_VerifiedAddressBinds(t *testing.T) {

	service, guest := newClaimsTestService("guest@example.com")

	user := newClaimsTestUser("guest@example.com")
	user.MarkEmailVerified()

	authorization, err := service.claims(&user)
	require.NoError(t, err)
	require.Equal(t, guest.IdentityID, authorization.IdentityID)

	session := service.session.(identityFakeSession)
	adopted := session.identities.find(t, guest.IdentityID)
	require.Equal(t, user.UserID, adopted.UserID)
	require.Equal(t, "guest@example.com", adopted.EmailAddress)
	require.Equal(t, user.ProfileURL, adopted.ActivityPubActor)
}

// TestSterankoUserService_Claims_NoIdentity pins that a verified User with no guest Identity gets a new one, full
func TestSterankoUserService_Claims_NoIdentity(t *testing.T) {

	service, guest := newClaimsTestService("someone-else@example.com")

	user := newClaimsTestUser("alice@example.com")
	user.MarkEmailVerified()

	authorization, err := service.claims(&user)
	require.NoError(t, err)
	require.False(t, authorization.IdentityID.IsZero())
	require.NotEqual(t, guest.IdentityID, authorization.IdentityID)

	session := service.session.(identityFakeSession)
	owned := session.identities.find(t, authorization.IdentityID)
	require.Equal(t, "alice@example.com", owned.EmailAddress)
	require.Equal(t, user.ProfileURL, owned.ActivityPubActor)

	// A second sign-in finds the same Identity and writes nothing new
	again, err := service.claims(&user)
	require.NoError(t, err)
	require.Equal(t, authorization.IdentityID, again.IdentityID)
	require.Len(t, session.identities.records, 2)
}

package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/steranko"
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

	service := SterankoUserService{
		identityService: identityService,
		session:         session,
	}

	return service, guest
}

// TestSterankoUserService_Claims_UnverifiedAddressBindsNothing pins BUG-006025: a User whose
// address matches a guest Identity, but who has not proved that address, gets no IdentityID.
// On 93a322d55 the session was bound by the address alone, so this fails there.
func TestSterankoUserService_Claims_UnverifiedAddressBindsNothing(t *testing.T) {

	service, _ := newClaimsTestService("guest@example.com")

	user := model.NewUser()
	user.EmailAddress = "guest@example.com"

	authorization, err := service.claims(&user)
	require.NoError(t, err)
	require.Equal(t, user.UserID, authorization.UserID)
	require.True(t, authorization.IdentityID.IsZero(), "an unproved address must bind no Identity")
}

// TestSterankoUserService_Claims_ChangedAddressBindsNothing pins that a proof of one address does
// not carry over to the next: the attacker verifies their own address, then types the guest's
func TestSterankoUserService_Claims_ChangedAddressBindsNothing(t *testing.T) {

	service, _ := newClaimsTestService("guest@example.com")

	user := model.NewUser()
	user.EmailAddress = "mallory@example.com"
	user.MarkEmailVerified()
	user.EmailAddress = "guest@example.com"

	authorization, err := service.claims(&user)
	require.NoError(t, err)
	require.True(t, authorization.IdentityID.IsZero(), "a proof of another address must bind no Identity")
}

// TestSterankoUserService_Claims_VerifiedAddressBinds pins that the fix does not remove legitimate
// access: a User who proved the address is bound to the Identity that holds it
func TestSterankoUserService_Claims_VerifiedAddressBinds(t *testing.T) {

	service, guest := newClaimsTestService("guest@example.com")

	user := model.NewUser()
	user.EmailAddress = "guest@example.com"
	user.MarkEmailVerified()

	authorization, err := service.claims(&user)
	require.NoError(t, err)
	require.Equal(t, guest.IdentityID, authorization.IdentityID)
}

// TestSterankoUserService_Claims_NoIdentity pins that a verified User with no guest Identity still signs in
func TestSterankoUserService_Claims_NoIdentity(t *testing.T) {

	service, _ := newClaimsTestService("someone-else@example.com")

	user := model.NewUser()
	user.EmailAddress = "alice@example.com"
	user.MarkEmailVerified()

	authorization, err := service.claims(&user)
	require.NoError(t, err)
	require.True(t, authorization.IdentityID.IsZero())
}

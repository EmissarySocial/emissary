package handler

import (
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestDecideGuestLink pins every row of BUG-314 §6's decision table: a guest link never joins a
// session, and an add link changes only the guest Identity that asked for it
func TestDecideGuestLink(t *testing.T) {

	guest := model.NewIdentity()
	other := model.NewIdentity()

	owned := model.NewIdentity()
	owned.UserID = primitive.NewObjectID()

	signInCode := guestCode{Type: model.IdentifierTypeEmail, Address: "guest@example.com"}
	addCode := guestCode{Type: model.IdentifierTypeEmail, Address: "new@example.com", IdentityID: guest.IdentityID}

	anonymous := model.NewAuthorization()

	guestSession := model.NewAuthorization()
	guestSession.IdentityID = guest.IdentityID

	otherGuestSession := model.NewAuthorization()
	otherGuestSession.IdentityID = other.IdentityID

	userSession := model.NewAuthorization()
	userSession.UserID = primitive.NewObjectID()

	userWithGuest := userSession
	userWithGuest.IdentityID = guest.IdentityID

	ownerSession := model.NewAuthorization()
	ownerSession.UserID = owned.UserID
	ownerSession.IdentityID = owned.IdentityID

	masquerade := userSession
	masquerade.Masquerade = true

	tests := []struct {
		name          string
		authorization model.Authorization
		code          guestCode
		linkIdentity  *model.Identity
		isMemberValue bool
		expected      guestLinkAction
	}{
		// Sign-in links
		{"no session, new identifier", anonymous, signInCode, nil, false, guestLinkSignIn},
		{"no session, existing guest", anonymous, signInCode, &guest, false, guestLinkSignIn},
		{"session already holds the link's Identity", guestSession, signInCode, &guest, false, guestLinkCurrent},
		{"owner already holds their own Identity", ownerSession, signInCode, &owned, true, guestLinkCurrent},
		{"link's Identity is owned by a User", anonymous, signInCode, &owned, false, guestLinkMember},
		{"value belongs to a member with no Identity yet", anonymous, signInCode, nil, true, guestLinkMember},
		{"another guest session is signed out first", otherGuestSession, signInCode, &guest, false, guestLinkSwitch},
		{"a User session is signed out first", userSession, signInCode, &guest, false, guestLinkSwitch},
		{"a User session is never joined to a new guest", userSession, signInCode, nil, false, guestLinkSwitch},
		{"a masquerade is refused", masquerade, signInCode, &guest, false, guestLinkMasquerade},

		// Add links
		{"add, in the guest session that asked", guestSession, addCode, &guest, false, guestLinkFill},
		{"add, in another guest's session (the reported attack, reversed)", otherGuestSession, addCode, &guest, false, guestLinkRefuse},
		{"add, with no session", anonymous, addCode, &guest, false, guestLinkRefuse},
		{"add, in a User session holding that guest", userWithGuest, addCode, &guest, false, guestLinkRefuse},
		{"add, to an Identity since deleted", guestSession, addCode, nil, false, guestLinkRefuse},
		{"add, to an Identity since adopted", guestSession, guestCode{Type: model.IdentifierTypeEmail, Address: "x@example.com", IdentityID: owned.IdentityID}, &owned, false, guestLinkRefuse},
		{"add, during a masquerade", masquerade, addCode, &guest, false, guestLinkMasquerade},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			actual := decideGuestLink(test.authorization, test.code, test.linkIdentity, test.isMemberValue)
			require.Equal(t, test.expected, actual)
		})
	}
}

// TestParseGuestCode pins what a guest link may carry, and that a code from before BUG-314 (no `I`) is a sign-in code
func TestParseGuestCode(t *testing.T) {

	key := []byte("test-signing-key")

	findKey := func(*jwt.Token) (any, error) { return key, nil }

	sign := func(t *testing.T, claims jwt.MapClaims) string {
		t.Helper()
		token, err := jwt.NewWithClaims(jwt.SigningMethodHS512, claims).SignedString(key)
		require.NoError(t, err)
		return token
	}

	expires := time.Now().Add(time.Hour).Unix()
	identityID := primitive.NewObjectID()

	t.Run("sign-in code", func(t *testing.T) {
		code, err := parseGuestCode(sign(t, jwt.MapClaims{"exp": expires, "T": "EMAIL", "A": "a@example.com"}), findKey)
		require.NoError(t, err)
		require.False(t, code.isAddCode())
		require.Equal(t, "a@example.com", code.Address)
	})

	t.Run("add code", func(t *testing.T) {
		code, err := parseGuestCode(sign(t, jwt.MapClaims{"exp": expires, "T": "ACTIVITYPUB", "A": "https://good.example/@bob", "I": identityID.Hex()}), findKey)
		require.NoError(t, err)
		require.True(t, code.isAddCode())
		require.Equal(t, identityID, code.IdentityID)
	})

	refusals := map[string]jwt.MapClaims{
		"expired":                {"exp": time.Now().Add(-time.Minute).Unix(), "T": "EMAIL", "A": "a@example.com"},
		"no type":                {"exp": expires, "A": "a@example.com"},
		"a handle, not an actor": {"exp": expires, "T": "WEBFINGER", "A": "@bob@good.example"},
		"no address":             {"exp": expires, "T": "EMAIL"},
		"a malformed Identity":   {"exp": expires, "T": "EMAIL", "A": "a@example.com", "I": "not-an-id"},
	}

	for name, claims := range refusals {
		t.Run(name, func(t *testing.T) {
			_, err := parseGuestCode(sign(t, claims), findKey)
			require.Error(t, err)
			require.True(t, derp.IsClientError(err))
		})
	}

	t.Run("altered", func(t *testing.T) {
		_, err := parseGuestCode(sign(t, jwt.MapClaims{"exp": expires, "T": "EMAIL", "A": "a@example.com"})+"x", findKey)
		require.Error(t, err)
		require.True(t, derp.IsClientError(err))
	})

	t.Run("key cannot be loaded", func(t *testing.T) {
		failingKey := func(*jwt.Token) (any, error) { return nil, derp.Internal("test", "Timeout") }
		_, err := parseGuestCode(sign(t, jwt.MapClaims{"exp": expires, "T": "EMAIL", "A": "a@example.com"}), failingKey)
		require.Error(t, err)
		require.True(t, derp.IsServerError(err))
	})
}

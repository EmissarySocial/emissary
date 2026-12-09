package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestPrivilege_OmitsPersonalDataFromErrors requires that no failure reports a guest's
// identifier or Stripe customer ID
func TestPrivilege_OmitsPersonalDataFromErrors(t *testing.T) {

	// BUG-191 Q4: these errors attached the whole Privilege, so the error log stored
	// the email address or actor URL that each guest's Privilege is bound to.
	const identifierMarker = "privilege-gu3st@private.example"
	const remotePersonMarker = "cus_Pr1vateGuestMarker"
	service := Privilege{}

	// requireSite fails unless err came from the named site, carrying neither marker
	requireSite := func(t *testing.T, err error, location string, message string) {
		t.Helper()
		require.Equal(t, location, derp.Location(err))
		require.Equal(t, message, derp.Message(err))
		secretcheck.RequireAbsent(t, err, identifierMarker)
		secretcheck.RequireAbsent(t, err, remotePersonMarker)
	}

	// newPrivilege returns a valid Privilege, bound to an Identity, that holds both markers
	newPrivilege := func() model.Privilege {
		privilege := model.NewPrivilege()
		privilege.IdentityID = primitive.NewObjectID()
		privilege.UserID = primitive.NewObjectID()
		privilege.IdentifierType = model.IdentifierTypeEmail
		privilege.IdentifierValue = identifierMarker
		privilege.RemotePersonID = remotePersonMarker
		return privilege
	}

	t.Run("Save fails validation", func(t *testing.T) {
		privilege := newPrivilege()
		privilege.IdentifierType = "NOT-A-TYPE"
		err := service.Save(brokenSession{}, &privilege, "test")
		requireSite(t, err, "service.Privilege.Save", "Validating Privilege")
	})

	t.Run("Save fails to write", func(t *testing.T) {
		privilege := newPrivilege()
		err := service.Save(brokenSession{}, &privilege, "test")
		requireSite(t, err, "service.Privilege.Save", "Saving Privilege")
	})

	t.Run("Save cannot create an Identity without an identifier", func(t *testing.T) {
		privilege := newPrivilege()
		privilege.IdentityID = primitive.NilObjectID
		privilege.IdentifierType = ""
		privilege.IdentifierValue = ""
		err := service.Save(brokenSession{}, &privilege, "test")
		requireSite(t, err, "service.Privilege.Save", "Creating related Identity")
	})

	t.Run("Delete fails to write", func(t *testing.T) {
		privilege := newPrivilege()
		err := service.Delete(brokenSession{}, &privilege, "test")
		requireSite(t, err, "service.Privilege.Delete", "Deleting Privilege")
	})

	t.Run("DeleteByUserID fails to delete", func(t *testing.T) {
		privilege := newPrivilege()
		session := brokenSession{records: map[string][]data.Object{"Privilege": {&privilege}}}
		err := service.DeleteByUserID(session, privilege.UserID, "test")
		requireSite(t, err, "service.Privilege.DeleteByUserID", "Deleting Privilege")
	})

	t.Run("Identity Save fails to link a Privilege", func(t *testing.T) {
		privilege := newPrivilege()
		identity := newTestIdentity([]string{"Guest", "guest@other.example", "@guest@other.example", "https://other.example/@guest"})
		session := brokenSession{
			records:  map[string][]data.Object{"Privilege": {&privilege}},
			writable: map[string]bool{"Identity": true},
		}
		identityService := Identity{privilegeService: &service}
		err := identityService.Save(session, &identity, "test")
		requireSite(t, err, "service.Identity.Save", "Uniquifying Identity")
	})
}

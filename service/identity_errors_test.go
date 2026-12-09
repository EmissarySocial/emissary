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

// TestIdentity_OmitsPersonalDataFromErrors requires that no failure reports a guest's name,
// email address, handle, or actor
func TestIdentity_OmitsPersonalDataFromErrors(t *testing.T) {

	// BUG-191: these errors attached the whole Identity, so the error log stored
	// every guest's personal details.
	personal := []string{"Guest Nam3 Marker", "guest-em4il@private.example", "@guest-act0r@private.example", "https://private.example/@guest-act0r"}
	service := Identity{privilegeService: &Privilege{}}

	// requireSite fails unless err came from the named site, carrying none of the personal data
	requireSite := func(t *testing.T, err error, location string, message string) {
		t.Helper()
		require.Equal(t, location, derp.Location(err))
		require.Equal(t, message, derp.Message(err))

		for _, value := range personal {
			secretcheck.RequireAbsent(t, err, value)
		}
	}

	t.Run("Save fails validation", func(t *testing.T) {
		identity := newTestIdentity(personal)
		identity.IconURL = "not a url"
		err := service.Save(brokenSession{}, &identity, "test")
		requireSite(t, err, "service.Identity.Save", "Validating Identity")
	})

	t.Run("Save fails to write", func(t *testing.T) {
		identity := newTestIdentity(personal)
		err := service.Save(brokenSession{}, &identity, "test")
		requireSite(t, err, "service.Identity.Save", "Saving Identity")
	})

	t.Run("Save meets a Privilege for another identifier", func(t *testing.T) {
		identity := newTestIdentity(personal)
		privilege := model.Privilege{
			PrivilegeID:     primitive.NewObjectID(),
			IdentifierType:  model.IdentifierTypeEmail,
			IdentifierValue: "someone-else@other.example",
		}
		session := brokenSession{
			records:  map[string][]data.Object{"Privilege": {&privilege}},
			writable: map[string]bool{"Identity": true},
		}
		err := service.Save(session, &identity, "test")
		requireSite(t, err, "service.Identity.Save", "Uniquifying Identity")
	})

	t.Run("Save meets an Identity with no ID", func(t *testing.T) {
		identity := newTestIdentity(personal)
		identity.IdentityID = primitive.NilObjectID
		session := brokenSession{writable: map[string]bool{"Identity": true}}
		err := service.Save(session, &identity, "test")
		requireSite(t, err, "service.Identity.Save", "Removing Privileges granted by email")
	})

	t.Run("Delete fails to write", func(t *testing.T) {
		identity := newTestIdentity(personal)
		err := service.Delete(brokenSession{}, &identity, "test")
		requireSite(t, err, "service.Identity.Delete", "Deleting Identity")
	})

	t.Run("SaveOrDelete fails to delete an empty Identity", func(t *testing.T) {
		identity := model.NewIdentity()
		identity.Name = personal[0]
		err := service.SaveOrDelete(brokenSession{}, &identity, "test")
		requireSite(t, err, "service.Identity.SaveOrDelete", "Deleting empty Identity")
	})

	t.Run("SaveOrDelete fails to write", func(t *testing.T) {
		identity := newTestIdentity(personal)
		err := service.SaveOrDelete(brokenSession{}, &identity, "test")
		requireSite(t, err, "service.Identity.SaveOrDelete", "Saving Identity")
	})

	t.Run("LoadOrCreate fails to save", func(t *testing.T) {
		_, err := service.LoadOrCreate(brokenSession{}, personal[0], model.IdentifierTypeEmail, personal[1])
		requireSite(t, err, "service.Identity.LoadOrCreate", "Saving identity")
	})
}

// newTestIdentity returns a valid Identity that holds the four provided personal values.
// Its handle and name are set, so Save stays off the network.
func newTestIdentity(personal []string) model.Identity {
	identity := model.NewIdentity()
	identity.Name = personal[0]
	identity.EmailAddress = personal[1]
	identity.WebfingerUsername = personal[2]
	identity.ActivityPubActor = personal[3]
	return identity
}

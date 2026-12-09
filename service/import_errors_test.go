package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"golang.org/x/oauth2"
)

// TestImport_OmitsCredentialsFromErrors requires that no failure reports an Import's OAuth credentials
func TestImport_OmitsCredentialsFromErrors(t *testing.T) {

	// BUG-191: these fields are json:"-" but bson-tagged, so the error log stored a bearer
	// token for the User's account on the source server.
	secrets := []string{"import-access-t0ken", "import-refresh-t0ken", "import-client-s3cret", "import-chall3nge"}
	service := Import{importItemService: &ImportItem{}}

	// requireSite fails unless err came from the named site, carrying none of the credentials
	requireSite := func(t *testing.T, err error, location string, message string) {
		t.Helper()
		require.Equal(t, location, derp.Location(err))
		require.Equal(t, message, derp.Message(err))

		for _, secret := range secrets {
			secretcheck.RequireAbsent(t, err, secret)
		}
	}

	t.Run("Save fails validation", func(t *testing.T) {
		record := newTestImport(secrets)
		record.StateID = "NOT-A-STATE"
		err := service.Save(brokenSession{}, &record, "test")
		requireSite(t, err, "service.Import.Save", "Invalid Import record")
	})

	t.Run("Save fails to write", func(t *testing.T) {
		record := newTestImport(secrets)
		err := service.Save(brokenSession{}, &record, "test")
		requireSite(t, err, "service.Import.Save", "Saving Import")
	})

	t.Run("Delete fails to write", func(t *testing.T) {
		record := newTestImport(secrets)
		session := brokenSession{writable: map[string]bool{"ImportItem": true}}
		err := service.Delete(session, &record, "test")
		requireSite(t, err, "service.Import.Delete", "Deleting Import")
	})
}

// newTestImport returns a valid Import whose OAuth fields hold the four provided credentials
func newTestImport(secrets []string) model.Import {
	record := model.NewImport()
	record.UserID = primitive.NewObjectID()
	record.SourceURL = "https://source.example/@alice"
	record.OAuthToken = &oauth2.Token{AccessToken: secrets[0], RefreshToken: secrets[1]}
	record.OAuthConfig = oauth2.Config{ClientID: "import-client", ClientSecret: secrets[2]}
	record.OAuthChallenge = []byte(secrets[3])
	return record
}

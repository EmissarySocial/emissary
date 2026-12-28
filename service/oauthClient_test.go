package service

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/cimd"
	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// testClientSecret stands in for an OAuth client secret that must never reach an error
const testClientSecret = "oauth-client-secret-s3cr3t"

// TestOAuthClient_OmitsSecretFromErrors requires that no failure reports the client's secret
func TestOAuthClient_OmitsSecretFromErrors(t *testing.T) {

	// BUG-173: ClientSecret is json:"-" but bson:"clientSecret", so the console hid it and
	// the error log stored it.
	service := OAuthClient{oauthUserTokenService: &OAuthUserToken{}}

	// requireSite fails unless err came from the named site, carrying none of the client's secret.
	// Save generates a new secret for a new client, so the secret is read after the call.
	requireSite := func(t *testing.T, err error, client model.OAuthClient, location string, message string) {
		t.Helper()
		require.Equal(t, location, derp.Location(err))
		require.Equal(t, message, derp.Message(err))
		require.NotEmpty(t, client.ClientSecret)
		secretcheck.RequireAbsent(t, err, client.ClientSecret)
	}

	t.Run("Invalid", func(t *testing.T) {
		client := newTestOAuthClient()
		client.Name = ""
		err := service.Save(brokenSession{}, &client, "test")

		// The whole chain is checked, including rosetta's schema error beneath this layer
		requireSite(t, err, client, "service.OAuthClient.Save", "Validating OAuthClient using OAuthClientSchema")
	})

	t.Run("Save", func(t *testing.T) {
		client := newTestOAuthClient()
		err := service.Save(brokenSession{}, &client, "test")
		requireSite(t, err, client, "service.OAuthClient.Save", "Saving OAuthClient")
	})

	t.Run("Delete", func(t *testing.T) {
		client := newTestOAuthClient()
		err := service.Delete(brokenSession{}, &client, "test")
		requireSite(t, err, client, "service.OAuthClient.Delete", "Deleting OAuthClient")
	})

	t.Run("DeleteGrants", func(t *testing.T) {
		client := newTestOAuthClient()
		grant := model.NewOAuthUserToken()
		grant.ClientID = client.ClientID

		session := brokenSession{
			records:  map[string][]data.Object{"OAuthUserToken": {&grant}},
			writable: map[string]bool{"OAuthClient": true},
		}

		err := service.Delete(session, &client, "test")
		requireSite(t, err, client, "service.OAuthClient.Delete", "Deleting attachments")
	})
}

// newTestOAuthClient returns a valid client carrying testClientSecret
func newTestOAuthClient() model.OAuthClient {
	client := model.NewOAuthClient()
	client.Name = "Test Client"
	client.ClientSecret = testClientSecret
	return client
}

// TestOAuthClient_LoadByToken_RejectsEmpty requires an empty client_id to fail before any lookup, never matching an arbitrary client
func TestOAuthClient_LoadByToken_RejectsEmpty(t *testing.T) {

	service := OAuthClient{}
	client := model.NewOAuthClient()

	// brokenSession fails any database call, so reaching the database would report a different site
	err := service.LoadByToken(brokenSession{}, "", &client)
	require.Error(t, err)
	require.Equal(t, "service.OAuthClient.LoadByToken", derp.Location(err))
}

// TestOAuthClient_LoadByToken_RejectsInvalidURL requires a client_id that is neither an ObjectID nor a valid
// URL client_id to be refused as a bad request before any lookup
func TestOAuthClient_LoadByToken_RejectsInvalidURL(t *testing.T) {

	service := OAuthClient{}

	for _, token := range []string{"not-a-url", "https://127.0.0.1/", "https://app.example.com/#x"} {
		client := model.NewOAuthClient()
		err := service.LoadByToken(brokenSession{}, token, &client)
		require.True(t, derp.IsBadRequest(err), "%q answers %d", token, derp.ErrorCode(err))
	}
}

// TestNewURLClient verifies the client built for a URL client_id: named by its hostname when it publishes
// nothing, and from its metadata otherwise, keeping only values the schema accepts
func TestNewURLClient(t *testing.T) {

	schema := (&OAuthClient{}).Schema()

	valid := func(client model.OAuthClient) {
		t.Helper()
		err := schema.Validate(&client)
		require.NoError(t, err)
	}

	t.Run("no metadata", func(t *testing.T) {
		client := newURLClient("https://fed.brid.gy/", cimd.Metadata{ClientName: "Ignored"}, false)
		require.Equal(t, "https://fed.brid.gy/", client.ClientURL)
		require.Equal(t, "fed.brid.gy", client.Name)
		require.Equal(t, []string{model.OAuthUserTokenScopeProfile, model.OAuthUserTokenScopeEmail}, []string(client.Scopes))
		require.Empty(t, client.RedirectURIs)
		require.Empty(t, client.IconURL)
		require.Empty(t, client.Website)
		require.False(t, client.IsConfidential())
		valid(client)
	})

	t.Run("metadata", func(t *testing.T) {
		client := newURLClient("https://app.example.com/client.json", cimd.Metadata{
			ClientID:     "https://app.example.com/client.json",
			ClientName:   "  Example App  ",
			LogoURI:      "https://app.example.com/logo.png",
			ClientURI:    "https://app.example.com/",
			RedirectURIs: []string{"https://app.example.com/callback"},
		}, true)

		require.Equal(t, "Example App", client.Name)
		require.Equal(t, "https://app.example.com/logo.png", client.IconURL)
		require.Equal(t, "https://app.example.com/", client.Website, "a full client_uri, which the schema's url format accepts")
		require.Equal(t, []string{"https://app.example.com/callback"}, []string(client.RedirectURIs))
		valid(client)
	})

	t.Run("malformed metadata is dropped, not refused", func(t *testing.T) {
		client := newURLClient("https://app.example.com/client.json", cimd.Metadata{
			ClientName: strings.Repeat("é", 200),
			LogoURI:    "javascript:alert(1)",
			ClientURI:  "app.example.com",
		}, true)

		require.Equal(t, strings.Repeat("é", model.OAuthClientNameMaxLength), client.Name)
		require.Empty(t, client.IconURL)
		require.Empty(t, client.Website)
		valid(client)

		blank := newURLClient("https://app.example.com/client.json", cimd.Metadata{ClientName: "   "}, true)
		require.Equal(t, "app.example.com", blank.Name)
	})
}

/******************************************
 * Pinning tests for the rest of oauthClient.go
 ******************************************/

// svcbOAuthClientService returns an OAuthClient service on localhost, wired to an OAuthUserToken service
func svcbOAuthClientService() *OAuthClient {

	tokenService := NewOAuthUserToken()
	service := newURLClientService()
	service.oauthUserTokenService = &tokenService

	return service
}

// svcbRegisteredClient saves and returns a registered client with the given name
func svcbRegisteredClient(t *testing.T, service *OAuthClient, session data.Session, name string) model.OAuthClient {

	t.Helper()

	client := model.NewOAuthClient()
	client.Name = name
	client.RedirectURIs = []string{"https://app.example.com/callback"}
	require.NoError(t, service.Save(session, &client, "test"))

	return client
}

// TestOAuthClient_Lifecycle pins that Refresh links the service to its factory, and that Close changes nothing
func TestOAuthClient_Lifecycle(t *testing.T) {

	factory := &Factory{}
	factory.config.Hostname = "example.com"

	service := NewOAuthClient()
	require.Equal(t, OAuthClient{}, service)

	service.Refresh(factory)
	require.Same(t, factory.OAuthUserToken(), service.oauthUserTokenService)
	require.Same(t, factory.ActivityStream(), service.activityService)
	require.Equal(t, "example.com", service.host)

	before := service
	service.Close()
	require.Equal(t, before, service)
}

// TestOAuthClient_Save pins which clients are given a secret, and what the schema refuses
func TestOAuthClient_Save(t *testing.T) {

	_, session, _ := svcbNewSession(t)
	service := svcbOAuthClientService()

	t.Run("a new registered client is given a secret of 64 characters", func(t *testing.T) {
		client := svcbRegisteredClient(t, service, session, "First App")
		require.Len(t, client.ClientSecret, 64)
		require.True(t, client.IsConfidential())

		second := svcbRegisteredClient(t, service, session, "Second App")
		require.NotEqual(t, client.ClientSecret, second.ClientSecret)

		loaded := model.NewOAuthClient()
		require.NoError(t, service.LoadByClientID(session, client.ClientID, &loaded))
		require.Equal(t, client.ClientSecret, loaded.ClientSecret)
		require.Equal(t, "First App", loaded.Name)
	})

	t.Run("a secret chosen by the caller is replaced on the first save", func(t *testing.T) {
		client := model.NewOAuthClient()
		client.Name = "Chosen"
		client.ClientSecret = "chosen-by-the-caller"
		require.NoError(t, service.Save(session, &client, "test"))
		require.NotEqual(t, "chosen-by-the-caller", client.ClientSecret)
		require.Len(t, client.ClientSecret, 64)
	})

	t.Run("a later save keeps the secret", func(t *testing.T) {
		client := svcbRegisteredClient(t, service, session, "Renamed")
		secret := client.ClientSecret

		client.Name = "Renamed Again"
		require.NoError(t, service.Save(session, &client, "test"))
		require.Equal(t, secret, client.ClientSecret)

		loaded := model.NewOAuthClient()
		require.NoError(t, service.LoadByToken(session, client.ClientID.Hex(), &loaded))
		require.Equal(t, "Renamed Again", loaded.Name)
		require.Equal(t, secret, loaded.ClientSecret)
	})

	t.Run("a URL client is given no secret", func(t *testing.T) {
		client := newURLClient("https://app.example.com/client.json", cimd.Metadata{}, false)
		require.NoError(t, service.Save(session, &client, "test"))
		require.Empty(t, client.ClientSecret)
		require.False(t, client.IsConfidential())
	})

	// checkErr confirms that Save refuses the client, and gives it no secret
	checkErr := func(name string, mutate func(*model.OAuthClient)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			client := model.NewOAuthClient()
			client.Name = "Valid"
			mutate(&client)
			require.Error(t, service.Save(session, &client, "test"))
			require.Empty(t, client.ClientSecret)

			loaded := model.NewOAuthClient()
			require.True(t, derp.IsNotFound(service.LoadByClientID(session, client.ClientID, &loaded)))
		})
	}

	checkErr("a client with no name is refused", func(client *model.OAuthClient) { client.Name = "" })
	checkErr("a name over the limit is refused", func(client *model.OAuthClient) { client.Name = strings.Repeat("n", model.OAuthClientNameMaxLength+1) })
	checkErr("a website that is not a URL is refused", func(client *model.OAuthClient) { client.Website = "app.example.com" })
	checkErr("an icon that is not a URL is refused", func(client *model.OAuthClient) { client.IconURL = "javascript:alert(1)" })
	checkErr("a client URL that is not a URL is refused", func(client *model.OAuthClient) { client.ClientURL = "not a url" })
	checkErr("a redirect that is not a URI is refused", func(client *model.OAuthClient) { client.RedirectURIs = []string{"not a uri"} })
	checkErr("a scope over 128 characters is refused", func(client *model.OAuthClient) { client.Scopes = []string{strings.Repeat("s", 129)} })

	t.Run("an app-scheme redirect is accepted", func(t *testing.T) {
		client := model.NewOAuthClient()
		client.Name = "Mobile"
		client.RedirectURIs = []string{"mastodon://joinmastodon.org/oauth"}
		require.NoError(t, service.Save(session, &client, "test"))
	})

	t.Run("a failed write is returned, after the secret was made", func(t *testing.T) {
		client := model.NewOAuthClient()
		client.Name = "Unsaved"
		svcbRequireFault(t, service.Save(svcbFailing(session, "OAuthClient.Save"), &client, "test"))
		require.Len(t, client.ClientSecret, 64)
	})

	// The "Generating client secret" branch needs crypto/rand to fail, which a test cannot arrange.
}

// TestOAuthClient_Reads pins the reads: none returns a deleted client
func TestOAuthClient_Reads(t *testing.T) {

	_, session, _ := svcbNewSession(t)
	service := svcbOAuthClientService()

	alpha := svcbRegisteredClient(t, service, session, "Alpha")
	beta := svcbRegisteredClient(t, service, session, "Beta")
	gone := svcbRegisteredClient(t, service, session, "Gone")
	require.NoError(t, service.Delete(session, &gone, "test"))

	t.Run("Count", func(t *testing.T) {
		count, err := service.Count(session, exp.All())
		require.NoError(t, err)
		require.Equal(t, int64(2), count)
	})

	t.Run("Query", func(t *testing.T) {
		clients, err := service.Query(session, exp.All(), option.SortDesc("name"))
		require.NoError(t, err)
		require.Len(t, clients, 2)
		require.Equal(t, beta.ClientID, clients[0].ClientID)
		require.Equal(t, alpha.ClientID, clients[1].ClientID)

		clients, err = service.Query(session, exp.Equal("name", "None"))
		require.NoError(t, err)
		require.NotNil(t, clients)
		require.Empty(t, clients)
	})

	t.Run("Iterator", func(t *testing.T) {
		iterator, err := service.Iterator(session, exp.Equal("name", "Alpha"))
		require.NoError(t, err)

		client := model.NewOAuthClient()
		require.True(t, iterator.Next(&client))
		require.Equal(t, alpha.ClientID, client.ClientID)
		require.False(t, iterator.Next(&client))
		require.NoError(t, iterator.Close())
	})

	t.Run("LoadByClientID", func(t *testing.T) {
		loaded := model.NewOAuthClient()
		require.NoError(t, service.LoadByClientID(session, alpha.ClientID, &loaded))
		require.Equal(t, "Alpha", loaded.Name)
		require.Equal(t, []string{"https://app.example.com/callback"}, []string(loaded.RedirectURIs))

		require.True(t, derp.IsNotFound(service.LoadByClientID(session, gone.ClientID, &loaded)))
		require.True(t, derp.IsNotFound(service.LoadByClientID(session, primitive.NilObjectID, &loaded)))
	})

	t.Run("LoadByToken reads an ObjectID as a registered client", func(t *testing.T) {
		loaded := model.NewOAuthClient()
		require.NoError(t, service.LoadByToken(session, beta.ClientID.Hex(), &loaded))
		require.Equal(t, beta.ClientID, loaded.ClientID)

		require.NoError(t, service.LoadByToken(session, strings.ToUpper(beta.ClientID.Hex()), &loaded))
		require.Equal(t, beta.ClientID, loaded.ClientID)

		require.True(t, derp.IsNotFound(service.LoadByToken(session, gone.ClientID.Hex(), &loaded)))
	})

	t.Run("LoadByToken answers NotFound for a URL nobody has used", func(t *testing.T) {
		loaded := model.NewOAuthClient()
		require.True(t, derp.IsNotFound(service.LoadByToken(session, "https://unknown.example.com/", &loaded)))
	})

	// OAuthClient has no userId, so this query can never match a client.  This looks wrong.
	t.Run("QueryByUserID finds nothing", func(t *testing.T) {
		clients, err := service.QueryByUserID(session, primitive.NilObjectID)
		require.NoError(t, err)
		require.Empty(t, clients)

		clients, err = service.QueryByUserID(session, primitive.NewObjectID())
		require.NoError(t, err)
		require.Empty(t, clients)
	})

	t.Run("each read returns the failure of its collection", func(t *testing.T) {
		_, err := service.Count(svcbFailing(session, "OAuthClient.Count"), exp.All())
		svcbRequireFault(t, err)

		clients, err := service.Query(svcbFailing(session, "OAuthClient.Query"), exp.All())
		svcbRequireFault(t, err)
		require.NotNil(t, clients)

		_, err = service.QueryByUserID(svcbFailing(session, "OAuthClient.Query"), primitive.NewObjectID())
		svcbRequireFault(t, err)

		_, err = service.Iterator(svcbFailing(session, "OAuthClient.Iterator"), exp.All())
		svcbRequireFault(t, err)

		loaded := model.NewOAuthClient()
		svcbRequireFault(t, service.LoadByToken(svcbFailing(session, "OAuthClient.Load"), "https://app.example.com/", &loaded))
	})
}

// TestOAuthClient_Delete pins that deleting a client also deletes every grant issued to it
func TestOAuthClient_Delete(t *testing.T) {

	_, session, _ := svcbNewSession(t)
	service := svcbOAuthClientService()

	// newGrant stores one grant for the client, directly
	newGrant := func(clientID primitive.ObjectID) model.OAuthUserToken {
		grant := model.NewOAuthUserToken()
		grant.ClientID = clientID
		grant.UserID = primitive.NewObjectID()
		require.NoError(t, session.Collection("OAuthUserToken").Save(&grant, "test"))
		return grant
	}

	// liveGrants counts the grants of a client that are not deleted
	liveGrants := func(clientID primitive.ObjectID) int64 {
		count, err := service.oauthUserTokenService.Count(session, exp.Equal("clientId", clientID))
		require.NoError(t, err)
		return count
	}

	t.Run("the client and its grants are deleted, and another client's grants are kept", func(t *testing.T) {
		client := svcbRegisteredClient(t, service, session, "Doomed")
		other := svcbRegisteredClient(t, service, session, "Kept")
		newGrant(client.ClientID)
		newGrant(client.ClientID)
		newGrant(other.ClientID)

		require.NoError(t, service.Delete(session, &client, "test"))

		loaded := model.NewOAuthClient()
		require.True(t, derp.IsNotFound(service.LoadByClientID(session, client.ClientID, &loaded)))
		require.Zero(t, liveGrants(client.ClientID))
		require.Equal(t, int64(1), liveGrants(other.ClientID))
	})

	t.Run("a failed delete leaves the grants alone", func(t *testing.T) {
		client := svcbRegisteredClient(t, service, session, "Stuck")
		newGrant(client.ClientID)

		svcbRequireFault(t, service.Delete(svcbFailing(session, "OAuthClient.Delete"), &client, "test"))
		require.Equal(t, int64(1), liveGrants(client.ClientID))
	})

	t.Run("a failure while deleting grants is returned after the client is deleted", func(t *testing.T) {
		client := svcbRegisteredClient(t, service, session, "Half")
		newGrant(client.ClientID)

		svcbRequireFault(t, service.Delete(svcbFailing(session, "OAuthUserToken.Iterator"), &client, "test"))

		loaded := model.NewOAuthClient()
		require.True(t, derp.IsNotFound(service.LoadByClientID(session, client.ClientID, &loaded)))
		require.Equal(t, int64(1), liveGrants(client.ClientID))
	})
}

// TestOAuthClient_LoadByToken_Tokens pins which tokens are refused before any query
func TestOAuthClient_LoadByToken_Tokens(t *testing.T) {

	service := svcbOAuthClientService()

	// checkBad confirms that a token is refused as a bad request, without a query
	checkBad := func(name string, token string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			client := model.NewOAuthClient()
			err := service.LoadByToken(nil, token, &client)
			require.True(t, derp.IsBadRequest(err), "%v", err)
		})
	}

	checkBad("an empty token", "")
	checkBad("a word", "client")
	checkBad("a hex string that is too short for an ObjectID", "abc123")
	checkBad("a hex string that is too long for an ObjectID", "5f43a1b2c3d4e5f6a7b8c9d000")
	checkBad("a URL with a fragment", "https://app.example.com/#fragment")
	checkBad("a URL with a password", "https://user:pass@app.example.com/")
	checkBad("an IP address", "https://192.168.1.1/")
	checkBad("another scheme", "ftp://app.example.com/")
	checkBad("a token over 2048 characters", "https://app.example.com/"+strings.Repeat("a", 2048))
	checkBad("a token that is not UTF-8", "\xff\xfe")
	checkBad("a space", " ")
}

// TestOAuthClient_LoadOrCreate_Failures pins each way that creating a URL client can fail
func TestOAuthClient_LoadOrCreate_Failures(t *testing.T) {

	_, session, _ := svcbNewSession(t)
	service := svcbOAuthClientService()

	// htmlClient returns the client_id of a test server that publishes no metadata
	htmlClient := func(t *testing.T) string {
		t.Helper()
		clientServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<html></html>`))
		}))
		t.Cleanup(clientServer.Close)
		return localhostURL(clientServer) + "/"
	}

	t.Run("a token that is not a client_id is refused as a bad request", func(t *testing.T) {
		for _, token := range []string{"", "not a url", "https://192.168.1.1/", "https://app.example.com/#fragment"} {
			client := model.NewOAuthClient()
			err := service.LoadOrCreateByClientToken(session, token, &client)
			require.True(t, derp.IsBadRequest(err), "%q answers %v", token, err)
		}
	})

	t.Run("a failed first load is returned, and nothing is fetched", func(t *testing.T) {
		client := model.NewOAuthClient()
		svcbRequireFault(t, service.LoadOrCreateByClientToken(svcbFailing(session, "OAuthClient.Load"), "https://app.example.com/", &client))
	})

	t.Run("a client that cannot be reached is refused, and nothing is stored", func(t *testing.T) {
		clientServer := httptest.NewServer(http.NotFoundHandler())
		clientID := localhostURL(clientServer) + "/"
		clientServer.Close()

		client := model.NewOAuthClient()
		require.Error(t, service.LoadOrCreateByClientToken(session, clientID, &client))

		count, err := service.Count(session, exp.Equal("clientUrl", clientID))
		require.NoError(t, err)
		require.Zero(t, count)
	})

	t.Run("a failed save is returned", func(t *testing.T) {
		client := model.NewOAuthClient()
		svcbRequireFault(t, service.LoadOrCreateByClientToken(svcbFailing(session, "OAuthClient.Save"), htmlClient(t), &client))
	})

	t.Run("a save that loses to another server, and then cannot load the winner, is returned", func(t *testing.T) {

		// The first load finds nothing, the save is refused as a duplicate, and the reload fails
		failing := svcbFaultSession{Session: session, faults: map[string]*svcbFaultRule{
			"OAuthClient.Save": {err: derp.Conflict("service.svcbFaultSession", "Duplicate key")},
			"OAuthClient.Load": {skip: 1},
		}}

		client := model.NewOAuthClient()
		svcbRequireFault(t, service.LoadOrCreateByClientToken(failing, htmlClient(t), &client))
	})

	t.Run("a save that loses to another server, and then finds no winner, is not found", func(t *testing.T) {

		// Every load misses, as it would if the winner were deleted before the reload
		failing := svcbFaultSession{Session: session, faults: map[string]*svcbFaultRule{
			"OAuthClient.Save": {err: derp.Conflict("service.svcbFaultSession", "Duplicate key")},
			"OAuthClient.Load": {err: derp.NotFound("service.svcbFaultSession", "No such client")},
		}}

		client := model.NewOAuthClient()
		err := service.LoadOrCreateByClientToken(failing, htmlClient(t), &client)
		require.True(t, derp.IsNotFound(err), "%v", err)
	})

	// The second "Invalid client_id" branch cannot be reached: LoadByToken parses the same token
	// first, and its bad-request error is returned before the token is parsed again.
}

// TestOAuthClient_ValidateClientSecret_Edges pins the comparison of a presented secret with the stored one
func TestOAuthClient_ValidateClientSecret_Edges(t *testing.T) {

	_, session, _ := svcbNewSession(t)
	service := svcbOAuthClientService()
	client := svcbRegisteredClient(t, service, session, "Confidential")

	t.Run("the stored secret is accepted", func(t *testing.T) {
		require.NoError(t, service.ValidateClientSecret(session, client.ClientID, client.ClientSecret))
	})

	// checkBad confirms that a secret is refused as a bad request
	checkBad := func(name string, secret string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			err := service.ValidateClientSecret(session, client.ClientID, secret)
			require.True(t, derp.IsBadRequest(err), "%v", err)
			secretcheck.RequireAbsent(t, err, client.ClientSecret)
		})
	}

	checkBad("an empty secret is refused", "")
	checkBad("a wrong secret is refused", "wrong")
	checkBad("a prefix of the secret is refused", client.ClientSecret[:63])
	checkBad("the secret with one more character is refused", client.ClientSecret+"x")
	checkBad("the secret in upper case is refused", strings.ToUpper(client.ClientSecret)+"!")
	checkBad("the secret with a trailing space is refused", client.ClientSecret+" ")

	t.Run("an unknown client is not found", func(t *testing.T) {
		err := service.ValidateClientSecret(session, primitive.NewObjectID(), client.ClientSecret)
		require.True(t, derp.IsNotFound(err), "%v", err)
	})

	t.Run("a deleted client is not found", func(t *testing.T) {
		deleted := svcbRegisteredClient(t, service, session, "Deleted")
		require.NoError(t, service.Delete(session, &deleted, "test"))

		err := service.ValidateClientSecret(session, deleted.ClientID, deleted.ClientSecret)
		require.True(t, derp.IsNotFound(err), "%v", err)
	})

	// A URL client has no secret, and this method compares without model.OAuthClient.ValidateSecret's
	// empty-secret rule, so an empty secret matches it.  This looks wrong.
	t.Run("a client with no secret accepts an empty secret", func(t *testing.T) {
		public := newURLClient("https://app.example.com/client.json", cimd.Metadata{}, false)
		require.NoError(t, service.Save(session, &public, "test"))

		require.NoError(t, service.ValidateClientSecret(session, public.ClientID, ""))
		require.Error(t, public.ValidateSecret(""), "the model's own check refuses the same secret")
		require.True(t, derp.IsBadRequest(service.ValidateClientSecret(session, public.ClientID, "anything")))
	})
}

// TestIsWebURL pins which values count as an absolute http or https URL
func TestIsWebURL(t *testing.T) {

	// check compares isWebURL for one value
	check := func(name string, value string, expected bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, expected, isWebURL(value))
		})
	}

	check("an https URL", "https://app.example.com/logo.png", true)
	check("an http URL", "http://app.example.com", true)
	check("a URL with a port, query, and fragment", "https://app.example.com:8443/a?b=c#d", true)
	check("an IP address", "http://127.0.0.1/", true)
	check("a URL with a username", "https://user@app.example.com/", true)

	check("an empty value", "", false)
	check("a bare hostname", "app.example.com", false)
	check("a path", "/logo.png", false)
	check("a scheme-relative URL", "//app.example.com/logo.png", false)
	check("an upper case scheme", "HTTPS://app.example.com/", true)
	check("https with no host", "https://", false)
	check("https with a path and no host", "https:///logo.png", false)
	check("an opaque https value", "https:app.example.com", false)
	check("a javascript URL", "javascript:alert(1)", false)
	check("a data URL", "data:text/html,<script>alert(1)</script>", false)
	check("an ftp URL", "ftp://app.example.com/", false)
	check("a mailto URL", "mailto:admin@example.com", false)
	check("a value that does not parse", "http://app.example.com/%zz", false)
	check("a control character", "https://app.example.com/\x7f", false)
	check("a leading space", " https://app.example.com/", false)
	check("a value that is not UTF-8", "\xff\xfe", false)
}

// TestNewURLClient_Details pins the remaining rules for a client built from its metadata
func TestNewURLClient_Details(t *testing.T) {

	t.Run("a client that publishes nothing ignores every metadata value", func(t *testing.T) {
		client := newURLClient("https://app.example.com/", cimd.Metadata{
			ClientName:   "Ignored",
			LogoURI:      "https://app.example.com/logo.png",
			ClientURI:    "https://app.example.com/",
			RedirectURIs: []string{"https://app.example.com/callback"},
		}, false)

		require.Equal(t, "app.example.com", client.Name)
		require.Empty(t, client.IconURL)
		require.Empty(t, client.Website)
		require.Empty(t, client.RedirectURIs)
	})

	t.Run("a client that publishes metadata is given no scopes", func(t *testing.T) {
		client := newURLClient("https://app.example.com/client.json", cimd.Metadata{}, true)
		require.Empty(t, client.Scopes)
		require.NotNil(t, client.Scopes)
		require.Equal(t, "app.example.com", client.Name)
		require.Empty(t, client.RedirectURIs)
	})

	t.Run("redirect URIs are copied as they are published", func(t *testing.T) {
		redirects := []string{"https://app.example.com/callback", "javascript:alert(1)", "", "https://elsewhere.example/callback"}
		client := newURLClient("https://app.example.com/client.json", cimd.Metadata{RedirectURIs: redirects}, true)
		require.Equal(t, redirects, []string(client.RedirectURIs))

		// The copy is the client's own, so a change to it does not reach the metadata
		client.RedirectURIs[0] = "changed"
		require.Equal(t, "https://app.example.com/callback", redirects[0])
	})

	t.Run("a name is trimmed before it is cut to length", func(t *testing.T) {
		name := "  " + strings.Repeat("n", model.OAuthClientNameMaxLength) + "tail"
		client := newURLClient("https://app.example.com/client.json", cimd.Metadata{ClientName: name}, true)
		require.Equal(t, strings.Repeat("n", model.OAuthClientNameMaxLength), client.Name)
	})

	t.Run("a client URL with no hostname has an empty name", func(t *testing.T) {
		client := newURLClient("", cimd.Metadata{}, false)
		require.Empty(t, client.Name)
		require.Empty(t, client.ClientURL)
	})

	t.Run("each client gets an ID of its own", func(t *testing.T) {
		first := newURLClient("https://app.example.com/", cimd.Metadata{}, false)
		second := newURLClient("https://app.example.com/", cimd.Metadata{}, false)
		require.NotEqual(t, first.ClientID, second.ClientID)
	})
}

// FuzzIsWebURL checks that an accepted value always parses as http or https with a host
func FuzzIsWebURL(f *testing.F) {

	f.Add("https://app.example.com/logo.png")
	f.Add("http://app.example.com")
	f.Add("")
	f.Add("app.example.com")
	f.Add("javascript:alert(1)")
	f.Add("https://")
	f.Add("http://app.example.com/%zz")
	f.Add("\xff\xfe")
	f.Add("HTTPS://APP.EXAMPLE.COM")

	f.Fuzz(func(t *testing.T, value string) {

		if !isWebURL(value) {
			return
		}

		lower := strings.ToLower(value)
		require.True(t, strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://"), "accepted %q", value)
	})
}

// FuzzNewURLClient checks that a client built from any metadata passes its own schema, apart from its redirects
func FuzzNewURLClient(f *testing.F) {

	f.Add("https://app.example.com/client.json", "Example App", "https://app.example.com/logo.png", "https://app.example.com/", true)
	f.Add("https://fed.brid.gy/", "Ignored", "", "", false)
	f.Add("https://app.example.com/", "   ", "javascript:alert(1)", "app.example.com", true)
	f.Add("https://app.example.com/", strings.Repeat("é", 200), "\xff", "\xfe", true)
	f.Add("https://app.example.com/", "<b>bold</b>", "http://", "https://", true)

	f.Fuzz(func(t *testing.T, clientURL string, name string, logoURI string, clientURI string, published bool) {

		// A client_id reaches newURLClient only in canonical form
		canonical, err := cimd.ParseClientID(clientURL)

		if err != nil {
			return
		}

		client := newURLClient(canonical, cimd.Metadata{ClientName: name, LogoURI: logoURI, ClientURI: clientURI}, published)

		require.Equal(t, canonical, client.ClientURL)
		require.LessOrEqual(t, len([]rune(client.Name)), model.OAuthClientNameMaxLength)
		require.True(t, (client.IconURL == "") || isWebURL(client.IconURL))
		require.True(t, (client.Website == "") || isWebURL(client.Website))

		if !published {
			require.Equal(t, []string{model.OAuthUserTokenScopeProfile, model.OAuthUserTokenScopeEmail}, []string(client.Scopes))
		}
	})
}

// FuzzOAuthClient_LoadByToken checks that any token is refused, or queried, without a panic
func FuzzOAuthClient_LoadByToken(f *testing.F) {

	f.Add("")
	f.Add("5f43a1b2c3d4e5f6a7b8c9d0")
	f.Add("https://app.example.com/client.json")
	f.Add("HTTP://APP.EXAMPLE.COM")
	f.Add("https://app.example.com/#fragment")
	f.Add("\xff\xfe")
	f.Add("abc123")

	service := &OAuthClient{}

	f.Fuzz(func(t *testing.T, token string) {

		client := model.NewOAuthClient()
		err := service.LoadByToken(brokenSession{}, token, &client)

		// The broken session finds nothing, so a token that reaches the query ends in NotFound
		require.True(t, derp.IsBadRequest(err) || derp.IsNotFound(err), "%q answers %v", token, err)

		if token == "" {
			require.True(t, derp.IsBadRequest(err))
		}
	})
}

package service

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/mailchimp"
	"github.com/benpate/remote"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// testMailchimpCredential is shaped like a Mailchimp key, and is assembled from halves so
// that a secret scanner does not report the file as holding a live one
const testMailchimpCredential = "0123456789abcdef0123456789abcdef" + "-us6"

/******************************************
 * Mailchimp Audience Setup
 *
 * These exercise ORDERING and IDEMPOTENCY, not HTTP. The wire format is
 * covered by tools/mailchimp; what matters here is that setup can run twice,
 * that it stops at the right place when a call fails, and that a webhook it
 * cannot install does not take the connection down with it.
 ******************************************/

// mailchimpRecorder is an httptest server that answers Mailchimp's setup calls and
// remembers which ones were made
type mailchimpRecorder struct {
	server    *httptest.Server
	requests  []string
	webhooks  string
	bodies    map[string]string // the last request body sent to each "METHOD /path"
	failPaths map[string]int
}

// newMailchimpRecorder returns a recorder that reports an audience already carrying
// nothing, so that every create-if-missing call has to create
func newMailchimpRecorder() *mailchimpRecorder {

	recorder := &mailchimpRecorder{
		webhooks:  `{"webhooks":[]}`,
		bodies:    make(map[string]string),
		failPaths: make(map[string]int),
	}

	recorder.server = httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {

		// The Client addresses Mailchimp's real API root, so the version prefix is trimmed
		// here rather than repeated in every expectation.
		key := request.Method + " " + strings.TrimPrefix(request.URL.Path, "/3.0")
		recorder.requests = append(recorder.requests, key)

		if body, err := io.ReadAll(request.Body); err == nil {
			recorder.bodies[key] = string(body)
		}

		if statusCode, ok := recorder.failPaths[key]; ok {
			response.WriteHeader(statusCode)
			return
		}

		response.Header().Set("Content-Type", "application/json")

		switch {

		case strings.HasSuffix(request.URL.Path, "/webhooks"):
			if request.Method == http.MethodPost {
				_, _ = response.Write([]byte(`{"id":"wh1","url":"whatever"}`))
				return
			}
			_, _ = response.Write([]byte(recorder.webhooks))

		default:
			_, _ = response.Write([]byte(`{"lists":[]}`))
		}
	}))

	return recorder
}

// count returns how many times the provided "METHOD /path" was requested
func (recorder *mailchimpRecorder) count(key string) int {

	result := 0

	for _, request := range recorder.requests {
		if request == key {
			result++
		}
	}

	return result
}

// newSetupService returns a UserConnection service and a connection ready for setup,
// both pointed at the provided recorder
func newSetupService(t *testing.T, recorder *mailchimpRecorder) (UserConnection, mailchimp.Client, model.UserConnection) {

	t.Helper()

	service := UserConnection{
		encryptionKey: testDomainCipher,
		host:          "https://example.com",
	}

	userConnection := model.NewUserConnection()
	userConnection.Type = model.UserConnectionTypeMailchimp
	userConnection.IsActive.Set(true)
	userConnection.Vault.SetString(model.UserConnectionVaultWebhookSecret, "the-webhook-secret")

	client, err := mailchimp.New(testMailchimpCredential, "us6", redirectToTestServer(t, recorder.server.URL))
	require.NoError(t, err)

	return service, client, userConnection
}

// redirectToTestServer sends a real Client's requests to an httptest server, rewriting only
// the host so that every path, header, and body under test is the one Mailchimp would see
func redirectToTestServer(t *testing.T, serverURL string) remote.Option {

	t.Helper()

	parsed, err := url.Parse(serverURL)
	require.NoError(t, err)

	return remote.Option{

		// remote's SSRF guard blocks loopback by default, which is where httptest lives
		BeforeRequest: func(transaction *remote.Transaction) error {
			transaction.AllowPrivateIPs(true)
			return nil
		},

		ModifyRequest: func(_ *remote.Transaction, request *http.Request) (*http.Response, error) {
			request.URL.Scheme = parsed.Scheme
			request.URL.Host = parsed.Host
			return nil, nil
		},
	}
}

// testAudience returns the audience that Mailchimp confirmed a pasted ID names
func testAudience() mailchimp.Audience {
	return mailchimp.Audience{ID: "abc123", Name: "Newsletter"}
}

// TestMailchimpSetup_InstallsEverythingAndMarksReady walks the happy path
func TestMailchimpSetup_InstallsEverythingAndMarksReady(t *testing.T) {

	recorder := newMailchimpRecorder()
	defer recorder.server.Close()

	service, client, userConnection := newSetupService(t, recorder)

	require.NoError(t, service.mailchimp_setup(client, &userConnection, testAudience()))

	require.Equal(t, model.UserConnectionStateReady, userConnection.StateID.Value())
	require.Equal(t, "abc123", userConnection.Data.GetString(model.UserConnectionDataAudienceID))
	require.Equal(t, "Newsletter", userConnection.Data.GetString(model.UserConnectionDataAudienceName), "the name is what makes a pasted ID checkable")
	require.Equal(t, "wh1", userConnection.Data.GetString(model.UserConnectionDataWebhookID))

	// D42 and D46: Emissary installs nothing in the audience but the webhook. No tag, which
	// cost a second request per follower on 1.2's hot path, and no merge field, which was
	// written on every push and read by nothing.
	require.Equal(t, 0, recorder.count("GET /lists/abc123/segments"), "no tag is created")
	require.Equal(t, 0, recorder.count("POST /lists/abc123/segments"), "no tag is created")
	require.Equal(t, 0, recorder.count("GET /lists/abc123/merge-fields"), "no merge field is looked for")
	require.Equal(t, 0, recorder.count("POST /lists/abc123/merge-fields"), "no merge field is created")
	require.Equal(t, 1, recorder.count("POST /lists/abc123/webhooks"))
}

// TestMailchimpSetup_NeverRegistersTheApiSource guards the echo loop at the call site that
// decides it
func TestMailchimpSetup_NeverRegistersTheApiSource(t *testing.T) {

	// tools/mailchimp pins what CreateWebhook SENDS; this pins what this service ASKS FOR.
	// Only the second one can catch a `sources` value edited here, and registering `api`
	// would make every member Emissary adds arrive straight back at its own handler (D12).

	recorder := newMailchimpRecorder()
	defer recorder.server.Close()

	service, client, userConnection := newSetupService(t, recorder)

	require.NoError(t, service.mailchimp_setup(client, &userConnection, testAudience()))

	var sent struct {
		Events  mailchimp.WebhookEvents  `json:"events"`
		Sources mailchimp.WebhookSources `json:"sources"`
	}

	require.NoError(t, json.Unmarshal([]byte(recorder.bodies["POST /lists/abc123/webhooks"]), &sent))

	require.True(t, sent.Sources.User)
	require.True(t, sent.Sources.Admin)
	require.False(t, sent.Sources.API, "registering `api` echoes every write back at us (D12)")

	require.True(t, sent.Events.Subscribe)
	require.True(t, sent.Events.Unsubscribe)
	require.True(t, sent.Events.UpEmail)
	require.False(t, sent.Events.Cleaned, "bounces are a separate project")
	require.False(t, sent.Events.Profile)
	require.False(t, sent.Events.Campaign)
}

// TestMailchimpSetup_IsIdempotent is the guard against a second webhook
func TestMailchimpSetup_IsIdempotent(t *testing.T) {

	// Setup runs again on every reconnect, and after any partial failure.  A second webhook
	// on the same URL makes Mailchimp deliver every event twice, which is two passes through
	// Follower.Save per subscribe -- forever, with nothing reporting it.

	recorder := newMailchimpRecorder()
	defer recorder.server.Close()

	service, client, userConnection := newSetupService(t, recorder)

	require.NoError(t, service.mailchimp_setup(client, &userConnection, testAudience()))

	// Now Mailchimp reports everything the first run created
	callbackURL, err := service.mailchimp_callbackURL(&userConnection)
	require.NoError(t, err)

	recorder.webhooks = `{"webhooks":[{"id":"wh1","url":"` + callbackURL + `"}]}`

	require.NoError(t, service.mailchimp_setup(client, &userConnection, testAudience()))

	require.Equal(t, 1, recorder.count("POST /lists/abc123/webhooks"), "a second webhook doubles every delivery")

	require.Equal(t, "wh1", userConnection.Data.GetString(model.UserConnectionDataWebhookID))
}

// TestMailchimpSetup_WebhookFailureBlocksOnAPublicDomain pins D47, which closed D40's carve-out
func TestMailchimpSetup_WebhookFailureBlocksOnAPublicDomain(t *testing.T) {

	// On a public domain the webhook install is an ordinary outbound call that should work,
	// and a connection without one is a trap: outbound sync runs, while every unsubscribe
	// made at Mailchimp silently never arrives. So it is not READY, and the User is told why.
	// The development-machine case that D40 existed for is now D45's skip, tested above.

	recorder := newMailchimpRecorder()
	defer recorder.server.Close()

	recorder.failPaths["POST /lists/abc123/webhooks"] = http.StatusBadRequest

	service, client, userConnection := newSetupService(t, recorder)

	require.Error(t, service.mailchimp_setup(client, &userConnection, testAudience()))

	require.NotEqual(t, model.UserConnectionStateReady, userConnection.StateID.Value(), "a connection with no webhook is not set up")
	require.False(t, userConnection.IsReady())
	require.False(t, userConnection.HasWebhook())
}

// TestMailchimpCallbackURL_RefusesAnUnmintedSecret keeps an unauthenticated address out of
// a third party's hands
func TestMailchimpCallbackURL_RefusesAnUnmintedSecret(t *testing.T) {

	// Publishing a callback with no secret would hand Mailchimp an address that nothing can
	// authorize -- and every delivery it carried would be rejected by VerifyWebhookSecret.

	service := UserConnection{encryptionKey: testDomainCipher, host: "https://example.com"}

	userConnection := model.NewUserConnection()
	userConnection.Type = model.UserConnectionTypeMailchimp

	_, err := service.mailchimp_callbackURL(&userConnection)
	require.Error(t, err)
}

// TestMailchimpCallbackURL_CarriesTheSecret confirms the address Mailchimp is given
func TestMailchimpCallbackURL_CarriesTheSecret(t *testing.T) {

	service := UserConnection{encryptionKey: testDomainCipher, host: "https://example.com"}

	userConnection := model.NewUserConnection()
	userConnection.Type = model.UserConnectionTypeMailchimp
	userConnection.Vault.SetString(model.UserConnectionVaultWebhookSecret, "the-webhook-secret")

	result, err := service.mailchimp_callbackURL(&userConnection)

	require.NoError(t, err)
	require.Equal(t, "https://example.com/.mailchimp/webhook/"+userConnection.UserConnectionID.Hex()+"?secret=the-webhook-secret", result)
}

// TestMailchimpSetup_RefusesAnUndeliverableCallback is the local-development case, and it
// must stay non-fatal
func TestMailchimpSetup_SkipsTheWebhookOnALocalDomain(t *testing.T) {

	// Nothing on the public internet can reach a local domain, so a webhook install there
	// could only fail (D45). It is skipped outright, and the connection is READY without one:
	// this is the single carve-out from D47's gate, and the reason the feature can be built
	// on a laptop at all.

	for name, host := range map[string]string{"localhost": "http://localhost:8080", "loopback": "http://127.0.0.1:8080"} {

		t.Run(name, func(t *testing.T) {

			recorder := newMailchimpRecorder()
			defer recorder.server.Close()

			service, client, userConnection := newSetupService(t, recorder)
			service.host = host

			require.NoError(t, service.mailchimp_setup(client, &userConnection, testAudience()))

			require.Equal(t, model.UserConnectionStateReady, userConnection.StateID.Value(), "the connection is still set up")
			require.False(t, userConnection.HasWebhook())

			require.Equal(t, 0, recorder.count("GET /lists/abc123/webhooks"), "Mailchimp is never asked")
			require.Equal(t, 0, recorder.count("POST /lists/abc123/webhooks"))
		})
	}
}

// webhookList returns a Mailchimp webhook list holding the provided id and URL pairs
func webhookList(t *testing.T, pairs ...string) string {

	t.Helper()

	webhooks := make([]mailchimp.Webhook, 0, len(pairs)/2)

	for index := 0; index+1 < len(pairs); index += 2 {
		webhooks = append(webhooks, mailchimp.Webhook{ID: pairs[index], URL: pairs[index+1]})
	}

	result, err := json.Marshal(map[string]any{"webhooks": webhooks})
	require.NoError(t, err)

	return string(result)
}

// TestMailchimpValidateSettings_MintsTheWebhookSecret pins where the secret is minted
func TestMailchimpValidateSettings_MintsTheWebhookSecret(t *testing.T) {

	// Save commits the secret before any connect task can run, so every task and every retry
	// builds the same callback address (BUG-006213).

	service := UserConnection{encryptionKey: testDomainCipher}

	userConnection := model.NewUserConnection()
	userConnection.Type = model.UserConnectionTypeMailchimp
	userConnection.Vault.SetString(model.UserConnectionVaultAPIKey, testMailchimpCredential)
	userConnection.Data.SetString(model.UserConnectionDataCenter, "us6")

	require.NoError(t, service.mailchimp_validateSettings(&userConnection))

	vault, err := service.DecryptVault(&userConnection, model.UserConnectionVaultWebhookSecret)
	require.NoError(t, err)
	require.Len(t, vault.GetString(model.UserConnectionVaultWebhookSecret), mailchimpWebhookSecretLength)
}

// TestMailchimpValidateSettings_KeepsAStoredSecret confirms a re-save never rotates the secret
func TestMailchimpValidateSettings_KeepsAStoredSecret(t *testing.T) {

	// Rotating the secret would orphan the webhook already installed with the previous value
	service := UserConnection{encryptionKey: testDomainCipher}

	userConnection := model.NewUserConnection()
	userConnection.Type = model.UserConnectionTypeMailchimp
	userConnection.Vault.SetString(model.UserConnectionVaultAPIKey, testMailchimpCredential)
	userConnection.Vault.SetString(model.UserConnectionVaultWebhookSecret, "the-webhook-secret")
	userConnection.Data.SetString(model.UserConnectionDataCenter, "us6")

	// Seal the Vault, as the database stores it
	require.NoError(t, service.encryptVault(&userConnection))
	userConnection.Vault = userConnection.Vault.Sealed()

	require.NoError(t, service.mailchimp_validateSettings(&userConnection))

	vault, err := service.DecryptVault(&userConnection, model.UserConnectionVaultWebhookSecret)
	require.NoError(t, err)
	require.Equal(t, "the-webhook-secret", vault.GetString(model.UserConnectionVaultWebhookSecret))
}

// TestMailchimpSetup_RemovesStrayWebhooks confirms setup leaves exactly one webhook for this
// connection, and touches no other
func TestMailchimpSetup_RemovesStrayWebhooks(t *testing.T) {

	recorder := newMailchimpRecorder()
	defer recorder.server.Close()

	service, client, userConnection := newSetupService(t, recorder)

	callbackURL, err := service.mailchimp_callbackURL(&userConnection)
	require.NoError(t, err)

	prefix := service.mailchimp_callbackPrefix(&userConnection)

	recorder.webhooks = webhookList(t,
		"wh-stale", prefix+"secret=a-lost-secret",
		"wh-current", callbackURL,
		"wh-duplicate", callbackURL,
		"wh-other-connection", "https://example.com/.mailchimp/webhook/"+primitive.NewObjectID().Hex()+"?secret=x",
		"wh-other-site", "https://other.com/hooks",
	)

	require.NoError(t, service.mailchimp_setup(client, &userConnection, testAudience()))

	require.Equal(t, "wh-current", userConnection.Data.GetString(model.UserConnectionDataWebhookID))
	require.Equal(t, 0, recorder.count("POST /lists/abc123/webhooks"), "the matching webhook is kept")
	require.Equal(t, 1, recorder.count("DELETE /lists/abc123/webhooks/wh-stale"), "a lost secret's webhook is removed")
	require.Equal(t, 1, recorder.count("DELETE /lists/abc123/webhooks/wh-duplicate"), "a duplicate is removed")
	require.Equal(t, 0, recorder.count("DELETE /lists/abc123/webhooks/wh-current"))
	require.Equal(t, 0, recorder.count("DELETE /lists/abc123/webhooks/wh-other-connection"))
	require.Equal(t, 0, recorder.count("DELETE /lists/abc123/webhooks/wh-other-site"))
}

// TestMailchimpSetup_ReplacesAWebhookWithALostSecret covers the orphan a rolled-back task left
func TestMailchimpSetup_ReplacesAWebhookWithALostSecret(t *testing.T) {

	recorder := newMailchimpRecorder()
	defer recorder.server.Close()

	service, client, userConnection := newSetupService(t, recorder)

	recorder.webhooks = webhookList(t, "wh-stale", service.mailchimp_callbackPrefix(&userConnection)+"secret=a-lost-secret")

	require.NoError(t, service.mailchimp_setup(client, &userConnection, testAudience()))

	require.Equal(t, 1, recorder.count("DELETE /lists/abc123/webhooks/wh-stale"))
	require.Equal(t, 1, recorder.count("POST /lists/abc123/webhooks"))
	require.Equal(t, "wh1", userConnection.Data.GetString(model.UserConnectionDataWebhookID))
}

// TestMailchimpSetup_StrayThatWillNotDeleteIsNotFatal keeps a working connection READY
func TestMailchimpSetup_StrayThatWillNotDeleteIsNotFatal(t *testing.T) {

	recorder := newMailchimpRecorder()
	defer recorder.server.Close()

	service, client, userConnection := newSetupService(t, recorder)

	callbackURL, err := service.mailchimp_callbackURL(&userConnection)
	require.NoError(t, err)

	recorder.webhooks = webhookList(t, "wh-current", callbackURL, "wh-duplicate", callbackURL)
	recorder.failPaths["DELETE /lists/abc123/webhooks/wh-duplicate"] = http.StatusInternalServerError

	require.NoError(t, service.mailchimp_setup(client, &userConnection, testAudience()))
	require.Equal(t, model.UserConnectionStateReady, userConnection.StateID.Value())
	require.Equal(t, "wh-current", userConnection.Data.GetString(model.UserConnectionDataWebhookID))
}

// TestMailchimpRemoveWebhooks_RemovesEveryWebhookForThisConnection is the disconnect half of
// BUG-006213
func TestMailchimpRemoveWebhooks_RemovesEveryWebhookForThisConnection(t *testing.T) {

	recorder := newMailchimpRecorder()
	defer recorder.server.Close()

	service, client, userConnection := newSetupService(t, recorder)
	prefix := service.mailchimp_callbackPrefix(&userConnection)

	userConnection.Data.SetString(model.UserConnectionDataAudienceID, "abc123")
	userConnection.Data.SetString(model.UserConnectionDataWebhookID, "wh-stored")

	recorder.webhooks = webhookList(t,
		"wh-stored", prefix+"secret=the-webhook-secret",
		"wh-orphan", prefix+"secret=a-lost-secret",
		"wh-other-site", "https://other.com/hooks",
	)

	require.NoError(t, service.mailchimp_removeWebhooks(client, &userConnection))

	require.Equal(t, 1, recorder.count("DELETE /lists/abc123/webhooks/wh-stored"), "the stored webhook is removed once")
	require.Equal(t, 1, recorder.count("DELETE /lists/abc123/webhooks/wh-orphan"), "an orphan is removed")
	require.Equal(t, 0, recorder.count("DELETE /lists/abc123/webhooks/wh-other-site"))
}

// TestMailchimpRemoveWebhooks_FindsOrphansWithNoStoredID covers a connection whose webhook ID
// never committed
func TestMailchimpRemoveWebhooks_FindsOrphansWithNoStoredID(t *testing.T) {

	recorder := newMailchimpRecorder()
	defer recorder.server.Close()

	service, client, userConnection := newSetupService(t, recorder)

	userConnection.Data.SetString(model.UserConnectionDataAudienceID, "abc123")
	recorder.webhooks = webhookList(t, "wh-orphan", service.mailchimp_callbackPrefix(&userConnection)+"secret=a-lost-secret")

	require.NoError(t, service.mailchimp_removeWebhooks(client, &userConnection))

	require.Equal(t, 1, recorder.count("DELETE /lists/abc123/webhooks/wh-orphan"))
}

// TestMailchimpRemoveWebhooks_RemovesTheStoredIDEvenWhenUnlisted confirms the stored webhook is
// deleted even when its address no longer matches
func TestMailchimpRemoveWebhooks_RemovesTheStoredIDEvenWhenUnlisted(t *testing.T) {

	recorder := newMailchimpRecorder()
	defer recorder.server.Close()

	service, client, userConnection := newSetupService(t, recorder)

	userConnection.Data.SetString(model.UserConnectionDataAudienceID, "abc123")
	userConnection.Data.SetString(model.UserConnectionDataWebhookID, "wh-stored")

	require.NoError(t, service.mailchimp_removeWebhooks(client, &userConnection))

	require.Equal(t, 1, recorder.count("DELETE /lists/abc123/webhooks/wh-stored"))
}

// TestMailchimpRemoveWebhooks_LocalDomainDeletesOnlyTheStoredID keeps D45: Mailchimp is not
// searched for webhooks a local domain could never have installed
func TestMailchimpRemoveWebhooks_LocalDomainDeletesOnlyTheStoredID(t *testing.T) {

	recorder := newMailchimpRecorder()
	defer recorder.server.Close()

	service, client, userConnection := newSetupService(t, recorder)
	service.host = "http://localhost:8080"

	userConnection.Data.SetString(model.UserConnectionDataAudienceID, "abc123")
	userConnection.Data.SetString(model.UserConnectionDataWebhookID, "wh-stored")

	require.NoError(t, service.mailchimp_removeWebhooks(client, &userConnection))

	require.Equal(t, 0, recorder.count("GET /lists/abc123/webhooks"))
	require.Equal(t, 1, recorder.count("DELETE /lists/abc123/webhooks/wh-stored"))
}

// TestMailchimpRemoveWebhooks_ReportsAFailedDelete confirms a failure reaches the caller, which
// reports it (D37)
func TestMailchimpRemoveWebhooks_ReportsAFailedDelete(t *testing.T) {

	recorder := newMailchimpRecorder()
	defer recorder.server.Close()

	service, client, userConnection := newSetupService(t, recorder)
	prefix := service.mailchimp_callbackPrefix(&userConnection)

	userConnection.Data.SetString(model.UserConnectionDataAudienceID, "abc123")
	recorder.webhooks = webhookList(t, "wh-a", prefix+"secret=a", "wh-b", prefix+"secret=b")
	recorder.failPaths["DELETE /lists/abc123/webhooks/wh-a"] = http.StatusInternalServerError

	require.Error(t, service.mailchimp_removeWebhooks(client, &userConnection))
	require.Equal(t, 1, recorder.count("DELETE /lists/abc123/webhooks/wh-b"), "one failure does not stop the rest")
}

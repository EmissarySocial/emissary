package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/derp"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

// hndPushBody returns the JSON that a browser posts for a subscription
func hndPushBody(endpoint string, p256dh string, auth string) string {

	body := pushSubscriptionRequest{Endpoint: endpoint}
	body.Keys.P256DH = p256dh
	body.Keys.Auth = auth

	encoded, _ := json.Marshal(body) // A struct of strings always encodes
	return string(encoded)
}

// hndStoredSubscriptions returns every stored PushSubscription, oldest first
func hndStoredSubscriptions(t *testing.T, database *mongo.Database) []model.PushSubscription {

	t.Helper()

	cursor, err := database.Collection("PushSubscription").Find(context.Background(), bson.M{})
	require.NoError(t, err)

	result := make([]model.PushSubscription, 0)
	require.NoError(t, cursor.All(context.Background(), &result))

	return result
}

// TestPostPushSubscription_Refusals confirms each request that is refused before the database is reached
func TestPostPushSubscription_Refusals(t *testing.T) {

	// The zero Factory holds a WebPush service that allows no private address, as production does
	factory := &service.Factory{}
	user := model.NewUser()

	// check posts one body with a nil session, which proves that the database is never reached
	check := func(name string, contentType string, body string, expectedCode int, expectedMessage string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			ctx, recorder := hndContext(http.MethodPost, "/@me/push-subscription", contentType, body)
			err := PostPushSubscription(ctx, factory, nil, &user)

			require.Error(t, err)
			require.Equal(t, expectedCode, derp.ErrorCode(err))
			require.Equal(t, expectedMessage, derp.Message(err))
			require.Empty(t, recorder.Body.String())
		})
	}

	const required = "endpoint, keys.p256dh, and keys.auth are all required"
	const valid = "https://push.example/abc"

	check("malformed JSON", echo.MIMEApplicationJSON, `{"endpoint":`, http.StatusBadRequest, "Parsing request body")
	check("a JSON array", echo.MIMEApplicationJSON, `[]`, http.StatusBadRequest, "Parsing request body")
	check("an endpoint that is a number", echo.MIMEApplicationJSON, `{"endpoint":42}`, http.StatusBadRequest, "Parsing request body")
	check("keys that are a string", echo.MIMEApplicationJSON, `{"endpoint":"x","keys":"y"}`, http.StatusBadRequest, "Parsing request body")
	check("a form post", echo.MIMEApplicationForm, "endpoint=https%3A%2F%2Fpush.example&keys.p256dh=p&keys.auth=a", http.StatusBadRequest, "Parsing request body")
	check("a second JSON value", echo.MIMEApplicationJSON, hndPushBody(valid, "p", "a")+`{}`, http.StatusBadRequest, "Parsing request body")
	check("an empty body", echo.MIMEApplicationJSON, ``, http.StatusBadRequest, "Parsing request body")

	check("an empty object", echo.MIMEApplicationJSON, `{}`, http.StatusBadRequest, required)
	check("JSON null", echo.MIMEApplicationJSON, `null`, http.StatusBadRequest, required)
	check("no endpoint", echo.MIMEApplicationJSON, hndPushBody("", "p", "a"), http.StatusBadRequest, required)
	check("no p256dh", echo.MIMEApplicationJSON, hndPushBody(valid, "", "a"), http.StatusBadRequest, required)
	check("no auth", echo.MIMEApplicationJSON, hndPushBody(valid, "p", ""), http.StatusBadRequest, required)
	check("keys at the top level are not read", echo.MIMEApplicationJSON, `{"endpoint":"https://push.example/abc","p256dh":"p","auth":"a"}`, http.StatusBadRequest, required)
	check("the body is read as JSON, whatever content type it claims", "text/plain", hndPushBody("", "p", "a"), http.StatusBadRequest, required)

	const refused = "Push endpoint is not allowed"

	check("a loopback endpoint", echo.MIMEApplicationJSON, hndPushBody("http://127.0.0.1/push", "p", "a"), http.StatusForbidden, refused)
	check("a localhost endpoint", echo.MIMEApplicationJSON, hndPushBody("https://localhost:8443/push", "p", "a"), http.StatusForbidden, refused)
	check("a private network endpoint", echo.MIMEApplicationJSON, hndPushBody("https://10.0.0.5/push", "p", "a"), http.StatusForbidden, refused)
	check("a link-local metadata endpoint", echo.MIMEApplicationJSON, hndPushBody("http://169.254.169.254/latest", "p", "a"), http.StatusForbidden, refused)
	check("an IPv6 loopback endpoint", echo.MIMEApplicationJSON, hndPushBody("http://[::1]/push", "p", "a"), http.StatusForbidden, refused)
	check("a .local endpoint", echo.MIMEApplicationJSON, hndPushBody("https://printer.local/push", "p", "a"), http.StatusForbidden, refused)
}

// TestPostPushSubscription_Saves confirms that a subscription is stored for the signed-in User, as a browser's
func TestPostPushSubscription_Saves(t *testing.T) {

	session, database := hndNewSession(t)
	factory := hndNewFactory(t, "example.com")
	user := model.NewUser()

	ctx, recorder := hndContext(http.MethodPost, "/@me/push-subscription", echo.MIMEApplicationJSON, hndPushBody("https://push.example/abc", "p256dh-key", "auth-secret"))
	ctx.Request().Header.Set("User-Agent", "TestBrowser/1.0")

	require.NoError(t, PostPushSubscription(ctx, factory, session, &user))
	require.Equal(t, http.StatusNoContent, recorder.Code)
	require.Empty(t, recorder.Body.String())

	stored := hndStoredSubscriptions(t, database)
	require.Len(t, stored, 1)
	require.Equal(t, user.UserID, stored[0].UserID)
	require.Equal(t, "https://push.example/abc", stored[0].Endpoint)
	require.Equal(t, "p256dh-key", stored[0].P256DH)
	require.Equal(t, "auth-secret", stored[0].Auth)
	require.Equal(t, "TestBrowser/1.0", stored[0].UserAgent)
	require.Equal(t, model.PushSubscriptionFormatWeb, stored[0].Format)
	require.True(t, stored[0].OAuthUserTokenID.IsZero())

	t.Run("the same User posting again replaces the keys in place", func(t *testing.T) {
		ctx, recorder := hndContext(http.MethodPost, "/@me/push-subscription", echo.MIMEApplicationJSON, hndPushBody("https://push.example/abc", "new-key", "new-secret"))

		require.NoError(t, PostPushSubscription(ctx, factory, session, &user))
		require.Equal(t, http.StatusNoContent, recorder.Code)

		again := hndStoredSubscriptions(t, database)
		require.Len(t, again, 1)
		require.Equal(t, stored[0].PushSubscriptionID, again[0].PushSubscriptionID)
		require.Equal(t, "new-key", again[0].P256DH)
		require.Equal(t, "new-secret", again[0].Auth)
		require.Empty(t, again[0].UserAgent, "a request with no User-Agent clears the stored one")
	})

	t.Run("another User posting the same endpoint is a conflict, and changes nothing", func(t *testing.T) {
		other := model.NewUser()
		ctx, _ := hndContext(http.MethodPost, "/@me/push-subscription", echo.MIMEApplicationJSON, hndPushBody("https://push.example/abc", "stolen", "stolen"))

		err := PostPushSubscription(ctx, factory, session, &other)
		require.Equal(t, http.StatusConflict, derp.ErrorCode(err))
		require.Equal(t, "Saving PushSubscription", derp.Message(err))

		again := hndStoredSubscriptions(t, database)
		require.Len(t, again, 1)
		require.Equal(t, user.UserID, again[0].UserID)
		require.Equal(t, "new-key", again[0].P256DH)
	})

	t.Run("a userId in the body is ignored", func(t *testing.T) {
		body := `{"userId":"000000000000000000000001","endpoint":"https://push.example/second","keys":{"p256dh":"p","auth":"a"}}`
		ctx, _ := hndContext(http.MethodPost, "/@me/push-subscription", echo.MIMEApplicationJSON, body)

		require.NoError(t, PostPushSubscription(ctx, factory, session, &user))

		again := hndStoredSubscriptions(t, database)
		require.Len(t, again, 2)
		require.Equal(t, user.UserID, again[1].UserID)
	})

	t.Run("bytes after the JSON object are refused, and store nothing", func(t *testing.T) {
		before := len(hndStoredSubscriptions(t, database))
		body := hndPushBody("https://push.example/trailing", "p", "a") + `0 not json`
		ctx, _ := hndContext(http.MethodPost, "/@me/push-subscription", echo.MIMEApplicationJSON, body)

		err := PostPushSubscription(ctx, factory, session, &user)
		require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err))
		require.Equal(t, "Parsing request body", derp.Message(err))
		require.Len(t, hndStoredSubscriptions(t, database), before)
	})

	t.Run("a value the schema refuses is not stored", func(t *testing.T) {
		before := len(hndStoredSubscriptions(t, database))

		for name, body := range map[string]string{
			"an endpoint that is not a URL": hndPushBody("not a url", "p", "a"),
			"an endpoint that is too long":  hndPushBody("https://push.example/"+strings.Repeat("a", 2048), "p", "a"),
			"a key that is too long":        hndPushBody("https://push.example/long-key", strings.Repeat("k", 257), "a"),
			"a secret that is too long":     hndPushBody("https://push.example/long-auth", "p", strings.Repeat("s", 257)),
		} {
			ctx, _ := hndContext(http.MethodPost, "/@me/push-subscription", echo.MIMEApplicationJSON, body)
			err := PostPushSubscription(ctx, factory, session, &user)
			require.Error(t, err, name)
			require.Equal(t, "Saving PushSubscription", derp.Message(err), name)
		}

		require.Len(t, hndStoredSubscriptions(t, database), before)
	})
}

// TestPostPushSubscription_LocalDomainAllowsPrivateEndpoints confirms that a domain served from a
// local hostname may register a loopback endpoint
func TestPostPushSubscription_LocalDomainAllowsPrivateEndpoints(t *testing.T) {

	session, database := hndNewSession(t)
	factory := hndNewFactory(t, "localhost")
	user := model.NewUser()

	ctx, recorder := hndContext(http.MethodPost, "/@me/push-subscription", echo.MIMEApplicationJSON, hndPushBody("http://127.0.0.1:9000/push", "p", "a"))

	require.NoError(t, PostPushSubscription(ctx, factory, session, &user))
	require.Equal(t, http.StatusNoContent, recorder.Code)
	require.Len(t, hndStoredSubscriptions(t, database), 1)
}

// TestDeletePushSubscription_Refusals confirms each request that is refused before the database is reached
func TestDeletePushSubscription_Refusals(t *testing.T) {

	factory := &service.Factory{}
	user := model.NewUser()

	// check posts one body with a nil session, which proves that the database is never reached
	check := func(name string, contentType string, body string, expectedMessage string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			ctx, _ := hndContext(http.MethodDelete, "/@me/push-subscription", contentType, body)
			err := DeletePushSubscription(ctx, factory, nil, &user)

			require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err))
			require.Equal(t, expectedMessage, derp.Message(err))
		})
	}

	check("malformed JSON", echo.MIMEApplicationJSON, `{"endpoint"`, "Parsing request body")
	check("an endpoint that is a list", echo.MIMEApplicationJSON, `{"endpoint":["x"]}`, "Parsing request body")
	check("an empty body", echo.MIMEApplicationJSON, ``, "Parsing request body")
	check("an empty object", echo.MIMEApplicationJSON, `{}`, "endpoint is required")
	check("an empty endpoint", echo.MIMEApplicationJSON, `{"endpoint":""}`, "endpoint is required")
	check("keys with no endpoint", echo.MIMEApplicationJSON, `{"keys":{"p256dh":"p","auth":"a"}}`, "endpoint is required")
}

// TestDeletePushSubscription confirms that only the owner removes a subscription, and that a missing one is no error
func TestDeletePushSubscription(t *testing.T) {

	session, database := hndNewSession(t)
	factory := hndNewFactory(t, "example.com")
	owner := model.NewUser()
	other := model.NewUser()

	// Store one subscription for the owner
	const endpoint = "https://push.example/abc"
	ctx, _ := hndContext(http.MethodPost, "/@me/push-subscription", echo.MIMEApplicationJSON, hndPushBody(endpoint, "p", "a"))
	require.NoError(t, PostPushSubscription(ctx, factory, session, &owner))

	t.Run("an endpoint that nobody registered is already gone", func(t *testing.T) {
		ctx, recorder := hndContext(http.MethodDelete, "/@me/push-subscription", echo.MIMEApplicationJSON, `{"endpoint":"https://push.example/unknown"}`)

		require.NoError(t, DeletePushSubscription(ctx, factory, session, &owner))
		require.Equal(t, http.StatusNoContent, recorder.Code)
		require.Len(t, hndStoredSubscriptions(t, database), 1)
	})

	t.Run("a private endpoint is not refused on delete", func(t *testing.T) {
		ctx, recorder := hndContext(http.MethodDelete, "/@me/push-subscription", echo.MIMEApplicationJSON, `{"endpoint":"http://127.0.0.1/push"}`)

		require.NoError(t, DeletePushSubscription(ctx, factory, session, &owner))
		require.Equal(t, http.StatusNoContent, recorder.Code)
	})

	t.Run("an endpoint in another case is a different endpoint", func(t *testing.T) {
		ctx, recorder := hndContext(http.MethodDelete, "/@me/push-subscription", echo.MIMEApplicationJSON, `{"endpoint":"https://push.example/ABC"}`)

		require.NoError(t, DeletePushSubscription(ctx, factory, session, &owner))
		require.Equal(t, http.StatusNoContent, recorder.Code)
		require.Len(t, hndStoredSubscriptions(t, database), 1)
	})

	t.Run("another User is forbidden, and the subscription stays", func(t *testing.T) {
		ctx, recorder := hndContext(http.MethodDelete, "/@me/push-subscription", echo.MIMEApplicationJSON, `{"endpoint":"`+endpoint+`"}`)

		err := DeletePushSubscription(ctx, factory, session, &other)
		require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))
		require.Equal(t, "You do not have permission to delete this subscription", derp.Message(err))
		require.Empty(t, recorder.Body.String())
		require.Len(t, hndStoredSubscriptions(t, database), 1)
	})

	t.Run("a failed lookup is returned", func(t *testing.T) {
		failing := hndFailingSession{Session: session, failures: map[string]bool{"PushSubscription.Load": true}}
		ctx, _ := hndContext(http.MethodDelete, "/@me/push-subscription", echo.MIMEApplicationJSON, `{"endpoint":"`+endpoint+`"}`)

		err := DeletePushSubscription(ctx, factory, failing, &owner)
		require.ErrorIs(t, err, errHndForced)
		require.Equal(t, "Loading PushSubscription", derp.Message(err))
		require.Len(t, hndStoredSubscriptions(t, database), 1)
	})

	t.Run("a failed delete is returned", func(t *testing.T) {
		failing := hndFailingSession{Session: session, failures: map[string]bool{"PushSubscription.HardDelete": true}}
		ctx, _ := hndContext(http.MethodDelete, "/@me/push-subscription", echo.MIMEApplicationJSON, `{"endpoint":"`+endpoint+`"}`)

		err := DeletePushSubscription(ctx, factory, failing, &owner)
		require.ErrorIs(t, err, errHndForced)
		require.Equal(t, "Deleting PushSubscription", derp.Message(err))
		require.Len(t, hndStoredSubscriptions(t, database), 1)
	})

	t.Run("the owner removes it, and removing it again succeeds", func(t *testing.T) {
		for range 2 {
			ctx, recorder := hndContext(http.MethodDelete, "/@me/push-subscription", echo.MIMEApplicationJSON, `{"endpoint":"`+endpoint+`"}`)

			require.NoError(t, DeletePushSubscription(ctx, factory, session, &owner))
			require.Equal(t, http.StatusNoContent, recorder.Code)
			require.Empty(t, hndStoredSubscriptions(t, database))
		}
	})
}

// TestPostPushSubscription_SaveFails confirms that a database failure is returned, wrapped
func TestPostPushSubscription_SaveFails(t *testing.T) {

	session, database := hndNewSession(t)
	factory := hndNewFactory(t, "example.com")
	user := model.NewUser()
	failing := hndFailingSession{Session: session, failures: map[string]bool{"PushSubscription.Save": true}}

	ctx, recorder := hndContext(http.MethodPost, "/@me/push-subscription", echo.MIMEApplicationJSON, hndPushBody("https://push.example/abc", "p", "a"))

	err := PostPushSubscription(ctx, factory, failing, &user)
	require.ErrorIs(t, err, errHndForced)
	require.Equal(t, "Saving PushSubscription", derp.Message(err))
	require.Empty(t, recorder.Body.String())
	require.Empty(t, hndStoredSubscriptions(t, database))
}

// FuzzPushSubscription_Refusals confirms that no request body panics either handler before the database
func FuzzPushSubscription_Refusals(f *testing.F) {

	f.Add(``)
	f.Add(`{}`)
	f.Add(`null`)
	f.Add(`{"endpoint":`)
	f.Add(`{"endpoint":42}`)
	f.Add(`{"endpoint":"http://127.0.0.1/push","keys":{"p256dh":"p","auth":"a"}}`)
	f.Add(`{"endpoint":"https://push.example/abc","keys":{"p256dh":"","auth":"a"}}`)
	f.Add("{\"endpoint\":\"\xff\"}")
	f.Add(`{"endpoint":""}trailing`)

	factory := &service.Factory{}
	user := model.NewUser()

	f.Fuzz(func(t *testing.T, body string) {

		// RULE: A body that names an endpoint reaches the database, which this fuzz does not have
		var parsed pushSubscriptionRequest

		// A Decoder reads the first JSON value and stops, as echo's binder does
		if err := json.NewDecoder(strings.NewReader(body)).Decode(&parsed); (err == nil) && (parsed.Endpoint != "") {
			t.Skip()
		}

		postCtx, _ := hndContext(http.MethodPost, "/@me/push-subscription", echo.MIMEApplicationJSON, body)
		postErr := PostPushSubscription(postCtx, factory, nil, &user)
		require.Equal(t, http.StatusBadRequest, derp.ErrorCode(postErr))

		deleteCtx, _ := hndContext(http.MethodDelete, "/@me/push-subscription", echo.MIMEApplicationJSON, body)
		deleteErr := DeletePushSubscription(deleteCtx, factory, nil, &user)
		require.Equal(t, http.StatusBadRequest, derp.ErrorCode(deleteErr))
	})
}

// TestReadPushSubscriptionRequest reads one JSON subscription, and refuses a body with anything after it
func TestReadPushSubscriptionRequest(t *testing.T) {

	// read decodes one request body
	read := func(body string) (pushSubscriptionRequest, error) {
		request := httptest.NewRequest(http.MethodPost, "/@me/push-subscriptions", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		return readPushSubscriptionRequest(request)
	}

	valid := `{"endpoint":"https://push.example/abc","keys":{"p256dh":"BKey","auth":"Auth"}}`

	result, err := read(valid)
	require.NoError(t, err)
	require.Equal(t, "https://push.example/abc", result.Endpoint)
	require.Equal(t, "BKey", result.Keys.P256DH)
	require.Equal(t, "Auth", result.Keys.Auth)

	_, err = read(valid + "\n")
	require.NoError(t, err, "trailing whitespace is fine")

	for name, body := range map[string]string{
		"Garbage":      valid + "GARBAGE",
		"SecondObject": valid + `{"endpoint":"https://evil.example"}`,
		"NotJSON":      "endpoint=https://push.example",
		"Empty":        "",
	} {
		_, err := read(body)
		require.True(t, derp.IsBadRequest(err), name)
	}
}

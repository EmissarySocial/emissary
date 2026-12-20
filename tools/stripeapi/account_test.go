package stripeapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
	"github.com/stripe/stripe-go/v78"
)

// TestAccountIsReady confirms that an account is ready only once Stripe has its details and lets it charge
func TestAccountIsReady(t *testing.T) {

	require.False(t, AccountIsReady(stripe.Account{}))
	require.False(t, AccountIsReady(stripe.Account{DetailsSubmitted: true}), "submitted, but not yet allowed to charge")
	require.False(t, AccountIsReady(stripe.Account{ChargesEnabled: true}), "allowed to charge, but onboarding unfinished")
	require.True(t, AccountIsReady(stripe.Account{DetailsSubmitted: true, ChargesEnabled: true}))
}

// recordedRequest is the one request a fake Stripe received
type recordedRequest struct {
	method         string
	path           string
	contentType    string
	version        string
	idempotencyKey string
	authorization  string
	body           []byte
}

// newFakeStripe returns a client pointed at a fake Stripe that answers every request with status and body,
// and the request it last received
func newFakeStripe(t *testing.T, status int, body string) (client, *recordedRequest) {

	t.Helper()

	received := &recordedRequest{}

	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {

		requestBody, err := io.ReadAll(request.Body)
		require.NoError(t, err)

		*received = recordedRequest{
			method:         request.Method,
			path:           request.URL.Path,
			contentType:    request.Header.Get("Content-Type"),
			version:        request.Header.Get("Stripe-Version"),
			idempotencyKey: request.Header.Get("Idempotency-Key"),
			authorization:  request.Header.Get("Authorization"),
			body:           requestBody,
		}

		response.Header().Set("Content-Type", "application/json")
		response.WriteHeader(status)
		_, _ = response.Write([]byte(body)) // A failed write fails the test's own assertions
	}))

	t.Cleanup(server.Close)

	return client{base: server.URL, allowPrivateIPs: true}, received
}

// decodeJSON decodes a recorded request body
func decodeJSON(t *testing.T, body []byte) mapof.Any {

	t.Helper()

	result := mapof.NewAny()
	require.NoError(t, json.Unmarshal(body, &result))
	return result
}

// TestAccountCreateV2 confirms that an Accounts v2 account is created as JSON, in the pinned v2 version,
// with the same responsibilities as the v1 call
func TestAccountCreateV2(t *testing.T) {

	fake, received := newFakeStripe(t, http.StatusOK, `{"id":"acct_v2","object":"v2.core.account","created":"2026-12-19T00:00:00.000Z"}`)

	accountID, err := fake.accountCreateV2("rk_test_platform", "merchantAccount-123-v2")
	require.NoError(t, err)
	require.Equal(t, "acct_v2", accountID)

	require.Equal(t, http.MethodPost, received.method)
	require.Equal(t, "/v2/core/accounts", received.path)
	require.Contains(t, received.contentType, "application/json")
	require.Equal(t, apiVersionV2, received.version)
	require.Equal(t, "merchantAccount-123-v2", received.idempotencyKey)
	require.Equal(t, "Bearer rk_test_platform", received.authorization)

	body := decodeJSON(t, received.body)
	require.Equal(t, "full", body.GetString("dashboard"))
	require.Equal(t, mapof.Any{
		"merchant": map[string]any{
			"capabilities": map[string]any{
				"card_payments": map[string]any{"requested": true},
			},
		},
	}, body.GetMap("configuration"))
	require.Equal(t, mapof.Any{
		"responsibilities": map[string]any{
			"fees_collector":   "stripe",
			"losses_collector": "stripe",
		},
	}, body.GetMap("defaults"))
}

// TestAccountCreateV2_Blocked confirms that a platform Stripe keeps off Accounts v2 is recognized,
// and that Stripe's reason survives in the error
func TestAccountCreateV2_Blocked(t *testing.T) {

	for _, code := range []string{"accounts_v2_access_blocked", "non_connect_platform_accounts_v2_access_blocked"} {

		fake, _ := newFakeStripe(t, http.StatusBadRequest, `{"error":{"type":"invalid_request_error","code":"`+code+`","message":"Accounts v2 is not enabled for your merchant."}}`)

		_, err := fake.accountCreateV2("rk_test_platform", "merchantAccount-123-v2")
		require.Error(t, err)
		require.True(t, IsAccountsV2Blocked(err), code)
		require.Equal(t, code, ErrorCode(err))
		require.True(t, derp.IsServerError(err), "Stripe refusing the site's request is the site's failure, not the visitor's")
	}
}

// TestAccountCreate_KeepsStripesReason confirms that a v1 refusal carries Stripe's message and code,
// which the error log once lost (BUG-006258)
func TestAccountCreate_KeepsStripesReason(t *testing.T) {

	const message = "Stripe no longer recommends Accounts v1 for new Connect integrations. Create connected accounts with POST /v2/core/accounts instead."

	fake, received := newFakeStripe(t, http.StatusBadRequest, `{"error":{"type":"invalid_request_error","message":"`+message+`"}}`)

	_, err := fake.accountCreate("rk_test_platform", "merchantAccount-123-v1-0")
	require.Error(t, err)
	require.Equal(t, "/v1/accounts", received.path)
	require.Equal(t, "merchantAccount-123-v1-0", received.idempotencyKey)

	var apiError APIError
	require.True(t, errors.As(err, &apiError))
	require.Equal(t, message, apiError.Message)
	require.Equal(t, "invalid_request_error", apiError.Type)
	require.Equal(t, http.StatusBadRequest, apiError.StatusCode)
	require.False(t, IsAccountsV2Blocked(err))
	require.True(t, derp.IsServerError(err))
}

// TestAccount_AnswerWithoutAReason confirms that an answer that is not Stripe's error shape still fails,
// with no Stripe code
func TestAccount_AnswerWithoutAReason(t *testing.T) {

	fake, _ := newFakeStripe(t, http.StatusBadGateway, `{}`)

	_, err := fake.account("rk_test_platform", "acct_123")
	require.Error(t, err)
	require.Empty(t, ErrorCode(err))
	require.False(t, IsAccountsV2Blocked(err))
	require.True(t, derp.IsServerError(err))
}

// TestAccountLinkCreateV2 confirms that an Accounts v2 account gets its onboarding link from the v2 API
func TestAccountLinkCreateV2(t *testing.T) {

	fake, received := newFakeStripe(t, http.StatusOK, `{"object":"v2.core.account_link","url":"https://accounts.stripe.com/r/acct_v2","expires_at":"2026-12-19T00:10:00.000Z"}`)

	linkURL, err := fake.accountLinkCreateV2("rk_test_platform", "acct_v2", "https://shop.example.com/refresh", "https://shop.example.com/return")
	require.NoError(t, err)
	require.Equal(t, "https://accounts.stripe.com/r/acct_v2", linkURL)

	require.Equal(t, "/v2/core/account_links", received.path)
	require.Equal(t, apiVersionV2, received.version)
	require.Contains(t, received.contentType, "application/json")
	require.Equal(t, mapof.Any{
		"account": "acct_v2",
		"use_case": map[string]any{
			"type": "account_onboarding",
			"account_onboarding": map[string]any{
				"refresh_url": "https://shop.example.com/refresh",
				"return_url":  "https://shop.example.com/return",
			},
		},
	}, decodeJSON(t, received.body))
}

// TestAccountLinkCreate_V1 confirms that an Accounts v1 account still gets its link from the v1 API
func TestAccountLinkCreate_V1(t *testing.T) {

	fake, received := newFakeStripe(t, http.StatusOK, `{"object":"account_link","url":"https://connect.stripe.com/setup/s/acct_v1"}`)

	accountLink, err := fake.accountLinkCreate("rk_test_platform", "acct_v1", "https://shop.example.com/refresh", "https://shop.example.com/return")
	require.NoError(t, err)
	require.Equal(t, "https://connect.stripe.com/setup/s/acct_v1", accountLink.URL)
	require.Equal(t, "/v1/account_links", received.path)
	require.Equal(t, stripe.APIVersion, received.version)
}

// TestClientEndpoint confirms that a zero-value client calls the real Stripe API
func TestClientEndpoint(t *testing.T) {
	require.Equal(t, "https://api.stripe.com/v1/accounts", client{}.endpoint("/v1/accounts"))
	require.Equal(t, "https://api.stripe.com/v1/accounts", production.endpoint("/v1/accounts"))
}

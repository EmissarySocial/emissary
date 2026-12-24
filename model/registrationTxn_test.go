package model

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/benpate/rosetta/mapof"
	"github.com/golang-jwt/jwt/v5"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// validRegistrationTxn returns a transaction that passes IsValid, carrying every optional field
func validRegistrationTxn() RegistrationTxn {

	result := NewRegistrationTxn()
	result.DisplayName = "Ada Lovelace"
	result.EmailAddress = "ada@example.com"
	result.Username = "ada"
	result.StateID = "default"
	result.InboxTemplate = "user-inbox"
	result.OutboxTemplate = "user-outbox"
	result.AddGroups = "members"
	result.RemoveGroups = "guests"
	result.Secret = "open-sesame"

	return result
}

// TestRegistrationTxn_ClaimsCarryNoSecret pins every claim a welcome token carries. Anyone who
// holds the link can read them, so the invite code never goes in (BUG-006027)
func TestRegistrationTxn_ClaimsCarryNoSecret(t *testing.T) {

	txn := validRegistrationTxn()
	claims := txn.Claims()

	keys := make([]string, 0, len(claims))
	for key := range claims {
		keys = append(keys, key)
	}

	require.ElementsMatch(t, []string{
		"userId", "displayName", "emailAddress", "username", "iat", "exp",
		"stateId", "inboxTemplate", "outboxTemplate", "addGroups", "removeGroups",
	}, keys)

	for key, value := range claims {
		require.NotContains(t, fmt.Sprint(value), "open-sesame", "claim %q carries the secret", key)
	}
}

// TestRegistrationTxn_ClaimsOmitEmptyOptionalFields pins the six claims that every token carries
func TestRegistrationTxn_ClaimsOmitEmptyOptionalFields(t *testing.T) {

	txn := NewRegistrationTxn()
	claims := txn.Claims()

	require.Len(t, claims, 6)
	require.Equal(t, txn.UserID, claims["userId"])
	require.Equal(t, "", claims["displayName"])

	issuedAt, isInt := claims["iat"].(int64)
	require.True(t, isInt)

	expires, isInt := claims["exp"].(int64)
	require.True(t, isInt)
	require.Equal(t, int64(24*60*60), expires-issuedAt, "a welcome token lasts 24 hours")
}

// TestRegistrationTxn_PostedFormCannotReachTheClaims binds a registration POST the way PostRegister
// does. The invite code still reaches the transaction, where the POST checks it, and neither it nor
// a posted password reaches the token
func TestRegistrationTxn_PostedFormCannotReachTheClaims(t *testing.T) {

	posted := url.Values{
		"displayName":  {"Ada Lovelace"},
		"emailAddress": {"ada@example.com"},
		"username":     {"ada"},
		"password":     {"correct-horse-battery-staple"},
		"secret":       {"open-sesame"},
	}

	request := httptest.NewRequest(http.MethodPost, "/register", strings.NewReader(posted.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	ctx := echo.New().NewContext(request, httptest.NewRecorder())

	txn := NewRegistrationTxn()
	require.NoError(t, ctx.Bind(&txn))
	require.Equal(t, "open-sesame", txn.Secret)

	for key, value := range txn.Claims() {
		require.NotContains(t, fmt.Sprint(value), "correct-horse-battery-staple", "claim %q carries the password", key)
		require.NotContains(t, fmt.Sprint(value), "open-sesame", "claim %q carries the secret", key)
	}
}

// TestRegistrationTxn_RequestCannotChooseUserID binds a registration POST in every body format
// echo reads. The UserID becomes a group ID, so only NewRegistrationTxn may set it (BUG-006285)
func TestRegistrationTxn_RequestCannotChooseUserID(t *testing.T) {

	const chosen = "ffffffffffffffffffffffff"

	check := func(name, contentType, body string) {
		request := httptest.NewRequest(http.MethodPost, "/register?userId="+chosen+"&-="+chosen, strings.NewReader(body))
		request.Header.Set("Content-Type", contentType)
		ctx := echo.New().NewContext(request, httptest.NewRecorder())

		txn := NewRegistrationTxn()
		minted := txn.UserID

		require.NoError(t, ctx.Bind(&txn), name)
		require.Equal(t, "ada", txn.Username, "%s: the body was not bound", name)
		require.Equal(t, minted, txn.UserID, name)
	}

	check("json userId", "application/json", `{"username":"ada","userId":"`+chosen+`"}`)
	check("json UserID", "application/json", `{"username":"ada","UserID":"`+chosen+`"}`)
	check("json dash", "application/json", `{"username":"ada","-":"`+chosen+`"}`)
	check("form userId", "application/x-www-form-urlencoded", "username=ada&userId="+chosen)
	check("form UserID", "application/x-www-form-urlencoded", "username=ada&UserID="+chosen)
	check("form dash", "application/x-www-form-urlencoded", "username=ada&-="+chosen)

	// Multipart bodies use the form tags too
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	require.NoError(t, writer.WriteField("username", "ada"))
	require.NoError(t, writer.WriteField("-", chosen))
	require.NoError(t, writer.WriteField("userId", chosen))
	require.NoError(t, writer.Close())
	check("multipart", writer.FormDataContentType(), body.String())
}

// TestRegistrationTxn_ClaimsRoundTrip rebuilds a transaction from its own claims, minus the secret
func TestRegistrationTxn_ClaimsRoundTrip(t *testing.T) {

	original := validRegistrationTxn()
	parsed := ParseRegistrationFromClaims(original.Claims())

	expected := original
	expected.Secret = ""

	require.Equal(t, expected, parsed)
}

// TestRegistrationTxn_ParseIgnoresLegacyClaims reads a token signed before BUG-006027, which still
// carries a password and the invite code. Neither reaches the transaction, so the link still works
func TestRegistrationTxn_ParseIgnoresLegacyClaims(t *testing.T) {

	userID := primitive.NewObjectID().Hex()

	parsed := ParseRegistrationFromClaims(jwt.MapClaims{
		"userId":       userID,
		"displayName":  "Ada Lovelace",
		"emailAddress": "ada@example.com",
		"username":     "ada",
		"password":     "correct-horse-battery-staple",
		"secret":       "open-sesame",
	})

	require.Equal(t, RegistrationTxn{
		UserID:       userID,
		DisplayName:  "Ada Lovelace",
		EmailAddress: "ada@example.com",
		Username:     "ada",
	}, parsed)
	require.True(t, parsed.IsValid())
}

// TestRegistrationTxn_ParseToleratesMissingAndWrongTypes reads claims that are absent or not strings
func TestRegistrationTxn_ParseToleratesMissingAndWrongTypes(t *testing.T) {

	require.Equal(t, RegistrationTxn{}, ParseRegistrationFromClaims(nil))
	require.Equal(t, RegistrationTxn{}, ParseRegistrationFromClaims(jwt.MapClaims{}))

	parsed := ParseRegistrationFromClaims(jwt.MapClaims{"username": 42, "displayName": nil})
	require.Equal(t, "42", parsed.Username)
	require.Equal(t, "", parsed.DisplayName)
	require.False(t, parsed.IsValid())
}

// TestRegistrationTxn_IsValid checks each required field, and that the secret plays no part
func TestRegistrationTxn_IsValid(t *testing.T) {

	check := func(name string, expected bool, change func(txn *RegistrationTxn)) {
		t.Helper()
		txn := validRegistrationTxn()
		change(&txn)
		require.Equal(t, expected, txn.IsValid(), name)
		require.Equal(t, !expected, txn.IsInvalid(), name)
	}

	check("complete", true, func(txn *RegistrationTxn) {})
	check("no secret", true, func(txn *RegistrationTxn) { txn.Secret = "" })
	check("only required fields", true, func(txn *RegistrationTxn) {
		*txn = RegistrationTxn{UserID: txn.UserID, DisplayName: "A", EmailAddress: "a@example.com", Username: "a"}
	})
	check("named address", true, func(txn *RegistrationTxn) { txn.EmailAddress = "Ada <ada@example.com>" })

	check("zero value", false, func(txn *RegistrationTxn) { *txn = RegistrationTxn{} })
	check("no display name", false, func(txn *RegistrationTxn) { txn.DisplayName = "" })
	check("no username", false, func(txn *RegistrationTxn) { txn.Username = "" })
	check("no email address", false, func(txn *RegistrationTxn) { txn.EmailAddress = "" })
	check("email without a domain", false, func(txn *RegistrationTxn) { txn.EmailAddress = "ada" })
	check("email with two addresses", false, func(txn *RegistrationTxn) { txn.EmailAddress = "a@example.com, b@example.com" })
	check("email of invalid UTF-8", false, func(txn *RegistrationTxn) { txn.EmailAddress = "\xff@example.com" })
	check("no UserID", false, func(txn *RegistrationTxn) { txn.UserID = "" })
	check("short UserID", false, func(txn *RegistrationTxn) { txn.UserID = "abc123" })
	check("UserID not hex", false, func(txn *RegistrationTxn) { txn.UserID = strings.Repeat("z", 24) })
}

// TestRegistrationTxn_MatchesSecret compares the typed secret with the one the Domain requires
func TestRegistrationTxn_MatchesSecret(t *testing.T) {

	check := func(typed string, required string, expected bool) {
		t.Helper()
		txn := RegistrationTxn{Secret: typed}
		require.Equal(t, expected, txn.MatchesSecret(required), "typed %q, required %q", typed, required)
	}

	// No secret required
	check("", "", true)
	check("anything", "", true)

	// A secret required
	check("open-sesame", "open-sesame", true)
	check("", "open-sesame", false)
	check("open", "open-sesame", false)
	check("open-sesame!", "open-sesame", false)
	check("OPEN-SESAME", "open-sesame", false)
	check(" open-sesame", "open-sesame", false)
	check("ünïcödé", "ünïcödé", true)
	check("\xff", "\xfe", false)
}

// FuzzRegistrationTxn_MatchesSecret requires exact equality, or no secret at all
func FuzzRegistrationTxn_MatchesSecret(f *testing.F) {

	f.Add("", "")
	f.Add("open-sesame", "open-sesame")
	f.Add("open", "open-sesame")
	f.Add("\xff", "")
	f.Add("a\x00", "a")

	f.Fuzz(func(t *testing.T, typed string, required string) {
		txn := RegistrationTxn{Secret: typed}
		expected := (required == "") || (typed == required)
		require.Equal(t, expected, txn.MatchesSecret(required))
	})
}

// FuzzRegistrationTxn_Claims requires that no secret reaches a token, and that the rest round-trips
func FuzzRegistrationTxn_Claims(f *testing.F) {

	f.Add("Ada Lovelace", "ada@example.com", "ada", "open-sesame")
	f.Add("", "", "", "")
	f.Add("\xff", "a@b", "a", "\x00")

	f.Fuzz(func(t *testing.T, displayName string, emailAddress string, username string, secret string) {

		txn := NewRegistrationTxn()
		txn.DisplayName = displayName
		txn.EmailAddress = emailAddress
		txn.Username = username
		txn.Secret = secret

		claims := txn.Claims()
		require.NotContains(t, claims, "secret")
		require.NotContains(t, claims, "password")

		parsed := ParseRegistrationFromClaims(claims)
		require.Equal(t, "", parsed.Secret)
		require.Equal(t, txn.UserID, parsed.UserID)
		require.Equal(t, displayName, parsed.DisplayName)
		require.Equal(t, emailAddress, parsed.EmailAddress)
		require.Equal(t, username, parsed.Username)
	})
}

// TestRegistrationTxn_AcceptsTerms requires a ticked checkbox for every Terms of Service line the Domain sets
func TestRegistrationTxn_AcceptsTerms(t *testing.T) {

	check := func(name string, expected bool, registrationData mapof.String, tick func(txn *RegistrationTxn)) {
		t.Helper()
		txn := validRegistrationTxn()
		tick(&txn)
		require.Equal(t, expected, txn.AcceptsTerms(registrationData), name)
	}

	none := func(*RegistrationTxn) {}
	oneLine := mapof.String{"terms1": "I am over 18"}
	allLines := mapof.String{"terms1": "One", "terms2": "Two", "terms3": "Three", "terms4": "Four"}
	gappedLines := mapof.String{"terms1": "", "terms2": "Two", "terms3": " "}

	// No Terms of Service lines
	check("nil data", true, nil, none)
	check("empty data", true, mapof.NewString(), none)
	check("other settings only", true, mapof.String{"secret": "open-sesame", "title": "Join"}, none)
	check("unasked box ticked", true, mapof.NewString(), func(txn *RegistrationTxn) { txn.Terms1 = "on" })

	// One line
	check("one line, unticked", false, oneLine, none)
	check("one line, ticked", true, oneLine, func(txn *RegistrationTxn) { txn.Terms1 = "on" })
	check("one line, scripted value", true, oneLine, func(txn *RegistrationTxn) { txn.Terms1 = "true" })
	check("one line, wrong box ticked", false, oneLine, func(txn *RegistrationTxn) { txn.Terms2 = "on" })

	// Every line
	check("all lines, all ticked", true, allLines, func(txn *RegistrationTxn) {
		txn.Terms1, txn.Terms2, txn.Terms3, txn.Terms4 = "on", "on", "on", "on"
	})
	check("all lines, last unticked", false, allLines, func(txn *RegistrationTxn) {
		txn.Terms1, txn.Terms2, txn.Terms3 = "on", "on", "on"
	})

	// An empty line shows no checkbox, and a blank one still does, the same as the form
	check("gapped lines, shown boxes ticked", true, gappedLines, func(txn *RegistrationTxn) {
		txn.Terms2, txn.Terms3 = "on", "on"
	})
	check("gapped lines, blank line unticked", false, gappedLines, func(txn *RegistrationTxn) {
		txn.Terms2 = "on"
	})
}

// TestRegistrationTxn_TermsBindFromTheFormOnly binds ticked checkboxes the way PostRegister does,
// and keeps them out of the welcome token
func TestRegistrationTxn_TermsBindFromTheFormOnly(t *testing.T) {

	posted := url.Values{
		"displayName":  {"Ada Lovelace"},
		"emailAddress": {"ada@example.com"},
		"username":     {"ada"},
		"terms1":       {"on"},
		"terms3":       {"on"},
	}

	request := httptest.NewRequest(http.MethodPost, "/register", strings.NewReader(posted.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	ctx := echo.New().NewContext(request, httptest.NewRecorder())

	txn := NewRegistrationTxn()
	require.NoError(t, ctx.Bind(&txn))
	require.Equal(t, "on", txn.Terms1)
	require.Equal(t, "", txn.Terms2)
	require.Equal(t, "on", txn.Terms3)
	require.Equal(t, "", txn.Terms4)

	for key := range txn.Claims() {
		require.NotContains(t, key, "terms", "the welcome token carries %q", key)
	}
}

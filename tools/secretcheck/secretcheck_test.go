package secretcheck

import (
	"errors"
	"fmt"
	"math"
	"testing"

	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/mongo"
)

// hiddenFromJSON mimics the models that hide a secret from JSON but not from BSON
type hiddenFromJSON struct {
	Name   string `json:"name"   bson:"name"`
	Secret string `json:"-"      bson:"secret"`
}

// visibleEverywhere mimics the models that hide nothing, such as config.Domain
type visibleEverywhere struct {
	Secret string `json:"secret" bson:"secret"`
}

// fatalRecorder is a testing.TB that records Fatalf instead of stopping the test
type fatalRecorder struct {
	testing.TB
	message string
}

// Helper satisfies testing.TB
func (recorder *fatalRecorder) Helper() {}

// Fatalf records the failure message
func (recorder *fatalRecorder) Fatalf(format string, args ...any) {
	recorder.message = fmt.Sprintf(format, args...)
}

// TestFind_Nil verifies that a nil error carries nothing
func TestFind_Nil(t *testing.T) {
	requireForms(t, nil, "s3cr3t")
}

// TestFind_Clean verifies that an error without the secret reports no forms
func TestFind_Clean(t *testing.T) {
	requireForms(t, derp.Internal("test", "Loading domain", "example.com"), "s3cr3t")
}

// TestFind_Message verifies that a secret in the message is found in every form
func TestFind_Message(t *testing.T) {
	requireForms(t, derp.Internal("test", "Bad key s3cr3t"), "s3cr3t", "message", "json", "bson")
}

// TestFind_VisibleDetail verifies that a detail with no json:"-" leaks through both encodings
func TestFind_VisibleDetail(t *testing.T) {
	err := derp.Internal("test", "Loading domain", visibleEverywhere{Secret: "s3cr3t"})
	requireForms(t, err, "s3cr3t", "json", "bson")
}

// TestFind_HiddenFromJSON verifies the case this package exists for: a json:"-" field is
// invisible to a JSON check and is still stored
func TestFind_HiddenFromJSON(t *testing.T) {

	// OAuthClient.ClientSecret and Connection.Token have this shape (BUG-173)
	err := derp.Internal("test", "Saving client", hiddenFromJSON{Name: "app", Secret: "s3cr3t"})
	requireForms(t, err, "s3cr3t", "bson")
}

// TestFind_PointerDetail verifies that a pointer detail is encoded the same as a value
func TestFind_PointerDetail(t *testing.T) {
	err := derp.Internal("test", "Saving client", &hiddenFromJSON{Secret: "s3cr3t"})
	requireForms(t, err, "s3cr3t", "bson")
}

// TestFind_Wrapped verifies that a detail is found at any depth of derp wrapping
func TestFind_Wrapped(t *testing.T) {

	inner := derp.Internal("inner", "Connecting", hiddenFromJSON{Secret: "s3cr3t"})
	outer := derp.Wrap(derp.Wrap(inner, "middle", "Refreshing"), "outer", "Starting")

	requireForms(t, outer, "s3cr3t", "bson")
}

// TestFind_ForeignWrapper pins what a non-derp wrapper hides from every reporter
func TestFind_ForeignWrapper(t *testing.T) {

	// fmt's wrapper has only unexported fields, so neither encoding descends into it.  The
	// reporters store the same encodings, so the secret below is not stored either.
	inner := derp.Internal("inner", "Connecting", hiddenFromJSON{Secret: "s3cr3t"})
	requireForms(t, fmt.Errorf("wrapped: %w", inner), "s3cr3t")
}

// TestFind_HTMLCharacters verifies that a secret with HTML-special characters is matched, though derp
// escapes it in JSON
func TestFind_HTMLCharacters(t *testing.T) {
	err := derp.Internal("test", "Connecting", visibleEverywhere{Secret: "a&b<c>d"})
	requireForms(t, err, "a&b<c>d", "json", "bson")
}

// TestFind_PlainError verifies that a non-derp error is checked by its message
func TestFind_PlainError(t *testing.T) {
	requireForms(t, errors.New("dial tcp: s3cr3t"), "s3cr3t", "message")
}

// requireForms asserts which forms Find reports
func requireForms(t *testing.T, err error, secret string, expected ...string) {

	t.Helper()

	forms, findErr := Find(err, secret)
	require.NoError(t, findErr)

	if len(expected) == 0 {
		require.Empty(t, forms)
		return
	}

	require.Equal(t, expected, forms)
}

// TestFind_Unencodable verifies that an error no encoder accepts is reported, not ignored
func TestFind_Unencodable(t *testing.T) {

	forms, err := Find(unencodableError{}, "s3cr3t")

	require.Error(t, err)
	require.Nil(t, forms)
}

// TestFind_UnencodableDetail verifies that a detail no encoder accepts is checked in the form
// the reporters keep, which is its type name
func TestFind_UnencodableDetail(t *testing.T) {
	requireForms(t, derp.Internal("test", "Bad detail", func() {}), "func()", "json", "bson")
	requireForms(t, derp.Internal("test", "Bad detail", func() {}), "s3cr3t")
}

// TestUnescapedJSON verifies that HTML characters are written as themselves, and numbers as written
func TestUnescapedJSON(t *testing.T) {

	result, err := UnescapedJSON(map[string]any{"url": "/a?b=1&c=<2>", "big": uint64(math.MaxUint64)})

	require.NoError(t, err)
	require.Equal(t, `{"big":18446744073709551615,"url":"/a?b=1&c=<2>"}`+"\n", string(result))
}

// TestUnescapedJSON_Unencodable verifies that a value with no JSON form is an error
func TestUnescapedJSON_Unencodable(t *testing.T) {

	result, err := UnescapedJSON(func() {})

	require.Error(t, err)
	require.Nil(t, result)
}

// TestFind_UnencodableAsBSON verifies that a detail only JSON accepts is checked in the form
// derp-mongo stores, which is its type name
func TestFind_UnencodableAsBSON(t *testing.T) {

	// BSON has no unsigned 64-bit type, so this value encodes as JSON and fails as BSON
	forms, err := Find(derp.Internal("test", "Big number", uint64(math.MaxUint64)), "uint64")

	require.NoError(t, err)
	require.Equal(t, []string{"bson"}, forms, "only the stored type name names the type")
}

// TestRequireAbsent_Passes verifies that a clean error does not fail the test
func TestRequireAbsent_Passes(t *testing.T) {

	recorder := &fatalRecorder{}
	RequireAbsent(recorder, derp.Internal("test", "Loading domain", "example.com"), "s3cr3t")

	require.Empty(t, recorder.message)
}

// TestRequireAbsent_Fails verifies that a leak fails the test without printing the secret
func TestRequireAbsent_Fails(t *testing.T) {

	recorder := &fatalRecorder{}
	RequireAbsent(recorder, derp.Internal("server.putDomain", "Saving", hiddenFromJSON{Secret: "s3cr3t"}), "s3cr3t")

	require.Contains(t, recorder.message, "bson")
	require.Contains(t, recorder.message, "server.putDomain")
	require.NotContains(t, recorder.message, "s3cr3t")
}

// TestRequireAbsent_EmptySecret verifies that an empty secret is refused
func TestRequireAbsent_EmptySecret(t *testing.T) {

	recorder := &fatalRecorder{}
	RequireAbsent(recorder, derp.Internal("test", "Loading domain"), "")

	require.Contains(t, recorder.message, "must not be empty")
}

// TestRequireAbsent_Unencodable verifies that an error that cannot be checked fails the test
func TestRequireAbsent_Unencodable(t *testing.T) {

	recorder := &fatalRecorder{}
	RequireAbsent(recorder, unencodableError{}, "s3cr3t")

	require.Contains(t, recorder.message, "unable to check")
}

// unencodableError is a non-derp error whose JSON form always fails
type unencodableError struct{}

// Error returns a fixed message
func (err unencodableError) Error() string { return "unencodable" }

// MarshalJSON implements json.Marshaler by failing
func (err unencodableError) MarshalJSON() ([]byte, error) {
	return nil, errors.New("no JSON form")
}

// plainError is a non-derp error whose unexported message encodes to nothing
type plainError struct{ message string }

// Error returns the message
func (err plainError) Error() string { return err.message }

// TestRequireAbsent_DriverErrorPasses verifies that a clean chain holding a mongo driver error,
// which BSON cannot encode as it is, is checked whole
func TestRequireAbsent_DriverErrorPasses(t *testing.T) {

	writeException := mongo.WriteException{WriteErrors: mongo.WriteErrors{{Code: 11000, Message: "E11000"}}}
	outer := derp.Wrap(writeException, "outer", "Saving", "example.com")

	recorder := &fatalRecorder{}
	RequireAbsent(recorder, outer, "s3cr3t")
	require.Empty(t, recorder.message)
}

// TestRequireAbsent_DriverErrorFindsADerpLayer verifies that a secret in a derp layer above a
// driver error still fails
func TestRequireAbsent_DriverErrorFindsADerpLayer(t *testing.T) {

	writeException := mongo.WriteException{WriteErrors: mongo.WriteErrors{{Code: 11000, Message: "E11000"}}}
	inner := derp.Wrap(writeException, "inner", "Saving", hiddenFromJSON{Secret: "s3cr3t"})
	outer := derp.Wrap(inner, "outer", "Starting")

	recorder := &fatalRecorder{}
	RequireAbsent(recorder, outer, "s3cr3t")
	require.Contains(t, recorder.message, "bson")
}

// TestRequireAbsent_FindsAPlainMessage verifies that a secret in a non-derp message fails,
// without the secret reaching the test log
func TestRequireAbsent_FindsAPlainMessage(t *testing.T) {

	outer := derp.Wrap(plainError{message: "dial s3cr3t"}, "outer", "Starting")

	recorder := &fatalRecorder{}
	RequireAbsent(recorder, outer, "s3cr3t")
	require.NotEmpty(t, recorder.message)
	require.NotContains(t, recorder.message, "s3cr3t")
}

// ExampleFind shows a secret hidden from JSON that is still stored as BSON
func ExampleFind() {

	// A field tagged json:"-" is left out of the console, and kept by the error log
	err := derp.Internal("example", "Saving client", hiddenFromJSON{Name: "app", Secret: "s3cr3t"})

	forms, _ := Find(err, "s3cr3t")
	fmt.Println(forms)

	// Output: [bson]
}

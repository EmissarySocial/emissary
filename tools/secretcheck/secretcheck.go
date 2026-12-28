package secretcheck

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	derpmongo "github.com/EmissarySocial/emissary/tools/derp-mongo"
	"github.com/benpate/derp"
	"go.mongodb.org/mongo-driver/bson"
)

// RequireAbsent fails the test immediately if `secret` appears in any form of `err` that an
// error reporter would print or store.
func RequireAbsent(t testing.TB, err error, secret string) {

	t.Helper()

	// RULE: An empty secret is contained in every string, so it can only report a false leak
	if secret == "" {
		t.Fatalf("secretcheck: the secret to search for must not be empty")
		return
	}

	forms, findErr := Find(err, secret)

	if findErr != nil {
		t.Fatalf("secretcheck: unable to check the error: %v", findErr)
		return
	}

	// The error itself is not printed, because that would copy the secret into the test log
	if len(forms) > 0 {
		t.Fatalf("secretcheck: error from %q carries a secret in its %s form", derp.Location(err), strings.Join(forms, ", "))
	}
}

// Find returns the forms of `err` that contain `secret`: any of "message", "json", and "bson",
// or an error when a form cannot be encoded
func Find(err error, secret string) ([]string, error) {

	const location = "secretcheck.Find"

	// A form that cannot be encoded is an error, never a pass, because an unchecked form
	// proves nothing

	// Nothing to leak.  Empty secrets are rejected by RequireAbsent, not here.
	if err == nil {
		return nil, nil
	}

	result := make([]string, 0, 3)

	// Check the message, which every reporter prints
	if strings.Contains(err.Error(), secret) {
		result = append(result, "message")
	}

	// Check the JSON that derp-console prints, with a secret containing "&" or "<" matched
	// as written
	encoded, encodeErr := UnescapedJSON(err)

	if encodeErr != nil {
		return nil, derp.Wrap(encodeErr, location, "Encoding error as JSON")
	}

	// RULE: A quote or backslash in a secret is stored escaped.  Match it in either spelling.
	if bytes.Contains(encoded, []byte(secret)) || bytes.Contains(encoded, jsonEscaped(secret)) {
		result = append(result, "json")
	}

	// RULE: Encode exactly what derp-mongo stores.  BSON follows bson tags, so this is the
	// form that catches a `json:"-"` field.
	stored, bsonErr := bson.Marshal(bson.M{"error": derpmongo.StoredError(err)})

	if bsonErr != nil {
		return nil, derp.Wrap(bsonErr, location, "Encoding error as BSON")
	}

	if bytes.Contains(stored, []byte(secret)) {
		result = append(result, "bson")
	}

	return result, nil
}

// jsonEscaped returns `secret` as UnescapedJSON writes it inside a string, without the quotes
func jsonEscaped(secret string) []byte {

	encoded, err := UnescapedJSON(secret)

	if err != nil {
		return []byte(secret)
	}

	encoded = bytes.TrimSpace(encoded)

	// RULE: A string always encodes to at least its two quotes, but the slice below is guarded anyway
	if len(encoded) < 2 {
		return []byte(secret)
	}

	return encoded[1 : len(encoded)-1]
}

// UnescapedJSON returns the JSON form of `value` with "&", "<", and ">" written as themselves,
// or an error when the value cannot be encoded.  Object keys are sorted.
func UnescapedJSON(value any) ([]byte, error) {

	const location = "secretcheck.UnescapedJSON"

	// Encode the value as a reporter does.  derp escapes HTML characters inside its own
	// MarshalJSON, and an encoder with escaping off does not undo that.
	escaped, err := json.Marshal(value)

	if err != nil {
		return nil, derp.Wrap(err, location, "Encoding value as JSON")
	}

	// Decode the result, keeping each number as it was written
	var decoded any
	decoder := json.NewDecoder(bytes.NewReader(escaped))
	decoder.UseNumber()

	if err := decoder.Decode(&decoded); err != nil {
		return nil, derp.Wrap(err, location, "Decoding JSON")
	}

	// Encode it again with HTML escaping off
	var result bytes.Buffer
	encoder := json.NewEncoder(&result)
	encoder.SetEscapeHTML(false)

	if err := encoder.Encode(decoded); err != nil {
		return nil, derp.Wrap(err, location, "Encoding JSON without HTML escapes")
	}

	return result.Bytes(), nil
}

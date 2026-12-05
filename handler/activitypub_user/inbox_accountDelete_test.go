package activitypub_user

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestIsAccountSelfDelete covers both object shapes, a Delete of something else, and other activities
func TestIsAccountSelfDelete(t *testing.T) {

	require.True(t, isAccountSelfDelete([]byte(`{"type":"Delete","actor":"https://a.example/u/1","object":"https://a.example/u/1"}`)))
	require.True(t, isAccountSelfDelete([]byte(`{"type":"Delete","actor":"https://a.example/u/1","object":{"id":"https://a.example/u/1","type":"Person"}}`)))
	require.False(t, isAccountSelfDelete([]byte(`{"type":"Delete","actor":"https://a.example/u/1","object":"https://a.example/notes/2"}`)), "deleting a post is not an account deletion")
	require.False(t, isAccountSelfDelete([]byte(`{"type":"Create","actor":"https://a.example/u/1","object":"https://a.example/u/1"}`)))
	require.False(t, isAccountSelfDelete([]byte(`{"type":"Delete","object":""}`)))
	require.False(t, isAccountSelfDelete([]byte(`not json`)))
	require.False(t, isAccountSelfDelete(nil))
}

// TestPeekRequestBody confirms the request still reads its whole body after peeking, even past the limit
func TestPeekRequestBody(t *testing.T) {

	request := httptest.NewRequest("POST", "/inbox", strings.NewReader("0123456789"))

	peeked := peekRequestBody(request, 4)
	require.Equal(t, "0123", string(peeked))

	rest, err := io.ReadAll(request.Body)
	require.NoError(t, err)
	require.Equal(t, "0123456789", string(rest))
}

// TestIsAccountSelfDelete_Shapes pins every other shape of body the recognizer is given
func TestIsAccountSelfDelete_Shapes(t *testing.T) {

	// check decodes one body and compares the answer
	check := func(name string, body string, expected bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, expected, isAccountSelfDelete([]byte(body)))
		})
	}

	const actor = `"actor":"https://a.example/u/1"`

	check("an empty body", ``, false)
	check("JSON null", `null`, false)
	check("a JSON list", `[]`, false)
	check("an empty object", `{}`, false)
	check("a truncated body", `{"type":"Delete",`+actor+`,"object":"https://a.example/u/1"`, false)

	check("the type in lower case", `{"type":"delete",`+actor+`,"object":"https://a.example/u/1"}`, false)
	check("the type as a list", `{"type":["Delete"],`+actor+`,"object":"https://a.example/u/1"}`, false)
	check("the actor as an object", `{"type":"Delete","actor":{"id":"https://a.example/u/1"},"object":"https://a.example/u/1"}`, false)
	check("an empty actor", `{"type":"Delete","actor":"","object":""}`, false)

	check("no object", `{"type":"Delete",`+actor+`}`, false)
	check("a null object", `{"type":"Delete",`+actor+`,"object":null}`, false)
	check("an object that is a number", `{"type":"Delete",`+actor+`,"object":42}`, false)
	check("an object that is a list", `{"type":"Delete",`+actor+`,"object":["https://a.example/u/1"]}`, false)
	check("an object whose id is a number", `{"type":"Delete",`+actor+`,"object":{"id":42}}`, false)
	check("an object with no id", `{"type":"Delete",`+actor+`,"object":{"type":"Person"}}`, false)
	check("a Tombstone of another address", `{"type":"Delete",`+actor+`,"object":{"id":"https://a.example/u/2","type":"Tombstone"}}`, false)

	// The comparison is exact: no case folding, no trailing slash, no fragment
	check("the object in another case", `{"type":"Delete",`+actor+`,"object":"https://A.example/u/1"}`, false)
	check("the object with a trailing slash", `{"type":"Delete",`+actor+`,"object":"https://a.example/u/1/"}`, false)
	check("the object with a fragment", `{"type":"Delete",`+actor+`,"object":"https://a.example/u/1#main"}`, false)

	check("extra properties are ignored", `{"@context":"x","id":"https://a.example/d/1","type":"Delete",`+actor+`,"to":["y"],"object":"https://a.example/u/1","signature":{}}`, true)
	check("a repeated key takes the last value", `{"type":"Create","type":"Delete",`+actor+`,"object":"https://a.example/u/1"}`, true)
	check("an actor that is not a URL still matches itself", `{"type":"Delete","actor":"x","object":"x"}`, true)
	check("leading whitespace", "  \n"+`{"type":"Delete",`+actor+`,"object":"https://a.example/u/1"}`, true)
}

// TestPeekRequestBody_Edges pins the limits: no body, an empty one, and limits at and past its length
func TestPeekRequestBody_Edges(t *testing.T) {

	t.Run("a request with no body peeks nothing, and stays without one", func(t *testing.T) {
		request := httptest.NewRequest("POST", "/inbox", nil)
		request.Body = nil

		require.Nil(t, peekRequestBody(request, 4))
		require.Nil(t, request.Body)
	})

	t.Run("an empty body peeks nothing, and still reads as empty", func(t *testing.T) {
		request := httptest.NewRequest("POST", "/inbox", strings.NewReader(""))

		require.Empty(t, peekRequestBody(request, 4))

		rest, err := io.ReadAll(request.Body)
		require.NoError(t, err)
		require.Empty(t, rest)
	})

	// check peeks with one limit, and confirms that the whole body is still read afterward
	check := func(name string, limit int64, expectedPeek string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			request := httptest.NewRequest("POST", "/inbox", strings.NewReader("0123456789"))

			require.Equal(t, expectedPeek, string(peekRequestBody(request, limit)))

			rest, err := io.ReadAll(request.Body)
			require.NoError(t, err)
			require.Equal(t, "0123456789", string(rest))
			require.NoError(t, request.Body.Close())
		})
	}

	check("a limit of zero", 0, "")
	check("a negative limit", -1, "")
	check("a limit of one", 1, "0")
	check("a limit equal to the length", 10, "0123456789")
	check("a limit past the length", 11, "0123456789")
	check("the limit the inbox uses", accountDeletePeekLimit, "0123456789")

	t.Run("peeking twice returns the same bytes", func(t *testing.T) {
		request := httptest.NewRequest("POST", "/inbox", strings.NewReader("0123456789"))

		require.Equal(t, "0123", string(peekRequestBody(request, 4)))
		require.Equal(t, "012345", string(peekRequestBody(request, 6)))

		rest, err := io.ReadAll(request.Body)
		require.NoError(t, err)
		require.Equal(t, "0123456789", string(rest))
	})

	t.Run("closing the request closes the original body", func(t *testing.T) {
		original := &hndCloseRecorder{Reader: strings.NewReader("0123456789")}
		request := httptest.NewRequest("POST", "/inbox", nil)
		request.Body = original

		peekRequestBody(request, 4)
		require.NoError(t, request.Body.Close())
		require.True(t, original.closed)
	})

	t.Run("a body that fails to read peeks what arrived before the failure", func(t *testing.T) {
		request := httptest.NewRequest("POST", "/inbox", nil)
		request.Body = io.NopCloser(io.MultiReader(strings.NewReader("012"), hndBrokenReader{}))

		require.Equal(t, "012", string(peekRequestBody(request, 10)))

		// The failure is not lost: the request meets it again after the peeked bytes
		rest, err := io.ReadAll(request.Body)
		require.ErrorIs(t, err, errHndForced)
		require.Equal(t, "012", string(rest))
	})
}

// hndCloseRecorder is a request body that records whether it was closed
type hndCloseRecorder struct {
	io.Reader
	closed bool
}

// Close implements io.Closer, recording the call
func (body *hndCloseRecorder) Close() error {
	body.closed = true
	return nil
}

// hndBrokenReader is a reader whose every Read fails
type hndBrokenReader struct{}

// Read implements io.Reader, and always fails
func (hndBrokenReader) Read([]byte) (int, error) { return 0, errHndForced }

// FuzzIsAccountSelfDelete confirms that no body panics, and that TRUE always means a Delete of the actor itself
func FuzzIsAccountSelfDelete(f *testing.F) {

	f.Add([]byte(`{"type":"Delete","actor":"https://a.example/u/1","object":"https://a.example/u/1"}`))
	f.Add([]byte(`{"type":"Delete","actor":"https://a.example/u/1","object":{"id":"https://a.example/u/1"}}`))
	f.Add([]byte(`{"type":"Delete","actor":"x","object":42}`))
	f.Add([]byte(`not json`))
	f.Add([]byte(`{"type":"Delete","actor":"","object":""}`))
	f.Add([]byte{0xff, 0xfe})
	f.Add([]byte(nil))

	f.Fuzz(func(t *testing.T, body []byte) {

		if !isAccountSelfDelete(body) {
			return
		}

		// Decode the body again, loosely, and confirm what the answer claims
		var activity struct {
			Type  string `json:"type"`
			Actor string `json:"actor"`
		}

		require.NoError(t, json.Unmarshal(body, &activity))
		require.Equal(t, "Delete", activity.Type)
		require.NotEmpty(t, activity.Actor)
	})
}

// FuzzPeekRequestBody confirms that the request reads the same body after any peek
func FuzzPeekRequestBody(f *testing.F) {

	f.Add("0123456789", int64(4))
	f.Add("", int64(0))
	f.Add("abc", int64(-5))
	f.Add("abc", int64(1<<40))
	f.Add("\xff\x00", int64(1))

	f.Fuzz(func(t *testing.T, body string, limit int64) {

		request := httptest.NewRequest("POST", "/inbox", strings.NewReader(body))
		peeked := peekRequestBody(request, limit)

		require.True(t, strings.HasPrefix(body, string(peeked)))

		if limit >= 0 {
			require.LessOrEqual(t, int64(len(peeked)), limit)
		}

		rest, err := io.ReadAll(request.Body)
		require.NoError(t, err)
		require.Equal(t, body, string(rest))
	})
}

package asnormalizer

import (
	"encoding/json"
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/stretchr/testify/require"
)

const (
	testPublic    = "https://www.w3.org/ns/activitystreams#Public" // the Public collection's address
	testFollowers = "https://example.com/users/ben/followers"      // the test author's followers collection
)

// noteTo returns a Note addressed to the given "to" and "cc" values, either of which may be nil.
func noteTo(to any, cc any) streams.Document {

	value := map[string]any{"type": "Note", "id": "https://example.com/n/1", "content": "hi"}

	if to != nil {
		value["to"] = to
	}

	if cc != nil {
		value["cc"] = cc
	}

	return streams.NewDocument(value)
}

// TestVisibility works through each way a post can be addressed, in the shapes servers actually send.
func TestVisibility(t *testing.T) {

	cases := []struct {
		name     string
		to       any
		cc       any
		expected string
	}{
		{"public, copied to followers", []any{testPublic}, []any{testFollowers}, "public"},
		{"public as a single value", testPublic, nil, "public"},
		{"public in the short spelling", []any{"as:Public"}, nil, "public"},
		{"unlisted", []any{testFollowers}, []any{testPublic}, "unlisted"},
		{"followers only", []any{testFollowers}, []any{"https://other.example/users/amy"}, "private"},
		{"direct to one person", []any{"https://other.example/users/amy"}, nil, "direct"},
		{"direct to two people", []any{"https://other.example/users/amy"}, []any{"https://third.example/users/bo"}, "direct"},
		{"addressed to nobody", nil, nil, ""},
	}

	for _, testCase := range cases {
		require.Equal(t, testCase.expected, Visibility(noteTo(testCase.to, testCase.cc), testFollowers), testCase.name)
	}

	// The author's followers address is recognised even when it does not end in "/followers"
	custom := noteTo([]any{"https://example.com/collections/fans"}, nil)
	require.Equal(t, "direct", Visibility(custom, ""), "unknown address with no hint")
	require.Equal(t, "private", Visibility(custom, "https://example.com/collections/fans"))
}

// TestObject_StoresTheAudienceAsOneWord confirms ingest keeps the result and not the recipient lists.
func TestObject_StoresTheAudienceAsOneWord(t *testing.T) {

	result := Object(nil, noteTo([]any{testFollowers}, []any{"https://other.example/users/amy"}))

	require.Equal(t, "private", result["visibility"])
	require.NotContains(t, result, "to")
	require.NotContains(t, result, "cc")

	require.NotContains(t, Object(nil, noteTo(nil, nil)), "visibility", "a post naming nobody stores nothing")
}

// TestVisibility_OddShapes pins the result for addressing in shapes beyond the common ones
func TestVisibility_OddShapes(t *testing.T) {

	// check defines one case, with no known followers address
	check := func(name string, to any, cc any, want string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, Visibility(noteTo(to, cc), ""))
		})
	}

	check("the bare word Public is public", "Public", nil, "public")
	check("public is case sensitive", "public", nil, "direct")
	check("as:public in lower case is direct", "as:public", nil, "direct")
	check("the public address with a trailing slash is direct", testPublic+"/", nil, "direct")
	check("the public address over http is direct", "http://www.w3.org/ns/activitystreams#Public", nil, "direct")
	check("public anywhere in the to list is public", []any{"https://other.example/users/amy", testFollowers, testPublic}, nil, "public")
	check("public in both lists is public", testPublic, testPublic, "public")
	check("public given as an object is read by its id", map[string]any{"id": testPublic}, nil, "public")
	check("public in cc alone is unlisted", nil, "as:Public", "unlisted")
	check("followers in cc alone is private", nil, testFollowers, "private")
	check("any address ending in /followers is private", "https://stranger.example/anything/followers", nil, "private")
	check("the bare suffix is private", "/followers", nil, "private")
	check("a followers address with a trailing slash is direct", testFollowers+"/", nil, "direct")
	check("a followers address in upper case is direct", "https://example.com/users/ben/FOLLOWERS", nil, "direct")
	check("a followers address with a query is direct", testFollowers+"?page=1", nil, "direct")

	check("empty lists name nobody", []any{}, []any{}, "")
	check("empty strings name nobody", "", []any{"", ""}, "")
	check("null entries name nobody", []any{nil}, nil, "")
	check("objects with no id name nobody", []any{map[string]any{"type": "Person"}}, nil, "")
	check("a numeric addressee names nobody", 7, nil, "")
	check("a non-URL string is direct", "amy", nil, "direct")
	check("duplicates change nothing", []any{"https://other.example/users/amy", "https://other.example/users/amy"}, nil, "direct")

	t.Run("a nil document names nobody", func(t *testing.T) {
		require.Equal(t, "", Visibility(streams.NilDocument(), testFollowers))
	})

	t.Run("the zero Document names nobody", func(t *testing.T) {
		require.Equal(t, "", Visibility(streams.Document{}, ""))
	})

	t.Run("bto and bcc are not read", func(t *testing.T) {
		document := streams.NewDocument(map[string]any{"type": "Note", "bto": testPublic, "bcc": testFollowers, "audience": testPublic})
		require.Equal(t, "", Visibility(document, testFollowers))
	})
}

// TestAddressees pins that the list is never nil and never includes an empty ID
func TestAddressees(t *testing.T) {

	// check defines one case
	check := func(name string, input any, want []string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, addressees(streams.NewDocument(input)))
		})
	}

	check("nil is an empty, non-nil list", nil, []string{})
	check("a single string", "https://a.example/1", []string{"https://a.example/1"})
	check("a list keeps order and duplicates", []any{"b", "a", "b"}, []string{"b", "a", "b"})
	check("empty entries are skipped", []any{"", "a", nil, map[string]any{}, "b"}, []string{"a", "b"})
	check("objects are read by id", []any{map[string]any{"id": "https://a.example/1", "type": "Person"}}, []string{"https://a.example/1"})
	check("numbers are skipped", []any{7, 1.5, "a"}, []string{"a"})
}

// TestContainsPublic pins the three spellings of the Public collection
func TestContainsPublic(t *testing.T) {
	require.True(t, containsPublic([]string{"https://www.w3.org/ns/activitystreams#Public"}))
	require.True(t, containsPublic([]string{"as:Public"}))
	require.True(t, containsPublic([]string{"Public"}))
	require.True(t, containsPublic([]string{"a", "b", "Public"}))

	require.False(t, containsPublic(nil))
	require.False(t, containsPublic([]string{}))
	require.False(t, containsPublic([]string{""}))
	require.False(t, containsPublic([]string{"public", "AS:PUBLIC", " Public", "Public ", "https://www.w3.org/ns/activitystreams#public"}))
}

// TestIsFollowersCollection pins the known-address match and the suffix fallback
func TestIsFollowersCollection(t *testing.T) {

	// check defines one case
	check := func(name string, id string, followersURL string, want bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, isFollowersCollection(id, followersURL))
		})
	}

	check("the known address matches", "https://example.com/collections/fans", "https://example.com/collections/fans", true)
	check("another address does not match", "https://example.com/collections/other", "https://example.com/collections/fans", false)
	check("the suffix matches with no known address", "https://example.com/users/ben/followers", "", true)
	check("the suffix matches even when a different address is known", "https://stranger.example/x/followers", "https://example.com/collections/fans", true)
	check("two empty strings do not match", "", "", false)
	check("an empty id does not match a known address", "", "https://example.com/collections/fans", false)
	check("the suffix alone matches", "/followers", "", true)
	check("the word without a slash does not match", "followers", "", false)
	check("the known address is case sensitive", "https://example.com/collections/FANS", "https://example.com/collections/fans", false)
}

// FuzzVisibility checks that the result is one of the five words and agrees with the addressee lists
func FuzzVisibility(f *testing.F) {

	f.Add(`["https://www.w3.org/ns/activitystreams#Public"]`, `["https://example.com/users/ben/followers"]`, testFollowers)
	f.Add(`"as:Public"`, `null`, "")
	f.Add(`["https://example.com/users/ben/followers"]`, `"Public"`, "")
	f.Add(`[{"id":"https://other.example/users/amy"}]`, `[7,null,"",[["x"]]]`, "https://other.example/users/amy")
	f.Add(`[]`, `{}`, "/followers")
	f.Add(`"\ud800"`, `"/followers"`, "\xff")

	f.Fuzz(func(t *testing.T, toJSON string, ccJSON string, followersURL string) {

		var to, cc any

		if json.Unmarshal([]byte(toJSON), &to) != nil || json.Unmarshal([]byte(ccJSON), &cc) != nil {
			t.Skip("not JSON")
		}

		document := noteTo(to, cc)
		result := Visibility(document, followersURL)

		toIDs := addressees(document.To())
		ccIDs := addressees(document.CC())

		switch result {

		case "":
			require.Empty(t, toIDs)
			require.Empty(t, ccIDs)

		case "public":
			require.True(t, containsPublic(toIDs))

		case "unlisted":
			require.False(t, containsPublic(toIDs))
			require.True(t, containsPublic(ccIDs))

		case "private", "direct":
			require.False(t, containsPublic(toIDs))
			require.False(t, containsPublic(ccIDs))
			require.NotEmpty(t, append(toIDs, ccIDs...))

		default:
			t.Fatalf("unexpected visibility %q", result)
		}

		// With no author to load, Object stores the word for an unknown followers address, or nothing
		unhinted := Visibility(document, "")

		if stored, exists := Object(nil, document)[propertyVisibility]; exists {
			require.Equal(t, unhinted, stored)
		} else {
			require.Empty(t, unhinted)
		}
	})
}

func TestIsPublic(t *testing.T) {

	tests := map[string]struct {
		object   map[string]any
		expected bool
	}{
		"Public in to":            {object: map[string]any{vocab.PropertyTo: vocab.NamespaceActivityStreamsPublic}, expected: true},
		"Public in cc":            {object: map[string]any{vocab.PropertyCC: []any{"as:Public"}}, expected: true},
		"followers only":          {object: map[string]any{vocab.PropertyTo: "https://example.com/@alice/followers"}},
		"direct":                  {object: map[string]any{vocab.PropertyTo: "https://example.com/@bob"}},
		"no addressing":           {object: map[string]any{}},
		"a normalized public":     {object: map[string]any{propertyVisibility: "public"}, expected: true},
		"a normalized unlisted":   {object: map[string]any{propertyVisibility: "unlisted"}, expected: true},
		"a normalized private":    {object: map[string]any{propertyVisibility: "private"}},
		"the stored word decides": {object: map[string]any{propertyVisibility: "direct", vocab.PropertyTo: vocab.NamespaceActivityStreamsPublic}},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, test.expected, IsPublic(streams.NewDocument(test.object)))
		})
	}
}

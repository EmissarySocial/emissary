package model

import (
	"strings"
	"testing"
	"time"

	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/schema"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestPersonLink verifies that every PersonLink property round-trips through the schema
func TestPersonLink(t *testing.T) {

	s := schema.New(PersonLinkSchema())
	response := NewPersonLink()

	tests := []tableTestItem{
		{"userId", "000000000000000000000001", nil},
		{"name", "John Connor", nil},
		{"username", "@john@connor.social", nil},
		{"profileUrl", "https://john.connor.mil", nil},
		{"inboxUrl", "https://john.connor.mil/inbox", nil},
		{"emailAddress", "john.connor@mil", nil},
		{"iconUrl", "https://john.connor.mil/image", nil},
	}

	tableTest_Schema(t, &s, &response, tests)
}

// Username is stored with a leading "@" ("e.g. @user@domain.social", per the field's
// own comment, and TestPersonLink's own fixture) -- LocalUsername must strip it, not
// split on it as though it were the user/domain separator.
func TestPersonLink_LocalUsername(t *testing.T) {

	tests := map[string]string{
		"@devInTheVoid@mastodon.social": "devInTheVoid",
		"devInTheVoid@mastodon.social":  "devInTheVoid",
		"@localonly":                    "localonly",
		"localonly":                     "localonly",
		"":                              "",
	}

	for username, expected := range tests {
		person := PersonLink{Username: username}
		require.Equal(t, expected, person.LocalUsername(), username)
	}
}

func TestPersonLink_Toot_RemoteAccount(t *testing.T) {

	person := PersonLink{
		Name:       "devInTheVoid",
		Username:   "@devInTheVoid@mastodon.social",
		ProfileURL: "https://mastodon.social/ap/users/117111409165181205",
		IconURL:    "https://mastodon.social/icon.png",
	}

	account := person.Toot("https://example.com")

	// The same ID scheme GetAccount_Lookup hands out for the same account -- not
	// the raw profile URL (which contains slashes and breaks a route if echoed
	// back as an :id).
	require.Equal(t, EncodeRemoteAccountID(person.ProfileURL), account.ID)
	require.NotContains(t, account.ID, "/")

	require.Equal(t, "devInTheVoid", account.Username)
	require.Equal(t, "devInTheVoid@mastodon.social", account.Acct)
	require.NotContains(t, account.Acct, "@mastodon.social@") // no double-qualification
	require.False(t, account.Acct[0] == '@')                  // never a leading "@"
}

func TestPersonLink_Toot_LocalAccount(t *testing.T) {

	userID, _ := primitive.ObjectIDFromHex("000000000000000000000001")

	person := PersonLink{
		UserID:     userID,
		Username:   "localuser",
		ProfileURL: "https://example.com/@localuser",
	}

	account := person.Toot("https://example.com")

	// A local account keeps its short hex UserID -- unaffected by the remote-ID fix
	require.Equal(t, userID.Hex(), account.ID)
}

// TestNormalizeEmailAddress confirms surrounding whitespace is removed and letters are lower-cased.
func TestNormalizeEmailAddress(t *testing.T) {

	// check defines one address and its normalized form
	check := func(name string, input string, want string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, NormalizeEmailAddress(input))
		})
	}

	check("already normal", "alice@example.com", "alice@example.com")
	check("mixed case", "Alice@Example.COM", "alice@example.com")
	check("surrounding spaces, tabs and newlines", " \t\nalice@example.com\r\n ", "alice@example.com")
	check("inner whitespace is kept", "al ice@example.com", "al ice@example.com")
	check("empty", "", "")
	check("whitespace only", "   ", "")
	check("unicode letters are lower-cased", "ÄLICE@EXAMPLE.COM", "älice@example.com")
	check("a non-breaking space is trimmed", " alice@example.com ", "alice@example.com")
}

// FuzzNormalizeEmailAddress confirms normalizing never panics and leaves no surrounding whitespace.
func FuzzNormalizeEmailAddress(f *testing.F) {

	f.Add("Alice@Example.COM")
	f.Add("  spaced@example.com  ")
	f.Add("")
	f.Add("\xff\xfe")
	f.Add("ÄLICE@EXAMPLE.COM")

	f.Fuzz(func(t *testing.T, value string) {
		result := NormalizeEmailAddress(value)

		if result != strings.TrimSpace(result) {
			t.Fatalf("NormalizeEmailAddress(%q) = %q, which has surrounding whitespace", value, result)
		}

		if len(result) > len(strings.ToLower(value)) {
			t.Fatalf("NormalizeEmailAddress(%q) = %q, which is longer than its lower-cased input", value, result)
		}
	})
}

// TestNewPersonLink confirms a new PersonLink is entirely empty.
func TestNewPersonLink(t *testing.T) {
	require.Equal(t, PersonLink{}, NewPersonLink())
	require.True(t, NewPersonLink().IsEmpty())
}

// TestPersonLink_IsEmpty confirms a link is empty only when it has no UserID, no ProfileURL and no Name.
func TestPersonLink_IsEmpty(t *testing.T) {

	// check defines one PersonLink and whether it counts as empty
	check := func(name string, person PersonLink, wantEmpty bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, wantEmpty, person.IsEmpty())
			require.Equal(t, !wantEmpty, person.NotEmpty())
		})
	}

	check("the zero value", PersonLink{}, true)
	check("a UserID alone", PersonLink{UserID: primitive.NewObjectID()}, false)
	check("a ProfileURL alone", PersonLink{ProfileURL: "https://example.com/@a"}, false)
	check("a Name alone", PersonLink{Name: "Alice"}, false)

	// The other four fields do not count toward emptiness
	check("a Username, inbox, email and icon without the rest", PersonLink{
		Username:     "@alice@example.com",
		InboxURL:     "https://example.com/inbox",
		EmailAddress: "alice@example.com",
		IconURL:      "https://example.com/icon.png",
	}, true)
}

// TestPersonLink_HasIconURL confirms any non-empty IconURL counts, even whitespace.
func TestPersonLink_HasIconURL(t *testing.T) {
	require.False(t, PersonLink{}.HasIconURL())
	require.True(t, PersonLink{IconURL: "https://example.com/icon.png"}.HasIconURL())
	require.True(t, PersonLink{IconURL: " "}.HasIconURL())
}

// TestPersonLink_UsernameOrID confirms the fallback order: Username, ProfileURL, EmailAddress, InboxURL.
func TestPersonLink_UsernameOrID(t *testing.T) {

	full := PersonLink{
		Username:     "@alice@example.com",
		ProfileURL:   "https://example.com/@alice",
		EmailAddress: "alice@example.com",
		InboxURL:     "https://example.com/inbox",
	}

	require.Equal(t, "@alice@example.com", full.UsernameOrID())

	full.Username = ""
	require.Equal(t, "https://example.com/@alice", full.UsernameOrID())

	full.ProfileURL = ""
	require.Equal(t, "alice@example.com", full.UsernameOrID())

	full.EmailAddress = ""
	require.Equal(t, "https://example.com/inbox", full.UsernameOrID())

	full.InboxURL = ""
	require.Empty(t, full.UsernameOrID())
}

// TestPersonLink_GetJSONLD confirms the optional name, email and icon appear only when they are set.
func TestPersonLink_GetJSONLD(t *testing.T) {

	// The zero value still reports an id and a type
	require.Equal(t, mapof.Any{"id": "", "type": "Person"}, PersonLink{}.GetJSONLD())

	full := PersonLink{
		UserID:       primitive.NewObjectID(),
		Name:         "Alice",
		Username:     "@alice@example.com",
		ProfileURL:   "https://example.com/@alice",
		InboxURL:     "https://example.com/inbox",
		EmailAddress: "alice@example.com",
		IconURL:      "https://example.com/icon.png",
	}

	// UserID, Username and InboxURL are never published
	require.Equal(t, mapof.Any{
		"id":    "https://example.com/@alice",
		"type":  "Person",
		"name":  "Alice",
		"email": "alice@example.com",
		"icon":  "https://example.com/icon.png",
	}, full.GetJSONLD())
}

// TestPersonLink_GetURL_Edges pins that only "userId" resolves, so every other name parses an empty string.
func TestPersonLink_GetURL_Edges(t *testing.T) {

	person := PersonLink{
		UserID:     objectID("000000000000000000000001"),
		ProfileURL: "https://example.com/@alice",
		InboxURL:   "https://example.com/inbox",
		IconURL:    "https://example.com/icon.png",
	}

	// Looks wrong: GetStringOK knows only "userId", so the URL fields come back as an empty URL.
	for _, name := range []string{"profileUrl", "inboxUrl", "iconUrl", "unknown", ""} {
		result := person.GetURL(name)
		require.NotNil(t, result, "name %q", name)
		require.Equal(t, "", result.String(), "name %q", name)
	}

	// "userId" resolves to the hex ID, which parses as a relative path
	result := person.GetURL("userId")
	require.NotNil(t, result)
	require.Equal(t, "000000000000000000000001", result.Path)
	require.False(t, result.IsAbs())
}

// TestPersonLinkProfileURL confirms the function form returns the ProfileURL field.
func TestPersonLinkProfileURL(t *testing.T) {
	require.Equal(t, "https://example.com/@alice", PersonLinkProfileURL(PersonLink{ProfileURL: "https://example.com/@alice", Name: "Alice"}))
	require.Empty(t, PersonLinkProfileURL(PersonLink{}))
}

// TestPersonLink_MarshalMap confirms every field is written, with a zero UserID as 24 zeroes.
func TestPersonLink_MarshalMap(t *testing.T) {

	require.Equal(t, mapof.Any{
		"userId":       "000000000000000000000000",
		"name":         "",
		"username":     "",
		"profileUrl":   "",
		"inboxUrl":     "",
		"emailAddress": "",
		"iconUrl":      "",
	}, PersonLink{}.MarshalMap())

	person := PersonLink{
		UserID:       objectID("0123456789abcdef01234567"),
		Name:         "Alice",
		Username:     "@alice@example.com",
		ProfileURL:   "https://example.com/@alice",
		InboxURL:     "https://example.com/inbox",
		EmailAddress: "alice@example.com",
		IconURL:      "https://example.com/icon.png",
	}

	require.Equal(t, mapof.Any{
		"userId":       "0123456789abcdef01234567",
		"name":         "Alice",
		"username":     "@alice@example.com",
		"profileUrl":   "https://example.com/@alice",
		"inboxUrl":     "https://example.com/inbox",
		"emailAddress": "alice@example.com",
		"iconUrl":      "https://example.com/icon.png",
	}, person.MarshalMap())
}

// TestPersonLink_UnmarshalMap confirms a map is read field by field, and unusable values become empty.
func TestPersonLink_UnmarshalMap(t *testing.T) {

	t.Run("a marshalled link reads back unchanged", func(t *testing.T) {
		original := PersonLink{
			UserID:       objectID("0123456789abcdef01234567"),
			Name:         "Alice",
			Username:     "@alice@example.com",
			ProfileURL:   "https://example.com/@alice",
			InboxURL:     "https://example.com/inbox",
			EmailAddress: "alice@example.com",
			IconURL:      "https://example.com/icon.png",
		}

		var result PersonLink
		result.UnmarshalMap(original.MarshalMap())
		require.Equal(t, original, result)
	})

	t.Run("an empty map clears every field", func(t *testing.T) {
		result := PersonLink{UserID: primitive.NewObjectID(), Name: "Alice", IconURL: "x"}
		result.UnmarshalMap(mapof.Any{})
		require.Equal(t, PersonLink{}, result)
	})

	t.Run("a nil map clears every field", func(t *testing.T) {
		result := PersonLink{UserID: primitive.NewObjectID(), Name: "Alice"}
		result.UnmarshalMap(nil)
		require.Equal(t, PersonLink{}, result)
	})

	t.Run("a malformed userId becomes the zero ID", func(t *testing.T) {
		var result PersonLink
		result.UnmarshalMap(mapof.Any{"userId": "not-hex", "name": "Alice"})
		require.True(t, result.UserID.IsZero())
		require.Equal(t, "Alice", result.Name)
	})

	t.Run("values of the wrong type do not panic", func(t *testing.T) {
		var result PersonLink
		result.UnmarshalMap(mapof.Any{
			"userId":       12345,
			"name":         nil,
			"username":     []string{"a", "b"},
			"profileUrl":   map[string]any{"x": 1},
			"inboxUrl":     true,
			"emailAddress": 3.5,
			"iconUrl":      struct{}{},
		})

		require.True(t, result.UserID.IsZero())
		require.Empty(t, result.Name)
		require.Empty(t, result.ProfileURL)
		require.Empty(t, result.IconURL)
	})
}

// TestPersonLink_Toot confirms every account field, including the default images for a link with no icon.
func TestPersonLink_Toot(t *testing.T) {

	t.Run("the zero value still yields a usable account", func(t *testing.T) {
		account := PersonLink{}.Toot("https://local.example")

		require.Equal(t, "u_", account.ID)
		require.Empty(t, account.Username)
		require.Empty(t, account.Acct)
		require.Empty(t, account.URL)
		require.Equal(t, "https://local.example"+MastodonDefaultAvatarPath, account.Avatar)
		require.Equal(t, "https://local.example"+MastodonDefaultAvatarPath, account.AvatarStatic)
		require.Equal(t, "https://local.example"+MastodonDefaultHeaderPath, account.Header)

		_, err := time.Parse(mastodonDateFormat, account.CreatedAt)
		require.NoError(t, err)
	})

	t.Run("every field is copied", func(t *testing.T) {
		person := PersonLink{
			Name:       "Alice A.",
			Username:   "@alice@example.com",
			ProfileURL: "https://example.com/@alice",
			IconURL:    "https://example.com/icon.png",
		}

		account := person.Toot("https://local.example")

		require.Equal(t, "https://example.com/@alice", account.URL)
		require.Equal(t, "alice", account.Username)
		require.Equal(t, "alice@example.com", account.Acct)
		require.Equal(t, "Alice A.", account.DisplayName)
		require.Equal(t, "https://example.com/icon.png", account.Avatar)
		require.Equal(t, "https://example.com/icon.png", account.AvatarStatic)
	})
}

// TestPersonLink_LocalUsername_OddShapes pins the result for usernames that are not "@user@domain".
func TestPersonLink_LocalUsername_OddShapes(t *testing.T) {

	tests := map[string]string{
		"@":            "",
		"@@double":     "", // one "@" is trimmed, and the next one is read as the separator
		"user@":        "user",
		"a@b@c":        "a",
		" @padded@x":   " ",
		"üser@exämple": "üser",
	}

	for username, expected := range tests {
		require.Equal(t, expected, PersonLink{Username: username}.LocalUsername(), "username %q", username)
	}
}

// FuzzPersonLink_LocalUsername confirms the local part never contains the "@" separator.
func FuzzPersonLink_LocalUsername(f *testing.F) {

	f.Add("@devInTheVoid@mastodon.social")
	f.Add("localonly")
	f.Add("")
	f.Add("@@double")
	f.Add("\xff@\xfe")

	f.Fuzz(func(t *testing.T, username string) {
		person := PersonLink{Username: username}
		local := person.LocalUsername()

		if strings.Contains(local, "@") {
			t.Fatalf("LocalUsername(%q) = %q, which contains @", username, local)
		}

		if !strings.Contains(username, local) {
			t.Fatalf("LocalUsername(%q) = %q, which is not part of the input", username, local)
		}

		// Toot builds its Acct from the same field and must not panic
		account := person.Toot("")

		if account.Username != local {
			t.Fatalf("Toot username %q differs from LocalUsername %q", account.Username, local)
		}
	})
}

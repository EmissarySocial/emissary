package mastodon

import (
	"net/http"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestSortedProfileFields orders fields by their numeric position, so "10" comes after "2"
func TestSortedProfileFields(t *testing.T) {

	fields := map[string]profileField{
		"10": {Name: "Ten"},
		"2":  {Name: "Two"},
		"0":  {Name: "Zero"},
	}

	result := sortedProfileFields(fields)
	require.Equal(t, []string{"Zero", "Two", "Ten"}, []string{result[0].Name, result[1].Name, result[2].Name})
}

// TestProfileLinksFromFields covers blank rows, bare addresses, kept link data, and refused values
func TestProfileLinksFromFields(t *testing.T) {

	userID := primitive.NewObjectID()
	existing := []model.PersonLink{{Name: "Old label", ProfileURL: "https://example.com/me", UserID: userID}}

	links, err := profileLinksFromFields(existing, []profileField{
		{Name: "Website", Value: " https://example.com/me "},
		{Name: "", Value: ""},
		{Name: "Code", Value: "git.example.com/demo"},
	})

	require.NoError(t, err)
	require.Len(t, links, 2, "a blank row is dropped")
	require.Equal(t, "Website", links[0].Name, "the label is updated")
	require.Equal(t, userID, links[0].UserID, "a link the User already had keeps its other data")
	require.Equal(t, "https://git.example.com/demo", links[1].ProfileURL, "a bare address gets https://")

	// Clearing every field leaves no links
	links, err = profileLinksFromFields(existing, nil)
	require.NoError(t, err)
	require.Empty(t, links)

	// Values Emissary cannot keep as a link are refused, not silently dropped
	for _, field := range []profileField{
		{Name: "Pronouns", Value: "they/them"},
		{Name: "Script", Value: "javascript:alert(1)"},
		{Name: "Email", Value: "mailto:me@example.com"},
		{Name: "Secret", Value: "https://user:hunter2@example.com/me"},
		{Name: "User", Value: "user@example.com/me"},
		{Name: "", Value: "https://example.com"},
	} {
		_, err := profileLinksFromFields(existing, []profileField{field})
		require.Error(t, err, field)
		require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err), field)
	}
}

// TestUser_TootSourceFields confirms the editable fields carry the plain address, not link markup
func TestUser_TootSourceFields(t *testing.T) {

	user := model.NewUser()
	user.Links = append(user.Links,
		model.PersonLink{Name: "Website", ProfileURL: "https://example.com"},
		model.PersonLink{Name: "", ProfileURL: "https://skipped.example"},
	)

	fields := user.TootSourceFields()
	require.Len(t, fields, 1)
	require.Equal(t, "Website", fields[0].Name)
	require.Equal(t, "https://example.com", fields[0].Value)
}

// TestSortedProfileFields_Keys covers empty maps, keys that are not numbers, and keys of both kinds
func TestSortedProfileFields_Keys(t *testing.T) {

	check := func(name string, fields map[string]profileField, want ...string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {

			result := sortedProfileFields(fields)
			names := make([]string, 0, len(result))

			for _, field := range result {
				names = append(names, field.Name)
			}

			require.NotNil(t, result)
			require.Equal(t, append([]string{}, want...), names)
		})
	}

	check("a nil map yields an empty list", nil)
	check("an empty map yields an empty list", map[string]profileField{})
	check("one field comes back alone", map[string]profileField{"0": {Name: "Only"}}, "Only")
	check("numeric keys sort by number", map[string]profileField{"3": {Name: "c"}, "1": {Name: "a"}, "20": {Name: "d"}, "2": {Name: "b"}}, "a", "b", "c", "d")
	check("negative keys sort before zero", map[string]profileField{"0": {Name: "zero"}, "-1": {Name: "minus"}}, "minus", "zero")
	check("keys that are not numbers sort as text", map[string]profileField{"b": {Name: "B"}, "a": {Name: "A"}, "": {Name: "blank"}}, "blank", "A", "B")
	check("a padded number sorts by its value", map[string]profileField{"010": {Name: "ten"}, "9": {Name: "nine"}}, "nine", "ten")
	check("a number too big for an int sorts as text", map[string]profileField{"99999999999999999999": {Name: "huge"}, "5": {Name: "five"}}, "five", "huge")
	check("a number and a word compare as text", map[string]profileField{"x": {Name: "word"}, "7": {Name: "seven"}}, "seven", "word")
}

// TestProfileFieldAddress covers which values count as web addresses, and how each is stored
func TestProfileFieldAddress(t *testing.T) {

	check := func(name string, value string, want string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			address, ok := profileFieldAddress(value)
			require.True(t, ok, "value %q", value)
			require.Equal(t, want, address)
		})
	}

	checkRefused := func(name string, value string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			address, ok := profileFieldAddress(value)
			require.False(t, ok, "value %q", value)
			require.Empty(t, address)
		})
	}

	check("an https address is kept", "https://example.com/me", "https://example.com/me")
	check("an http address is kept", "http://example.com", "http://example.com")
	check("a bare hostname gets https", "example.com", "https://example.com")
	check("a bare address with a path gets https", "example.com/me?x=1#top", "https://example.com/me?x=1#top")
	check("an upper case scheme is lowered and the host is not", "HTTPS://Example.COM/Me", "https://Example.COM/Me")
	check("an IPv4 address counts as a hostname with a dot", "http://127.0.0.1:8080/x", "http://127.0.0.1:8080/x")
	check("a unicode hostname is kept", "https://bücher.example/ü", "https://b%C3%BCcher.example/%C3%BC")
	check("a path with spaces is escaped", "https://example.com/a b", "https://example.com/a%20b")
	check("a hostname ending in a dot is kept", "https://example.com.", "https://example.com.")

	// A sign-in name and password in the address are stored as they were sent, which looks wrong
	check("credentials in the address are kept", "https://user:secret@example.com", "https://user:secret@example.com")

	// A mail address becomes a web address with "mailto" as its sign-in name, which looks wrong
	check("a mailto address is read as a hostname with credentials", "mailto:me@example.com", "https://mailto:me@example.com")
	check("a fediverse handle is read as a hostname with a sign-in name", "@me@example.com", "https://%40me@example.com")

	checkRefused("an empty value", "")
	checkRefused("plain words", "they/them")
	checkRefused("a hostname with no dot", "localhost")
	checkRefused("a hostname with no dot and a port", "http://localhost:8080")
	checkRefused("a javascript address", "javascript:alert(1)")
	checkRefused("an ftp address", "ftp://example.com/file")
	checkRefused("a hostname with a space", "https://exa mple.com")
	checkRefused("a control character", "https://example.com/\x00")
	checkRefused("an invalid percent escape", "https://example.com/%zz")
	checkRefused("an IPv6 address, which has no dot", "https://[::1]/")
	checkRefused("a protocol-relative address", "//example.com")
	checkRefused("a scheme with no host", "https://")
	checkRefused("only a dot for a path", "https:///example.com")

	// A bare address is not prefixed when "://" appears anywhere in it, so this one has no scheme
	checkRefused("a bare address whose query includes another address", "example.com/?next=https://other.example")
}

// TestProfileLinksFromFields_Rows covers each way one row is kept, changed, or refused
func TestProfileLinksFromFields_Rows(t *testing.T) {

	ownerID := primitive.NewObjectID()
	existing := []model.PersonLink{
		{Name: "Old", ProfileURL: "https://example.com/me", UserID: ownerID},
		{Name: "Twin", ProfileURL: "https://example.com/me", UserID: primitive.NewObjectID()},
	}

	checkRefused := func(name string, field profileField, message string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			links, err := profileLinksFromFields(existing, []profileField{{Name: "Fine", Value: "example.com"}, field})
			require.Nil(t, links, "nothing is returned when one row is refused")
			require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
			require.Equal(t, message, derp.Message(err))
		})
	}

	checkRefused("a value with a blank label", profileField{Name: " \t ", Value: "https://example.com"}, "Each profile field needs a label")
	checkRefused("a label with a blank value", profileField{Name: "Website", Value: "   "}, "Profile fields on this server must be web addresses")
	checkRefused("a label with words for a value", profileField{Name: "Pronouns", Value: "she/her"}, "Profile fields on this server must be web addresses")

	t.Run("no fields yield an empty list, not nil", func(t *testing.T) {
		links, err := profileLinksFromFields(nil, []profileField{})
		require.NoError(t, err)
		require.NotNil(t, links)
		require.Empty(t, links)
	})

	t.Run("rows of only spaces are dropped", func(t *testing.T) {
		links, err := profileLinksFromFields(nil, []profileField{{Name: "  ", Value: "\t\n"}, {}})
		require.NoError(t, err)
		require.Empty(t, links)
	})

	t.Run("a new link starts empty except for its label and address", func(t *testing.T) {
		links, err := profileLinksFromFields(nil, []profileField{{Name: "  Site  ", Value: "  example.org  "}})
		require.NoError(t, err)
		require.Equal(t, []model.PersonLink{{Name: "Site", ProfileURL: "https://example.org"}}, links)
	})

	t.Run("a bare address matches the stored link it normalizes to, and the first match wins", func(t *testing.T) {
		links, err := profileLinksFromFields(existing, []profileField{{Name: "New", Value: "example.com/me"}})
		require.NoError(t, err)
		require.Equal(t, []model.PersonLink{{Name: "New", ProfileURL: "https://example.com/me", UserID: ownerID}}, links)
		require.Equal(t, "Old", existing[0].Name, "the stored links are not changed")
	})

	t.Run("the same address sent twice is kept twice, in order", func(t *testing.T) {
		links, err := profileLinksFromFields(existing, []profileField{{Name: "One", Value: "https://example.com/me"}, {Name: "Two", Value: "https://example.com/me"}})
		require.NoError(t, err)
		require.Len(t, links, 2)
		require.Equal(t, "One", links[0].Name)
		require.Equal(t, "Two", links[1].Name)
		require.Equal(t, ownerID, links[1].UserID)
	})

	t.Run("an address that differs only by a trailing slash is a new link", func(t *testing.T) {
		links, err := profileLinksFromFields(existing, []profileField{{Name: "Slash", Value: "https://example.com/me/"}})
		require.NoError(t, err)
		require.Equal(t, []model.PersonLink{{Name: "Slash", ProfileURL: "https://example.com/me/"}}, links)
	})
}

// FuzzProfileFieldAddress confirms an accepted value is always an http(s) address that is accepted again unchanged
func FuzzProfileFieldAddress(f *testing.F) {

	for _, seed := range []string{"", "example.com", "https://example.com/me", "HTTPS://Example.COM", "javascript:alert(1)", "https://exa mple.com", "example.com/?next=https://other.example", "https://[::1]/", "//example.com", "https://user:secret@example.com", "\xff\xfe.com", "https://example.com/%zz"} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, value string) {

		address, ok := profileFieldAddress(value)

		if !ok {
			require.Empty(t, address)
			return
		}

		require.True(t, strings.HasPrefix(address, "https://") || strings.HasPrefix(address, "http://"), "address %q from %q", address, value)

		again, ok := profileFieldAddress(address)
		require.True(t, ok, "address %q from %q is refused the second time", address, value)
		require.Equal(t, address, again)
	})
}

// FuzzProfileLinksFromFields confirms any one row is either refused with a 422 or kept as at most one link
func FuzzProfileLinksFromFields(f *testing.F) {

	f.Add("Website", "example.com")
	f.Add("", "")
	f.Add(" ", "https://example.com")
	f.Add("Pronouns", "they/them")
	f.Add("\xff", "\x00")

	f.Fuzz(func(t *testing.T, name string, value string) {

		links, err := profileLinksFromFields(nil, []profileField{{Name: name, Value: value}})

		if err != nil {
			require.Nil(t, links)
			require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
			return
		}

		require.LessOrEqual(t, len(links), 1)

		for _, link := range links {
			require.Equal(t, strings.TrimSpace(name), link.Name)
			require.NotEmpty(t, link.ProfileURL)
		}
	})
}

// FuzzSortedProfileFields confirms sorting keeps every field and never panics, whatever the keys are
func FuzzSortedProfileFields(f *testing.F) {

	f.Add("0", "1", "10")
	f.Add("", "a", "-1")
	f.Add("99999999999999999999", "+5", "\xff")

	f.Fuzz(func(t *testing.T, first string, second string, third string) {

		fields := map[string]profileField{first: {Name: first}, second: {Name: second}, third: {Name: third}}
		result := sortedProfileFields(fields)

		require.Len(t, result, len(fields))

		for _, field := range result {
			require.Contains(t, fields, field.Name)
		}
	})
}

package asnormalizer

import (
	"testing"
	"time"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/stretchr/testify/require"
)

// toolsEmptyActor is what Actor returns for a document with no properties
func toolsEmptyActor() map[string]any {
	return map[string]any{
		"type":              "Unknown",
		"id":                "",
		"name":              "",
		"preferredUsername": "",
		"summary":           "",
		"image":             toolsEmptyImage(),
		"icon":              toolsEmptyImage(),
		"tag":               []map[string]any{},
		"url":               "",
		"endpoints":         nil,
		"attachment":        nil,
		"inbox":             "",
		"outbox":            nil,
		"liked":             "",
		"featured":          "",
		"followers":         "",
		"following":         "",
		"publicKey":         nil,
	}
}

// TestActor_FullDocument pins every property that Actor copies from a complete profile
func TestActor_FullDocument(t *testing.T) {

	document := streams.NewDocument(map[string]any{
		"type":              "Person",
		"id":                "https://example.com/users/a",
		"name":              "A",
		"preferredUsername": "a",
		"summary":           "<p>hi</p><script>x</script>",
		"image":             map[string]any{"type": "Image", "url": "https://example.com/i.png", "width": 10, "height": 20, "mediaType": "image/png", "summary": "s"},
		"icon":              "https://example.com/icon.png",
		"tag":               []any{map[string]any{"type": "Hashtag", "name": "#x", "href": "https://example.com/t/x"}},
		"url":               "https://example.com/@a",
		"endpoints":         map[string]any{"sharedInbox": "https://example.com/inbox"},
		"attachment":        []any{map[string]any{"type": "PropertyValue", "name": "site", "value": "x"}},
		"inbox":             "https://example.com/users/a/inbox",
		"outbox":            map[string]any{"type": "OrderedCollection", "id": "https://example.com/users/a/outbox"},
		"liked":             "https://example.com/users/a/liked",
		"featured":          "https://example.com/users/a/featured",
		"followers":         "https://example.com/users/a/followers",
		"following":         "https://example.com/users/a/following",
		"publicKey":         map[string]any{"id": "https://example.com/users/a#main-key", "owner": "https://example.com/users/a", "publicKeyPem": "PEM"},
		"published":         "2020-08-27T00:00:00Z",
		"migration":         map[string]any{"a": "b", "n": 7},
		"keyPackages":       "https://example.com/users/a/keyPackages",
		"unknownProperty":   "dropped",
	})

	require.Equal(t, map[string]any{
		"type":              "Person",
		"id":                "https://example.com/users/a",
		"name":              "A",
		"preferredUsername": "a",
		"summary":           "hi",
		"image":             map[string]any{"href": "https://example.com/i.png", "height": 20, "width": 10, "mediaType": "image/png", "summary": "s"},
		"icon":              map[string]any{"href": "https://example.com/icon.png", "height": 0, "width": 0, "mediaType": "", "summary": ""},
		"tag":               []map[string]any{{"type": "Hashtag", "name": "#x", "href": "https://example.com/t/x"}},
		"url":               "https://example.com/@a",
		"endpoints":         map[string]any{"sharedInbox": "https://example.com/inbox"},
		"attachment":        []any{map[string]any{"type": "PropertyValue", "name": "site", "value": "x"}},
		"inbox":             "https://example.com/users/a/inbox",
		"outbox":            map[string]any{"type": "OrderedCollection", "id": "https://example.com/users/a/outbox"},
		"liked":             "https://example.com/users/a/liked",
		"featured":          "https://example.com/users/a/featured",
		"followers":         "https://example.com/users/a/followers",
		"following":         "https://example.com/users/a/following",
		"publicKey":         map[string]any{"id": "https://example.com/users/a#main-key", "publicKeyPem": "PEM"},
		"published":         time.Date(2020, time.August, 27, 0, 0, 0, 0, time.UTC),
		"migration":         map[string]string{"a": "b", "n": "7"},
		"keyPackages":       "https://example.com/users/a/keyPackages",
	}, Actor(document))
}

// TestActor_EmptyShapes pins the result for documents that are not a profile at all
func TestActor_EmptyShapes(t *testing.T) {

	t.Run("a nil document yields the empty actor", func(t *testing.T) {
		require.Equal(t, toolsEmptyActor(), Actor(streams.NilDocument()))
	})

	t.Run("the zero Document yields the empty actor", func(t *testing.T) {
		require.Equal(t, toolsEmptyActor(), Actor(streams.Document{}))
	})

	t.Run("an empty map yields the empty actor", func(t *testing.T) {
		require.Equal(t, toolsEmptyActor(), Actor(streams.NewDocument(map[string]any{})))
	})

	t.Run("a bare URL with no client keeps only its id", func(t *testing.T) {
		want := toolsEmptyActor()
		want["id"] = "https://example.com/users/a"
		require.Equal(t, want, Actor(streams.NewDocument("https://example.com/users/a")))
	})

	t.Run("a list reads as its first item", func(t *testing.T) {
		want := toolsEmptyActor()
		want["type"] = "Person"
		want["id"] = "https://example.com/1"

		document := streams.NewDocument([]any{
			map[string]any{"type": "Person", "id": "https://example.com/1"},
			map[string]any{"type": "Group", "id": "https://example.com/2"},
		})

		require.Equal(t, want, Actor(document))
	})

	t.Run("a number yields the empty actor", func(t *testing.T) {
		require.Equal(t, toolsEmptyActor(), Actor(streams.NewDocument(42)))
	})
}

// TestActor_OddProperties pins how wrongly-typed properties are read
func TestActor_OddProperties(t *testing.T) {

	// check normalizes a Person with one extra property and compares one key of the result
	check := func(name string, property string, value any, key string, want any) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			result := Actor(streams.NewDocument(map[string]any{"type": "Person", property: value}))
			require.Equal(t, want, result[key])
		})
	}

	// checkAbsent normalizes a Person with one extra property and confirms a key is not stored
	checkAbsent := func(name string, property string, value any, key string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			result := Actor(streams.NewDocument(map[string]any{"type": "Person", property: value}))
			require.NotContains(t, result, key)
		})
	}

	check("a list of types keeps the first", "type", []any{"Service", "Person"}, "type", "Service")
	check("a numeric id is stringified", "id", 7, "id", "7")
	check("a list of names keeps the first", "name", []any{"x", "y"}, "name", "x")
	check("a list of inboxes keeps the first", "inbox", []any{"https://a.example/1", "https://a.example/2"}, "inbox", "https://a.example/1")
	check("a numeric outbox is kept raw", "outbox", 7, "outbox", 7)
	check("an outbox list is kept raw", "outbox", []any{"a", "b"}, "outbox", []any{"a", "b"})
	check("a string tag becomes an href-only tag", "tag", "str", "tag", []map[string]any{{"type": "Unknown", "href": "str", "name": ""}})
	check("a string endpoints value is kept raw", "endpoints", "https://example.com/endpoints", "endpoints", "https://example.com/endpoints")
	check("a string attachment is kept raw", "attachment", "https://example.com/a", "attachment", "https://example.com/a")

	// A collection embedded as an object is reduced to its address
	check("a followers object is reduced to its id", "followers", map[string]any{"id": "https://example.com/followers"}, "followers", "https://example.com/followers")
	check("a following object is reduced to its id", "following", map[string]any{"id": "https://example.com/following"}, "following", "https://example.com/following")
	check("an inbox object is reduced to its id", "inbox", map[string]any{"id": "https://example.com/inbox"}, "inbox", "https://example.com/inbox")

	check("the widest of several icons is not chosen, the first is", "icon", []any{
		map[string]any{"url": "https://e.example/1.png", "width": 5},
		map[string]any{"url": "https://e.example/2.png", "width": 50},
	}, "icon", map[string]any{"href": "https://e.example/1.png", "height": 0, "width": 5, "mediaType": "", "summary": ""})

	check("a bare URL public key keeps its id and an empty PEM", "publicKey", "https://example.com/key", "publicKey", map[string]any{"id": "https://example.com/key", "publicKeyPem": ""})
	check("an empty public key object is nil", "publicKey", map[string]any{}, "publicKey", nil)
	check("a list of public keys keeps the first", "publicKey", []any{
		map[string]any{"id": "https://example.com/k1", "publicKeyPem": "ONE"},
		map[string]any{"id": "https://example.com/k2", "publicKeyPem": "TWO"},
	}, "publicKey", map[string]any{"id": "https://example.com/k1", "publicKeyPem": "ONE"})
	check("a null public key is nil", "publicKey", nil, "publicKey", nil)

	check("a string migration becomes an empty map", "migration", "str", "migration", map[string]string{})
	checkAbsent("an empty migration map is not stored", "migration", map[string]any{}, "migration")
	checkAbsent("a null migration is not stored", "migration", nil, "migration")

	checkAbsent("an unparseable published date is not stored", "published", "garbage", "published")
	checkAbsent("an empty published date is not stored", "published", "", "published")
	check("a numeric published date is read as a Unix time", "published", 1598486400, "published", time.Unix(1598486400, 0).UTC())

	check("a string true approves followers by hand", "manuallyApprovesFollowers", "true", "manuallyApprovesFollowers", true)
	checkAbsent("a string false stores nothing", "manuallyApprovesFollowers", "false", "manuallyApprovesFollowers")
	checkAbsent("a null approval setting stores nothing", "manuallyApprovesFollowers", nil, "manuallyApprovesFollowers")
	check("a numeric 1 opts into discovery", "discoverable", 1, "discoverable", true)
	checkAbsent("a numeric 0 stores nothing", "discoverable", 0, "discoverable")

	check("a movedTo string is kept", "movedTo", "https://new.example/a", "movedTo", "https://new.example/a")
	checkAbsent("an empty movedTo is not stored", "movedTo", "", "movedTo")
	checkAbsent("a movedTo object is not stored", "movedTo", map[string]any{"id": "https://new.example/a"}, "movedTo")
	check("a movedTo list keeps the first", "movedTo", []any{"https://new.example/a", "https://new.example/b"}, "movedTo", "https://new.example/a")

	check("key packages are kept raw", "keyPackages", map[string]any{"id": "https://example.com/kp", "totalItems": 2}, "keyPackages", map[string]any{"id": "https://example.com/kp", "totalItems": 2})
	checkAbsent("null key packages are not stored", "keyPackages", nil, "keyPackages")
}

// TestActor_SummaryIsSanitized pins that markup hannibal strips never reaches the result
func TestActor_SummaryIsSanitized(t *testing.T) {

	result := Actor(streams.NewDocument(map[string]any{
		"type":    "Person",
		"name":    "<b>Bold</b> Name",
		"summary": `<p onclick="x()">bio</p><script>alert(1)</script><a href="javascript:alert(1)">link</a>`,
	}))

	require.NotContains(t, result["summary"], "script")
	require.NotContains(t, result["summary"], "onclick")
	require.NotContains(t, result["summary"], "javascript:")
	require.Contains(t, result["summary"], "bio")
}

// TestActor_BareURLLoadsThroughItsClient pins that a bare URL with a client is fetched once per property read
func TestActor_BareURLLoadsThroughItsClient(t *testing.T) {

	const actorURL = "https://example.com/users/a"

	client := toolsNewClient(map[string]map[string]any{
		actorURL: {"type": "Person", "id": actorURL, "name": "A", "inbox": actorURL + "/inbox"},
	})

	result := Actor(streams.NewDocument(actorURL, streams.WithClient(client)))

	require.Equal(t, "Person", result["type"])
	require.Equal(t, actorURL, result["id"])
	require.Equal(t, "A", result["name"])
	require.Equal(t, actorURL+"/inbox", result["inbox"])

	for _, loaded := range client.loaded {
		require.Equal(t, actorURL, loaded, "only the actor itself is fetched")
	}
}

// TestActorSummary pins the nine properties of an embedded actor
func TestActorSummary(t *testing.T) {

	t.Run("a full profile keeps only its public face", func(t *testing.T) {

		document := streams.NewDocument(map[string]any{
			"type":              "Person",
			"id":                "https://example.com/users/a",
			"name":              "A",
			"preferredUsername": "a",
			"summary":           "bio",
			"image":             map[string]any{"href": "https://example.com/i.png", "url": "https://example.com/ignored.png"},
			"icon":              map[string]any{"url": "https://example.com/icon.png", "width": "32", "height": 32.0},
			"tag":               []any{map[string]any{"type": "Emoji", "name": ":x:", "icon": map[string]any{"url": "https://example.com/x.png"}}},
			"url":               "https://example.com/@a",
			"inbox":             "https://example.com/users/a/inbox",
			"followers":         "https://example.com/users/a/followers",
			"publicKey":         map[string]any{"id": "k", "publicKeyPem": "PEM"},
			"published":         "2020-08-27T00:00:00Z",
		})

		require.Equal(t, map[string]any{
			"type":              "Person",
			"id":                "https://example.com/users/a",
			"name":              "A",
			"preferredUsername": "a",
			"summary":           "bio",
			"image":             map[string]any{"href": "https://example.com/i.png", "height": 0, "width": 0, "mediaType": "", "summary": ""},
			"icon":              map[string]any{"href": "https://example.com/icon.png", "height": 32, "width": 32, "mediaType": "", "summary": ""},
			"tag":               []map[string]any{{"type": "Emoji", "href": "", "name": ":x:", "icon": "https://example.com/x.png"}},
			"url":               "https://example.com/@a",
		}, ActorSummary(document))
	})

	empty := map[string]any{
		"type":              "Unknown",
		"id":                "",
		"name":              "",
		"preferredUsername": "",
		"summary":           "",
		"image":             toolsEmptyImage(),
		"icon":              toolsEmptyImage(),
		"tag":               []map[string]any{},
		"url":               "",
	}

	t.Run("a nil document yields the empty summary", func(t *testing.T) {
		require.Equal(t, empty, ActorSummary(streams.NilDocument()))
	})

	t.Run("the zero Document yields the empty summary", func(t *testing.T) {
		require.Equal(t, empty, ActorSummary(streams.Document{}))
	})

	t.Run("a bare URL with no client keeps only its id", func(t *testing.T) {
		result := ActorSummary(streams.NewDocument("https://example.com/users/a"))
		require.Equal(t, "https://example.com/users/a", result["id"])
		require.Equal(t, "Unknown", result["type"])
		require.Len(t, result, 9)
	})
}

// FuzzActor feeds arbitrary JSON to Actor and ActorSummary and checks the fixed shape of the result
func FuzzActor(f *testing.F) {

	f.Add(`{"type":"Person","id":"https://example.com/users/a","name":"A","publicKey":{"id":"k","publicKeyPem":"PEM"}}`)
	f.Add(`{"type":["Person","Service"],"id":7,"name":["x","y"],"publicKey":"https://example.com/key","migration":"str","published":"garbage"}`)
	f.Add(`{"icon":[{"url":"a","width":5},{"url":"b","width":50}],"tag":"str","outbox":7,"endpoints":[[]],"keyPackages":[null]}`)
	f.Add(`[{"type":"Person"},{"type":"Group"}]`)
	f.Add(`"https://example.com/users/a"`)
	f.Add(`{"published":99999999999999999999,"manuallyApprovesFollowers":"yes","discoverable":[true],"movedTo":{"id":"x"}}`)
	f.Add(`{"tag":[{"type":"Emoji","rel":["--emissary-x"],"icon":{"url":"javascript:alert(1)"}}],"summary":"<script>x</script>"}`)
	f.Add(`null`)
	f.Add(`{"migration":{"a":{"b":[1,2,{"c":null}]}},"image":{"url":{"href":["x"]}}}`)

	f.Fuzz(func(t *testing.T, input string) {

		document := toolsParseJSON(t, input)

		actor := Actor(document)
		summary := ActorSummary(document)

		// The summary is always these nine keys, and the full actor always includes them
		require.Len(t, summary, 9)

		for key, value := range summary {
			require.Contains(t, actor, key)
			require.Equal(t, value, actor[key], "Actor and ActorSummary disagree on %q", key)
		}

		// Collection addresses are always strings, and a stored flag is always TRUE
		for _, key := range []string{"type", "id", "inbox", "liked", "featured", "followers", "following"} {
			require.IsType(t, "", actor[key], key)
		}

		for _, key := range []string{"manuallyApprovesFollowers", "discoverable"} {
			if value, exists := actor[key]; exists {
				require.Equal(t, true, value, key)
			}
		}

		if movedTo, exists := actor["movedTo"]; exists {
			require.NotEmpty(t, movedTo)
		}
	})
}

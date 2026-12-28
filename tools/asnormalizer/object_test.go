package asnormalizer

import (
	"testing"
	"time"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/stretchr/testify/require"
)

func hashtagNote() map[string]any {
	return map[string]any{
		"type":    "Note",
		"id":      "https://example.com/notes/1",
		"content": "hello #cats",
		"tag": []any{
			map[string]any{"type": "Hashtag", "href": "https://example.com/tags/cats", "name": "#cats"},
		},
	}
}

// A post's tags belong to the post itself, so they must survive when the post
// arrives wrapped in a Create.
func TestObject_KeepsTagsOfWrappedPost(t *testing.T) {

	wrapper := streams.NewDocument(map[string]any{
		"id":     "https://example.com/activities/1",
		"type":   "Create",
		"actor":  "https://example.com/users/alice",
		"object": hashtagNote(),
	})

	tags, ok := Object(nil, wrapper)["tag"].([]map[string]any)

	require.True(t, ok)
	require.Len(t, tags, 1)
	require.Equal(t, "Hashtag", tags[0]["type"])
	require.Equal(t, "#cats", tags[0]["name"])
	require.Equal(t, "https://example.com/tags/cats", tags[0]["href"])
}

func TestObject_KeepsTagsOfUnwrappedPost(t *testing.T) {

	tags, ok := Object(nil, streams.NewDocument(hashtagNote()))["tag"].([]map[string]any)

	require.True(t, ok)
	require.Len(t, tags, 1)
}

// emojiNote is a post whose tags include a custom emoji, a javascript: emoji, and a hashtag that carries an icon.
func emojiNote() map[string]any {
	return map[string]any{
		"type":    "Note",
		"id":      "https://example.com/notes/2",
		"content": "hello :blobcat:",
		"tag": []any{
			map[string]any{"type": "Emoji", "id": "https://example.com/emojis/1", "name": ":blobcat:",
				"icon": map[string]any{"type": "Image", "url": "https://cdn.example.com/blobcat.png"}},
			map[string]any{"type": "Emoji", "id": "https://example.com/emojis/2", "name": ":bad:",
				"icon": map[string]any{"type": "Image", "url": "javascript:alert(1)"}},
			map[string]any{"type": "Hashtag", "href": "https://example.com/tags/cats", "name": "#cats",
				"icon": map[string]any{"type": "Image", "url": "https://cdn.example.com/ignored.png"}},
		},
	}
}

// TestObject_KeepsTheImageOfACustomEmoji confirms an emoji tag keeps its image URL, and that nothing else does.
func TestObject_KeepsTheImageOfACustomEmoji(t *testing.T) {

	tags, ok := Object(nil, streams.NewDocument(emojiNote()))["tag"].([]map[string]any)

	require.True(t, ok)
	require.Len(t, tags, 3)

	require.Equal(t, "https://cdn.example.com/blobcat.png", tags[0]["icon"])
	require.Equal(t, "https://example.com/emojis/1", tags[0]["href"])
	require.NotContains(t, tags[1], "icon", "an emoji image that is not a web address is dropped")
	require.NotContains(t, tags[2], "icon", "only emoji keep an image")
}

// TestObject_KeepsEditTimeTotalsAndAttachmentNames confirms the properties the Mastodon API reads survive ingest.
func TestObject_KeepsEditTimeTotalsAndAttachmentNames(t *testing.T) {

	note := streams.NewDocument(map[string]any{
		"type":       "Note",
		"id":         "https://example.com/notes/3",
		"content":    "hello",
		"updated":    "2026-10-01T12:30:00Z",
		"likes":      map[string]any{"type": "Collection", "totalItems": 7},
		"shares":     map[string]any{"type": "Collection", "totalItems": 3},
		"attachment": []any{map[string]any{"type": "Image", "url": "https://cdn.example.com/a.png", "name": "A cat on a sofa"}},
	})

	result := Object(nil, note)

	require.NotNil(t, result["updated"])
	require.Equal(t, map[string]any{"totalItems": int64(7)}, result["likes"])
	require.Equal(t, map[string]any{"totalItems": int64(3)}, result["shares"])

	attachments, ok := result["attachment"].([]map[string]any)
	require.True(t, ok)
	require.Equal(t, "A cat on a sofa", attachments[0]["name"])

	// A post that reports nothing stores nothing
	plain := Object(nil, streams.NewDocument(map[string]any{"type": "Note", "id": "https://example.com/notes/4", "content": "hi"}))
	require.NotContains(t, plain, "likes")
	require.NotContains(t, plain, "shares")
	require.NotContains(t, plain, "updated")
}

// TestActor_KeepsJoinDateAndApprovalSetting confirms an account's creation date and its hand-approval setting survive ingest.
func TestActor_KeepsJoinDateAndApprovalSetting(t *testing.T) {

	locked := Actor(streams.NewDocument(map[string]any{
		"type":                      "Person",
		"id":                        "https://example.com/users/ben",
		"preferredUsername":         "ben",
		"published":                 "2020-08-27T00:00:00Z",
		"manuallyApprovesFollowers": true,
	}))

	require.NotNil(t, locked["published"])
	require.Equal(t, true, locked["manuallyApprovesFollowers"])

	open := Actor(streams.NewDocument(map[string]any{
		"type":                      "Person",
		"id":                        "https://example.com/users/amy",
		"manuallyApprovesFollowers": false,
	}))

	require.NotContains(t, open, "published", "no date is stored when the account has none")
	require.NotContains(t, open, "manuallyApprovesFollowers", "only a locked account stores the setting")
}

// TestActor_KeepsDiscoveryAndMove confirms an account's discovery opt-in and the account it moved to survive ingest
func TestActor_KeepsDiscoveryAndMove(t *testing.T) {

	moved := Actor(streams.NewDocument(map[string]any{
		"type":         "Person",
		"id":           "https://old.example/users/ben",
		"discoverable": true,
		"movedTo":      "https://new.example/users/ben",
	}))

	require.Equal(t, true, moved["discoverable"])
	require.Equal(t, "https://new.example/users/ben", moved["movedTo"])

	plain := Actor(streams.NewDocument(map[string]any{
		"type": "Person",
		"id":   "https://example.com/users/amy",
	}))

	require.NotContains(t, plain, "discoverable", "only an opted-in account stores the setting")
	require.NotContains(t, plain, "movedTo")
}

// toolsPublished is the fixed publish time used by the Object tests
const toolsPublished = "2026-01-02T03:04:05Z"

// toolsPlainNote is what Object returns for a Note with only an id, content, and publish time
func toolsPlainNote() map[string]any {
	return map[string]any{
		"type":         "Note",
		"id":           "https://example.com/n/1",
		"url":          "https://example.com/n/1",
		"actor":        "",
		"attributedTo": "",
		"inReplyTo":    "",
		"replies":      "",
		"name":         "",
		"context":      "",
		"summary":      "",
		"content":      "hi",
		"published":    time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC),
		"tag":          []map[string]any{},
	}
}

// toolsNote returns a Note with an id, content, and publish time, plus the given extra properties
func toolsNote(extra map[string]any) map[string]any {

	result := map[string]any{"type": "Note", "id": "https://example.com/n/1", "content": "hi", "published": toolsPublished}

	for key, value := range extra {
		result[key] = value
	}

	return result
}

// TestObject_NotAnObject pins the documents that Object refuses to normalize
func TestObject_NotAnObject(t *testing.T) {

	// check defines one refused document
	check := func(name string, input any) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Nil(t, Object(nil, streams.NewDocument(input)))
		})
	}

	check("nil", nil)
	check("an empty map", map[string]any{})
	check("a bare URL with no client", "https://example.com/n/1")
	check("a number", 42)
	check("an empty list", []any{})
	check("a document with no type", map[string]any{"id": "https://example.com/n/1", "content": "hi"})
	check("an actor", map[string]any{"type": "Person", "id": "https://example.com/u"})
	check("an activity with no object", map[string]any{"type": "Create", "id": "https://example.com/a/1"})
	check("an activity whose object is a bare URL", map[string]any{"type": "Create", "id": "https://example.com/a/1", "object": "https://example.com/n/1"})
	check("an activity whose object is an actor", map[string]any{"type": "Follow", "id": "https://example.com/a/1", "object": map[string]any{"type": "Person", "id": "https://example.com/u"}})
	check("a lower case type", map[string]any{"type": "note", "id": "https://example.com/n/1"})
	check("an unknown type", map[string]any{"type": "Frobnicate", "id": "https://example.com/n/1"})

	t.Run("the zero Document", func(t *testing.T) {
		require.Nil(t, Object(nil, streams.Document{}))
	})
}

// TestObject_PlainNote pins every key stored for the smallest useful Note
func TestObject_PlainNote(t *testing.T) {
	require.Equal(t, toolsPlainNote(), Object(nil, streams.NewDocument(toolsNote(nil))))
}

// TestObject_FullNote pins every property that Object copies from a complete post
func TestObject_FullNote(t *testing.T) {

	note := streams.NewDocument(toolsNote(map[string]any{
		"url":          "https://example.com/@a/1",
		"actor":        "https://example.com/u/x",
		"attributedTo": "https://example.com/u/a",
		"inReplyTo":    "https://example.com/n/0",
		"replies":      map[string]any{"id": "https://example.com/n/1/replies", "type": "Collection"},
		"name":         "N",
		"context":      "https://example.com/c/1",
		"conversation": "tag:conv",
		"summary":      "S",
		"content":      "<p>C</p>",
		"updated":      "2026-02-03T04:05:06Z",
		"to":           "https://www.w3.org/ns/activitystreams#Public",
		"tag":          []any{map[string]any{"type": "Mention", "href": "https://example.com/u/b", "name": "@b"}},
		"likes":        map[string]any{"totalItems": 7},
		"shares":       map[string]any{"totalItems": 3},
		"icon":         "https://e.example/icon.png",
		"attachment": []any{
			map[string]any{"type": "Document", "mediaType": "video/mp4", "url": "https://e.example/v.mp4"},
			map[string]any{"type": "Document", "mediaType": "image/png", "url": "https://e.example/a.png", "width": 5, "height": 6, "content": "alt"},
			map[string]any{"type": "Document", "mediaType": "image/jpeg", "url": "https://e.example/b.jpg", "width": 50},
		},
		"sensitive": true,
	}))

	require.Equal(t, map[string]any{
		"type":         "Note",
		"id":           "https://example.com/n/1",
		"url":          "https://example.com/@a/1",
		"actor":        "https://example.com/u/x",
		"attributedTo": "https://example.com/u/a",
		"inReplyTo":    "https://example.com/n/0",
		"replies":      "https://example.com/n/1/replies",
		"name":         "N",
		"context":      "https://example.com/c/1",
		"summary":      "S",
		"content":      "<p>C</p>",
		"published":    time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC),
		"updated":      time.Date(2026, time.February, 3, 4, 5, 6, 0, time.UTC),
		"visibility":   "public",
		"tag":          []map[string]any{{"type": "Mention", "href": "https://example.com/u/b", "name": "@b"}},
		"likes":        map[string]any{"totalItems": int64(7)},
		"shares":       map[string]any{"totalItems": int64(3)},
		"icon":         map[string]any{"href": "https://e.example/icon.png", "height": 0, "width": 0, "mediaType": "", "summary": ""},

		// The widest image at or after the first image attachment becomes the post's image
		"image": map[string]any{"href": "https://e.example/b.jpg", "height": 0, "width": 50, "mediaType": "image/jpeg", "summary": ""},
		"attachment": []map[string]any{
			{"type": "Document", "name": "", "mediaType": "video/mp4", "url": "https://e.example/v.mp4", "height": 0, "width": 0, "content": ""},
			{"type": "Document", "name": "", "mediaType": "image/png", "url": "https://e.example/a.png", "height": 6, "width": 5, "content": "alt"},
			{"type": "Document", "name": "", "mediaType": "image/jpeg", "url": "https://e.example/b.jpg", "height": 0, "width": 50, "content": ""},
		},
	}, Object(nil, note))
}

// TestObject_SingleProperties pins how one property at a time changes the plain result
func TestObject_SingleProperties(t *testing.T) {

	// check normalizes a Note with extra properties and compares one key of the result
	check := func(name string, extra map[string]any, key string, want any) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			result := Object(nil, streams.NewDocument(toolsNote(extra)))
			require.Equal(t, want, result[key])
		})
	}

	// checkAbsent normalizes a Note with extra properties and confirms a key is not stored
	checkAbsent := func(name string, extra map[string]any, key string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			result := Object(nil, streams.NewDocument(toolsNote(extra)))
			require.NotContains(t, result, key)
		})
	}

	check("the actor stands in for a missing attributedTo", map[string]any{"actor": "https://example.com/u/x"}, "attributedTo", "https://example.com/u/x")
	check("an attributedTo object is reduced to its id", map[string]any{"attributedTo": map[string]any{"id": "https://example.com/u/a", "name": "A"}}, "attributedTo", "https://example.com/u/a")
	check("a list of authors keeps the first", map[string]any{"attributedTo": []any{"https://example.com/u/a", "https://example.com/u/b"}}, "attributedTo", "https://example.com/u/a")
	check("attributedTo does not fill in the actor", map[string]any{"attributedTo": "https://example.com/u/a"}, "actor", "")
	check("an inReplyTo object is reduced to its id", map[string]any{"inReplyTo": map[string]any{"id": "https://example.com/n/0", "content": "parent"}}, "inReplyTo", "https://example.com/n/0")
	check("a replies URL is kept", map[string]any{"replies": "https://example.com/n/1/replies"}, "replies", "https://example.com/n/1/replies")
	check("a conversation stands in for a missing context", map[string]any{"conversation": "tag:example.com,2026:conv"}, "context", "tag:example.com,2026:conv")
	check("a context wins over a conversation", map[string]any{"context": "https://example.com/c/1", "conversation": "tag:conv"}, "context", "https://example.com/c/1")
	check("a url list keeps the first", map[string]any{"url": []any{"https://example.com/@a/1", "https://example.com/other"}}, "url", "https://example.com/@a/1")
	check("a list of types keeps the first", map[string]any{"type": []any{"Article", "Note"}}, "type", "Article")

	checkAbsent("zero likes are not stored", map[string]any{"likes": map[string]any{"totalItems": 0}}, "likes")
	checkAbsent("negative likes are not stored", map[string]any{"likes": map[string]any{"totalItems": -4}}, "likes")
	checkAbsent("a likes URL with no client is not stored", map[string]any{"likes": "https://example.com/n/1/likes"}, "likes")
	checkAbsent("a likes number is not stored", map[string]any{"likes": 9}, "likes")
	check("a string total is counted", map[string]any{"shares": map[string]any{"totalItems": "12"}}, "shares", map[string]any{"totalItems": int64(12)})
	check("a fractional total is truncated", map[string]any{"likes": map[string]any{"totalItems": 2.9}}, "likes", map[string]any{"totalItems": int64(2)})
	checkAbsent("an unparseable total is not stored", map[string]any{"shares": map[string]any{"totalItems": "many"}}, "shares")

	checkAbsent("an unparseable edit time is not stored", map[string]any{"updated": "yesterday"}, "updated")

	checkAbsent("a post with no attachment stores no attachment key", nil, "attachment")
	checkAbsent("a post with no attachment stores no image key", nil, "image")
	checkAbsent("a post with no icon stores no icon key", nil, "icon")
	checkAbsent("an empty attachment list stores no attachment key", map[string]any{"attachment": []any{}}, "attachment")
	checkAbsent("an attachment with no image stores no image key", map[string]any{"attachment": map[string]any{"mediaType": "video/mp4", "url": "https://e.example/v.mp4"}}, "image")

	check("a single attachment object is stored as a list", map[string]any{"attachment": map[string]any{"type": "Document", "mediaType": "audio/mpeg", "url": "https://e.example/a.mp3"}}, "attachment",
		[]map[string]any{{"type": "Document", "name": "", "mediaType": "audio/mpeg", "url": "https://e.example/a.mp3", "height": 0, "width": 0, "content": ""}})

	check("a single image attachment becomes the image", map[string]any{"attachment": map[string]any{"mediaType": "image/png", "url": "https://e.example/a.png", "content": "alt"}}, "image",
		map[string]any{"href": "https://e.example/a.png", "height": 0, "width": 0, "mediaType": "image/png", "summary": "alt"})

	// The widest later attachment wins even when it is not an image
	check("a wider non-image after the first image becomes the image", map[string]any{"attachment": []any{
		map[string]any{"mediaType": "image/png", "url": "https://e.example/a.png", "width": 5},
		map[string]any{"mediaType": "video/mp4", "url": "https://e.example/v.mp4", "width": 1920},
	}}, "image", map[string]any{"href": "https://e.example/v.mp4", "height": 0, "width": 1920, "mediaType": "video/mp4", "summary": ""})

	check("any media type that starts with image counts", map[string]any{"attachment": map[string]any{"mediaType": "imagex/thing", "url": "https://e.example/x"}}, "image",
		map[string]any{"href": "https://e.example/x", "height": 0, "width": 0, "mediaType": "imagex/thing", "summary": ""})

	checkAbsent("an upper case media type is not an image", map[string]any{"attachment": map[string]any{"mediaType": "IMAGE/PNG", "url": "https://e.example/a.png"}}, "image")

	check("an explicit image wins over an image attachment", map[string]any{
		"image":      map[string]any{"url": "https://e.example/hero.png"},
		"attachment": map[string]any{"mediaType": "image/png", "url": "https://e.example/a.png"},
	}, "image", map[string]any{"href": "https://e.example/hero.png", "height": 0, "width": 0, "mediaType": "", "summary": ""})

	check("an icon object is normalized", map[string]any{"icon": map[string]any{"href": "https://e.example/i.png", "width": 16, "height": 16, "mediaType": "image/png", "summary": "s"}}, "icon",
		map[string]any{"href": "https://e.example/i.png", "height": 16, "width": 16, "mediaType": "image/png", "summary": "s"})
}

// TestObject_PublishedDefaultsToNow pins that a post with no usable publish time is stamped with the current time
func TestObject_PublishedDefaultsToNow(t *testing.T) {

	// check defines one case
	check := func(name string, published any) {
		t.Helper()
		t.Run(name, func(t *testing.T) {

			note := map[string]any{"type": "Note", "id": "https://example.com/n/1"}

			if published != nil {
				note["published"] = published
			}

			before := time.Now()
			result := Object(nil, streams.NewDocument(note))
			after := time.Now()

			stamped, isTime := result["published"].(time.Time)
			require.True(t, isTime)
			require.False(t, stamped.Before(before))
			require.False(t, stamped.After(after))
		})
	}

	check("no published property", nil)
	check("an empty published property", "")
	check("an unparseable published property", "last tuesday")
}

// TestObject_Wrapped pins which properties come from the wrapper and which from the object
func TestObject_Wrapped(t *testing.T) {

	t.Run("the wrapper's actor is the author of an object that names none", func(t *testing.T) {
		result := Object(nil, streams.NewDocument(map[string]any{
			"type": "Create", "id": "https://example.com/a/1", "actor": "https://example.com/u/a", "object": toolsNote(nil),
		}))

		want := toolsPlainNote()
		want["actor"] = "https://example.com/u/a"
		want["attributedTo"] = "https://example.com/u/a"

		require.Equal(t, want, result)
	})

	t.Run("the object's own actor and author win over the wrapper's", func(t *testing.T) {
		result := Object(nil, streams.NewDocument(map[string]any{
			"type": "Create", "id": "https://example.com/a/1", "actor": "https://example.com/u/wrapper",
			"object": toolsNote(map[string]any{"actor": "https://example.com/u/inner", "attributedTo": "https://example.com/u/author"}),
		}))

		require.Equal(t, "https://example.com/u/inner", result["actor"])
		require.Equal(t, "https://example.com/u/author", result["attributedTo"])
	})

	t.Run("the context is read from the wrapper, not the object", func(t *testing.T) {
		// Looks wrong: the object's own context is ignored once it is wrapped (object.go:53)
		result := Object(nil, streams.NewDocument(map[string]any{
			"type": "Create", "id": "https://example.com/a/1",
			"object": toolsNote(map[string]any{"context": "https://example.com/c/object"}),
		}))

		require.Equal(t, "", result["context"])

		result = Object(nil, streams.NewDocument(map[string]any{
			"type": "Create", "id": "https://example.com/a/1", "context": "https://example.com/c/wrapper",
			"object": toolsNote(map[string]any{"context": "https://example.com/c/object"}),
		}))

		require.Equal(t, "https://example.com/c/wrapper", result["context"])
	})

	t.Run("the wrapper's publish time and addressing are ignored", func(t *testing.T) {
		result := Object(nil, streams.NewDocument(map[string]any{
			"type": "Create", "id": "https://example.com/a/1", "published": "2000-01-01T00:00:00Z", "to": "as:Public",
			"object": toolsNote(nil),
		}))

		require.Equal(t, toolsPlainNote(), result)
	})

	t.Run("any activity type is unwrapped, a Like included", func(t *testing.T) {
		result := Object(nil, streams.NewDocument(map[string]any{
			"type": "Like", "id": "https://example.com/a/1", "object": toolsNote(nil),
		}))

		require.Equal(t, toolsPlainNote(), result)
	})

	t.Run("two activities deep is unwrapped", func(t *testing.T) {
		result := Object(nil, streams.NewDocument(map[string]any{
			"type": "Announce", "id": "https://example.com/a/2", "actor": "https://example.com/u/group",
			"object": map[string]any{"type": "Create", "id": "https://example.com/a/1", "actor": "https://example.com/u/a", "object": toolsNote(nil)},
		}))

		// The outer actor is used, because the fallback reads the outermost wrapper
		want := toolsPlainNote()
		want["actor"] = "https://example.com/u/group"
		want["attributedTo"] = "https://example.com/u/group"

		require.Equal(t, want, result)
	})

	t.Run("three activities deep is refused", func(t *testing.T) {
		result := Object(nil, streams.NewDocument(map[string]any{
			"type": "Announce", "id": "https://example.com/a/3",
			"object": map[string]any{"type": "Announce", "id": "https://example.com/a/2",
				"object": map[string]any{"type": "Create", "id": "https://example.com/a/1", "object": toolsNote(nil)}},
		}))

		require.Nil(t, result)
	})

	t.Run("an object with no id is unwrapped with an empty id and url", func(t *testing.T) {
		result := Object(nil, streams.NewDocument(map[string]any{
			"type": "Create", "id": "https://example.com/a/1", "object": map[string]any{"type": "Note", "content": "hi", "published": toolsPublished},
		}))

		want := toolsPlainNote()
		want["id"] = ""
		want["url"] = ""

		require.Equal(t, want, result)
	})
}

// TestObject_Tombstone pins that a Tombstone is returned as its own raw map
func TestObject_Tombstone(t *testing.T) {

	t.Run("a bare Tombstone keeps every property", func(t *testing.T) {
		result := Object(nil, streams.NewDocument(map[string]any{
			"type": "Tombstone", "id": "https://example.com/n/1", "formerType": "Note", "deleted": "2026-01-01T00:00:00Z", "extra": []any{1, "two"},
		}))

		require.Equal(t, map[string]any{
			"type": "Tombstone", "id": "https://example.com/n/1", "formerType": "Note", "deleted": "2026-01-01T00:00:00Z", "extra": []any{1, "two"},
		}, map[string]any(result))
	})

	t.Run("a Delete of a Tombstone on its own host returns the Tombstone", func(t *testing.T) {
		result := Object(nil, streams.NewDocument(map[string]any{
			"type": "Delete", "id": "https://example.com/a/1", "actor": "https://example.com/u",
			"object": map[string]any{"type": "Tombstone", "id": "https://example.com/n/1"},
		}))

		require.Equal(t, map[string]any{"type": "Tombstone", "id": "https://example.com/n/1"}, map[string]any(result))
	})

	t.Run("a Delete of a Tombstone on another host is only a reference", func(t *testing.T) {
		result := Object(nil, streams.NewDocument(map[string]any{
			"type": "Delete", "id": "https://example.com/a/1", "actor": "https://example.com/u", "published": toolsPublished,
			"object": map[string]any{"type": "Tombstone", "id": "https://victim.example/n/1"},
		}))

		require.Equal(t, map[string]any{
			"type":      "Delete",
			"id":        "https://example.com/a/1",
			"actor":     "https://example.com/u",
			"object":    "https://victim.example/n/1",
			"published": time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC),
		}, result)
	})

	t.Run("a Tombstone is never loaded through the root client", func(t *testing.T) {
		client := toolsNewClient(nil)

		result := Object(client, streams.NewDocument(map[string]any{
			"type": "Tombstone", "id": "https://example.com/n/1", "attributedTo": "https://example.com/u/a",
		}))

		require.Equal(t, "https://example.com/u/a", result["attributedTo"])
		require.Empty(t, client.loaded)
	})
}

// TestObject_EmptyPage pins that a Page with no content gives way to the Note inside it
func TestObject_EmptyPage(t *testing.T) {

	t.Run("an empty Page on the Note's host returns the Note", func(t *testing.T) {
		result := Object(nil, streams.NewDocument(map[string]any{
			"type": "Page", "id": "https://example.com/p/1", "published": "2000-01-01T00:00:00Z", "object": toolsNote(nil),
		}))

		require.Equal(t, toolsPlainNote(), result)
	})

	t.Run("an empty Page on another host is only a reference", func(t *testing.T) {
		result := Object(nil, streams.NewDocument(map[string]any{
			"type": "Page", "id": "https://example.com/p/1", "published": toolsPublished,
			"object": map[string]any{"type": "Note", "id": "https://other.example/n/1", "content": "inner"},
		}))

		require.Equal(t, map[string]any{
			"type":      "Page",
			"id":        "https://example.com/p/1",
			"actor":     "",
			"object":    "https://other.example/n/1",
			"published": time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC),
		}, result)
	})

	t.Run("a Page with content is kept as a Page", func(t *testing.T) {
		result := Object(nil, streams.NewDocument(map[string]any{
			"type": "Page", "id": "https://example.com/p/1", "content": "page body", "published": toolsPublished, "object": toolsNote(nil),
		}))

		require.Equal(t, "Page", result["type"])
		require.Equal(t, "https://example.com/p/1", result["id"])
		require.Equal(t, "page body", result["content"])
	})
}

// TestUnwrapEmptyPages pins each early return and the one replacement
func TestUnwrapEmptyPages(t *testing.T) {

	// checkSame defines one document that is returned unchanged
	checkSame := func(name string, input any) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			document := streams.NewDocument(input)
			require.Equal(t, document.Value(), unwrapEmptyPages(document).Value())
		})
	}

	checkSame("a Note is returned as it is", map[string]any{"type": "Note", "object": map[string]any{"type": "Note", "content": "inner"}})
	checkSame("a nil document is returned as it is", nil)
	checkSame("a Page with content is returned as it is", map[string]any{"type": "Page", "content": "x", "object": map[string]any{"type": "Note"}})
	checkSame("a Page with no object is returned as it is", map[string]any{"type": "Page"})
	checkSame("a Page with a null object is returned as it is", map[string]any{"type": "Page", "object": nil})
	checkSame("a Page that wraps an Article is returned as it is", map[string]any{"type": "Page", "object": map[string]any{"type": "Article", "content": "inner"}})
	checkSame("a Page that wraps a bare URL is returned as it is", map[string]any{"type": "Page", "object": "https://example.com/n/1"})
	checkSame("a Page that wraps an untyped object is returned as it is", map[string]any{"type": "Page", "object": map[string]any{"content": "inner"}})
	checkSame("a lower case page is returned as it is", map[string]any{"type": "page", "object": map[string]any{"type": "Note"}})

	t.Run("an empty Page that wraps a Note returns the Note", func(t *testing.T) {
		document := streams.NewDocument(map[string]any{"type": "Page", "id": "https://example.com/p/1", "object": map[string]any{"type": "Note", "content": "inner"}})
		require.Equal(t, map[string]any{"type": "Note", "content": "inner"}, unwrapEmptyPages(document).Value())
	})

	t.Run("a Page whose content sanitizes to nothing returns the Note", func(t *testing.T) {
		document := streams.NewDocument(map[string]any{"type": "Page", "content": "<script>x</script>", "object": map[string]any{"type": "Note", "content": "inner"}})
		require.Equal(t, map[string]any{"type": "Note", "content": "inner"}, unwrapEmptyPages(document).Value())
	})

	t.Run("a list of wrapped objects uses the first", func(t *testing.T) {
		document := streams.NewDocument(map[string]any{"type": "Page", "object": []any{
			map[string]any{"type": "Note", "content": "first"},
			map[string]any{"type": "Article", "content": "second"},
		}})

		require.Equal(t, "first", unwrapEmptyPages(document).Content())
	})
}

// TestObject_LoadsTheAuthor pins how the root client is used to expand attributedTo
func TestObject_LoadsTheAuthor(t *testing.T) {

	const authorURL = "https://example.com/u/a"

	author := map[string]any{
		"type":              "Person",
		"id":                authorURL,
		"name":              "A",
		"preferredUsername": "a",
		"followers":         "https://example.com/collections/fans",
		"inbox":             authorURL + "/inbox",
	}

	summary := map[string]any{
		"type":              "Person",
		"id":                authorURL,
		"name":              "A",
		"preferredUsername": "a",
		"summary":           "",
		"image":             toolsEmptyImage(),
		"icon":              toolsEmptyImage(),
		"tag":               []map[string]any{},
		"url":               "",
	}

	t.Run("the author is loaded once and embedded as a summary", func(t *testing.T) {
		client := toolsNewClient(map[string]map[string]any{authorURL: author})

		result := Object(client, streams.NewDocument(toolsNote(map[string]any{"attributedTo": authorURL})))

		require.Equal(t, summary, result["attributedTo"])
		require.Equal(t, "", result["actor"])
		require.Equal(t, []string{authorURL}, client.loaded)
	})

	t.Run("an embedded author is still loaded by its id", func(t *testing.T) {
		client := toolsNewClient(map[string]map[string]any{authorURL: author})

		result := Object(client, streams.NewDocument(toolsNote(map[string]any{
			"attributedTo": map[string]any{"id": authorURL, "name": "Forged Name"},
		})))

		require.Equal(t, summary, result["attributedTo"])
		require.Equal(t, []string{authorURL}, client.loaded)
	})

	t.Run("the author's followers address decides private over direct", func(t *testing.T) {
		client := toolsNewClient(map[string]map[string]any{authorURL: author})
		note := toolsNote(map[string]any{"attributedTo": authorURL, "to": "https://example.com/collections/fans"})

		require.Equal(t, "private", Object(client, streams.NewDocument(note))["visibility"])
		require.Equal(t, "direct", Object(nil, streams.NewDocument(note))["visibility"])
	})

	t.Run("a post with no author loads nothing", func(t *testing.T) {
		client := toolsNewClient(map[string]map[string]any{authorURL: author})

		result := Object(client, streams.NewDocument(toolsNote(map[string]any{"actor": authorURL})))

		require.Equal(t, authorURL, result["attributedTo"])
		require.Empty(t, client.loaded)
	})

	t.Run("a wrapper's actor is not loaded", func(t *testing.T) {
		client := toolsNewClient(map[string]map[string]any{authorURL: author})

		result := Object(client, streams.NewDocument(map[string]any{
			"type": "Create", "id": "https://example.com/a/1", "actor": authorURL, "object": toolsNote(nil),
		}))

		require.Equal(t, authorURL, result["attributedTo"])
		require.Empty(t, client.loaded)
	})

	t.Run("an author that fails to load becomes an empty summary", func(t *testing.T) {
		// Looks wrong: the author's id is lost when the load fails (object.go:86)
		client := toolsNewClient(nil)

		result := Object(client, streams.NewDocument(toolsNote(map[string]any{"attributedTo": authorURL, "to": authorURL + "/followers"})))

		require.Equal(t, map[string]any{
			"type":              "Unknown",
			"id":                "",
			"name":              "",
			"preferredUsername": "",
			"summary":           "",
			"image":             toolsEmptyImage(),
			"icon":              toolsEmptyImage(),
			"tag":               []map[string]any{},
			"url":               "",
		}, result["attributedTo"])

		require.Equal(t, "private", result["visibility"], "the /followers suffix still applies")
		require.Equal(t, []string{authorURL}, client.loaded)
	})
}

// FuzzObject feeds arbitrary JSON to Object, with an author client that never fails, and checks the result's shape
func FuzzObject(f *testing.F) {

	f.Add(`{"type":"Note","id":"https://example.com/n/1","content":"hi","to":"as:Public","attributedTo":"https://example.com/u/a"}`)
	f.Add(`{"type":"Create","id":"https://example.com/a/1","actor":"https://example.com/u/a","object":{"type":"Note","id":"https://example.com/n/1"}}`)
	f.Add(`{"type":"Create","id":"https://example.com/a/1","object":{"type":"Note","id":"https://victim.example/n/1"}}`)
	f.Add(`{"type":"Announce","object":{"type":"Announce","object":{"type":"Create","object":{"type":"Note"}}}}`)
	f.Add(`{"type":"Page","id":"https://example.com/p/1","object":[{"type":"Note","content":"x"}]}`)
	f.Add(`{"type":"Tombstone","id":"https://example.com/n/1","formerType":"Note"}`)
	f.Add(`{"type":"Note","attachment":[{"mediaType":"video/mp4"},{"mediaType":"image/png","width":5},"bare",7,null,[{"mediaType":"image/x","width":"99"}]]}`)
	f.Add(`{"type":"Article","likes":{"totalItems":-4},"shares":{"totalItems":"12"},"image":"x","icon":[[]],"published":"garbage","updated":7}`)
	f.Add(`{"type":["Note","Person"],"attributedTo":[{"id":["https://example.com/u/a"]}],"tag":{"rel":"--emissary-x"},"to":[null,7,""]}`)
	f.Add(`"https://example.com/n/1"`)
	f.Add(`null`)

	f.Fuzz(func(t *testing.T, input string) {

		document := toolsParseJSON(t, input)

		client := toolsNewClient(map[string]map[string]any{
			"https://example.com/u/a": {"type": "Person", "id": "https://example.com/u/a", "followers": "https://example.com/u/a/followers"},
		})

		result := Object(client, document)

		// A document that is not an object is refused, with or without a client
		if result == nil {
			require.Nil(t, Object(nil, document))
			return
		}

		require.IsType(t, "", result["type"])

		// A reference names its object by id and nothing more
		if _, isReference := result["object"].(string); isReference && len(result) == 5 {
			return
		}

		if result["type"] == "Tombstone" {
			return
		}

		// A normalized post always has these keys, and stores its audience as one of four words
		for _, key := range []string{"id", "url", "actor", "inReplyTo", "replies", "name", "context", "summary", "content"} {
			require.IsType(t, "", result[key], key)
		}

		require.IsType(t, time.Time{}, result["published"])
		require.IsType(t, []map[string]any{}, result["tag"])

		if visibility, exists := result["visibility"]; exists {
			require.Contains(t, []string{"public", "unlisted", "private", "direct"}, visibility)
		}

		for _, key := range []string{"likes", "shares"} {
			if total, exists := result[key]; exists {
				require.Positive(t, total.(map[string]any)["totalItems"], key)
			}
		}
	})
}

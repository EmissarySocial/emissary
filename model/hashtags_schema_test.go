package model

import (
	"testing"

	"github.com/EmissarySocial/emissary/tools/parse"
	"github.com/benpate/rosetta/schema"
	"github.com/benpate/rosetta/sliceof"
	"github.com/stretchr/testify/require"
)

// TestHashtags_SchemaKeepsWhatTheParserFinds confirms that every hashtag the parser reads from a post or a
// profile passes the schema unchanged, so that no hashtag can refuse a save
func TestHashtags_SchemaKeepsWhatTheParserFinds(t *testing.T) {

	streamSchema := schema.New(StreamSchema())
	userSchema := schema.New(UserSchema())

	// check writes one post's hashtags to a Stream and a User, and confirms both keep them as written
	check := func(text string, expected ...string) {
		t.Helper()

		tags := parse.Hashtags(text)
		require.Equal(t, sliceof.String(expected), tags, text)

		stream := NewStream()
		stream.TemplateID = "outbox-message"
		stream.Hashtags = tags
		rewrites, err := streamSchema.Normalize(&stream)
		require.NoError(t, err, text)
		require.Empty(t, rewrites, text)
		require.Equal(t, tags, stream.Hashtags, text)

		user := NewUser()
		user.DisplayName = "Alice"
		user.Username = "alice"
		user.EmailAddress = "alice@example.com"
		user.Hashtags = tags
		rewrites, err = userSchema.Normalize(&user)
		require.NoError(t, err, text)
		require.Empty(t, rewrites, text)
		require.Equal(t, tags, user.Hashtags, text)
	}

	check("a plain tag #party", "party")
	check("an emoji #party🎉", "party🎉")
	check("combining marks #हिन्दी", "हिन्दी")
	check("a slash #24/7 inside", "24/7")
	check("an ellipsis #wow…", "wow…")
	check("letters outside ASCII #日本語 #Привет #café", "日本語", "Привет", "café")
}

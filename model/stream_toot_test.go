package model

import (
	"testing"

	"github.com/benpate/hannibal/vocab"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestStream_Toot_Sensitive confirms a post with a content warning is reported as sensitive
func TestStream_Toot_Sensitive(t *testing.T) {

	withWarning := NewStream()
	withWarning.SocialRole = vocab.ObjectTypeNote
	withWarning.Label = "Spoilers ahead"

	status := withWarning.Toot("https://example.com")
	require.Equal(t, "Spoilers ahead", status.SpoilerText)
	require.True(t, status.Sensitive)

	plain := NewStream().Toot("https://example.com")
	require.Empty(t, plain.SpoilerText)
	require.False(t, plain.Sensitive)
}

// TestStream_ContentWarning confirms only a Note's Label is a content warning, and an Article's is its title
func TestStream_ContentWarning(t *testing.T) {

	note := NewStream()
	note.SocialRole = vocab.ObjectTypeNote
	note.Label = "Spoilers ahead"
	require.Equal(t, "Spoilers ahead", note.ContentWarning())

	article := NewStream()
	article.SocialRole = vocab.ObjectTypeArticle
	article.Label = "My Holiday"
	require.Empty(t, article.ContentWarning())
	require.False(t, article.Toot("https://example.com").Sensitive)

	require.Empty(t, NewStream().ContentWarning())
}

// TestUser_Toot_StaticImages confirms a local account's avatar and header also fill the static variants
func TestUser_Toot_StaticImages(t *testing.T) {

	user := NewUser()
	user.ProfileURL = "https://example.com/@me"
	user.IconID = primitive.NewObjectID()
	user.ImageID = primitive.NewObjectID()

	account := user.Toot("https://example.com")
	require.NotEmpty(t, account.Avatar)
	require.Equal(t, account.Avatar, account.AvatarStatic)
	require.NotEmpty(t, account.Header)
	require.Equal(t, account.Header, account.HeaderStatic)

	// No image means the default image, in the static copy too, since clients reject an empty URL
	bare := NewUser().Toot("https://example.com")
	require.Equal(t, "https://example.com"+MastodonDefaultAvatarPath, bare.AvatarStatic)
	require.Equal(t, "https://example.com"+MastodonDefaultHeaderPath, bare.HeaderStatic)
}

// TestPersonLink_Toot_StaticAvatar confirms a post author's avatar also fills the static variant
func TestPersonLink_Toot_StaticAvatar(t *testing.T) {

	person := PersonLink{ProfileURL: "https://example.com/@them", IconURL: "https://example.com/icon.png"}

	account := person.Toot("https://example.com")
	require.Equal(t, "https://example.com/icon.png", account.Avatar)
	require.Equal(t, account.Avatar, account.AvatarStatic)
}

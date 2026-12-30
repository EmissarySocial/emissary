package model

import (
	"testing"

	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestStream_Toot_Sensitive confirms a Sensitive post reports its Summary as its warning
func TestStream_Toot_Sensitive(t *testing.T) {

	withWarning := NewStream()
	withWarning.SocialRole = vocab.ObjectTypeNote
	withWarning.Summary = "Spoilers ahead"
	withWarning.Sensitive = true

	status := withWarning.Toot("https://example.com")
	require.Equal(t, "Spoilers ahead", status.SpoilerText)
	require.True(t, status.Sensitive)

	plain := NewStream().Toot("https://example.com")
	require.Empty(t, plain.SpoilerText)
	require.False(t, plain.Sensitive)
}

// TestStream_ContentWarning confirms only a Sensitive Stream's Summary is a warning, and a Label never is
func TestStream_ContentWarning(t *testing.T) {

	titled := NewStream()
	titled.SocialRole = vocab.ObjectTypeNote
	titled.Label = "Sunset over the bay"
	require.Empty(t, titled.ContentWarning())
	require.False(t, titled.Toot("https://example.com").Sensitive)

	summarized := NewStream()
	summarized.SocialRole = vocab.ObjectTypeNote
	summarized.Summary = "Shows on the calendar"
	require.Empty(t, summarized.ContentWarning())

	flagged := NewStream()
	flagged.Sensitive = true
	require.Empty(t, flagged.ContentWarning())
	require.True(t, flagged.Toot("https://example.com").Sensitive)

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

// TestStream_Toot_Visibility labels a Stream "public" only when anonymous visitors may view it
func TestStream_Toot_Visibility(t *testing.T) {

	public := NewStream()
	public.DefaultAllow = Permissions{MagicGroupIDAnonymous}
	require.Equal(t, "public", public.Toot("https://social.example").Visibility)

	ownersOnly := NewStream()
	ownersOnly.DefaultAllow = Permissions{primitive.NewObjectID()}
	require.Equal(t, "private", ownersOnly.Toot("https://social.example").Visibility)

	unpublished := NewStream()
	require.Equal(t, "private", unpublished.Toot("https://social.example").Visibility, "a Stream nobody may view yet is not public")
}

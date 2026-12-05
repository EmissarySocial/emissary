package model

import (
	"testing"
	"time"

	"github.com/benpate/toot/object"
	"github.com/stretchr/testify/require"
)

// testHost stands in for this server's host in the default image URLs
const testHost = "https://example.com"

// requireAccountImages fails unless every avatar and header field is a URL on testHost's defaults or a real image
func requireAccountImages(t *testing.T, name string, account object.Account) {

	t.Helper()

	require.NotEmpty(t, account.Avatar, name+": avatar")
	require.NotEmpty(t, account.AvatarStatic, name+": avatar_static")
	require.NotEmpty(t, account.Header, name+": header")
	require.NotEmpty(t, account.HeaderStatic, name+": header_static")
}

// TestMastodonAccounts_NeverEmptyImages builds each kind of Mastodon account with no images and requires defaults
func TestMastodonAccounts_NeverEmptyImages(t *testing.T) {

	// Every builder that emits an Account, directly or embedded in a Status or Notification
	accounts := map[string]object.Account{
		"User":               NewUser().Toot(testHost),
		"PersonLink":         PersonLink{ProfileURL: "https://remote.example/@someone"}.Toot(testHost),
		"RemoteActorAccount": RemoteActorAccount("https://remote.example/@someone", "", "", time.Time{}, testHost),
		"Stream":             NewStream().Toot(testHost).Account,
		"NewsItem":           NewNewsItem().Toot(testHost).Account,
		"Notification":       NewNotification().Toot(testHost).Account,
		"Response":           NewResponse().Toot(testHost).Account,
	}

	for name, account := range accounts {
		requireAccountImages(t, name, account)
		require.Equal(t, testHost+MastodonDefaultAvatarPath, account.Avatar, name)
		require.Equal(t, testHost+MastodonDefaultHeaderPath, account.Header, name)
	}
}

// TestWithMastodonDefaultImages_KeepsRealImages confirms an account's own images are never replaced
func TestWithMastodonDefaultImages_KeepsRealImages(t *testing.T) {

	account := WithMastodonDefaultImages(object.Account{
		Avatar:       "https://remote.example/avatar.png",
		AvatarStatic: "https://remote.example/avatar-static.png",
		Header:       "https://remote.example/header.png",
	}, testHost)

	require.Equal(t, "https://remote.example/avatar.png", account.Avatar)
	require.Equal(t, "https://remote.example/avatar-static.png", account.AvatarStatic)
	require.Equal(t, "https://remote.example/header.png", account.Header)

	// A missing static copy falls back to the real image, not the default
	require.Equal(t, "https://remote.example/header.png", account.HeaderStatic)
}

// TestWithMastodonDefaultImages_FillsEachGap confirms each empty image is filled independently of the others.
func TestWithMastodonDefaultImages_FillsEachGap(t *testing.T) {

	const host = "https://local.example"

	// check defines one account and the four images expected after the defaults are applied
	check := func(name string, account object.Account, host string, avatar string, avatarStatic string, header string, headerStatic string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			result := WithMastodonDefaultImages(account, host)
			require.Equal(t, avatar, result.Avatar)
			require.Equal(t, avatarStatic, result.AvatarStatic)
			require.Equal(t, header, result.Header)
			require.Equal(t, headerStatic, result.HeaderStatic)
		})
	}

	defaultAvatar := host + MastodonDefaultAvatarPath
	defaultHeader := host + MastodonDefaultHeaderPath

	check("an empty account gets all four defaults", object.Account{}, host, defaultAvatar, defaultAvatar, defaultHeader, defaultHeader)

	check("a static image copies its animated counterpart",
		object.Account{Avatar: "https://cdn/a.gif", Header: "https://cdn/h.gif"}, host,
		"https://cdn/a.gif", "https://cdn/a.gif", "https://cdn/h.gif", "https://cdn/h.gif")

	check("a static image that is set alone is kept beside the default",
		object.Account{AvatarStatic: "https://cdn/a.png", HeaderStatic: "https://cdn/h.png"}, host,
		defaultAvatar, "https://cdn/a.png", defaultHeader, "https://cdn/h.png")

	check("an empty host yields root-relative defaults",
		object.Account{}, "",
		MastodonDefaultAvatarPath, MastodonDefaultAvatarPath, MastodonDefaultHeaderPath, MastodonDefaultHeaderPath)

	// The host is prepended as written, so a trailing slash doubles up
	check("a host with a trailing slash is not normalized",
		object.Account{}, "https://local.example/",
		"https://local.example/"+MastodonDefaultAvatarPath, "https://local.example/"+MastodonDefaultAvatarPath,
		"https://local.example/"+MastodonDefaultHeaderPath, "https://local.example/"+MastodonDefaultHeaderPath)
}

// TestWithMastodonDefaultImages_LeavesOtherFieldsAlone confirms only the four image fields change.
func TestWithMastodonDefaultImages_LeavesOtherFieldsAlone(t *testing.T) {

	account := object.Account{ID: "1", Username: "alice", Acct: "alice", DisplayName: "Alice", FollowersCount: 7}
	result := WithMastodonDefaultImages(account, "https://local.example")

	// Blank the images again; what remains must equal the input
	result.Avatar, result.AvatarStatic, result.Header, result.HeaderStatic = "", "", "", ""
	require.Equal(t, account, result)
}

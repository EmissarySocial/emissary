package mastodon

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/toot/object"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestAccountFromFollowing confirms a Following record becomes a usable basic account
func TestAccountFromFollowing(t *testing.T) {

	following := model.NewFollowing()
	following.Label = "devInTheVoid"
	following.Username = "@devInTheVoid@mastodon.social"
	following.ProfileURL = "https://mastodon.social/ap/users/117111409165181205"
	following.IconURL = "https://mastodon.social/avatar.png"

	account := accountFromFollowing(&following, "https://example.com")

	require.Equal(t, "devInTheVoid", account.Username)
	require.Equal(t, "devInTheVoid@mastodon.social", account.Acct)
	require.Equal(t, "devInTheVoid", account.DisplayName)
	require.Equal(t, following.ProfileURL, account.URL)
	require.Equal(t, following.IconURL, account.Avatar)
	require.Equal(t, model.EncodeRemoteAccountID(following.ProfileURL), account.ID, "the same ID every other surface uses for this account")
}

// TestAccountFromFollowing_Blank confirms an empty Following record still yields a well-formed account
func TestAccountFromFollowing_Blank(t *testing.T) {

	following := model.NewFollowing()
	account := accountFromFollowing(&following, "https://example.com")

	require.Equal(t, model.EncodeRemoteAccountID(""), account.ID)
	require.Empty(t, account.Username)
	require.Empty(t, account.Acct)
	require.Empty(t, account.URL)
	require.NotEmpty(t, account.Avatar, "a missing picture falls back to this server's default")
	require.NotEmpty(t, account.CreatedAt)
}

// TestKnownAccounts covers the lookups that describe a remote person from the caller's own records
func TestKnownAccounts(t *testing.T) {

	site := m1NewSite(t)
	session := site.session(t)
	alice := site.user(t, "alice")
	bob := site.user(t, "bob")

	followedURL := "https://remote.example/users/followed"
	followerURL := "https://remote.example/users/follower"
	bothURL := "https://remote.example/users/both"

	site.following(t, alice, followedURL, "Followed Person", "@followed@remote.example")
	site.follower(t, alice, followerURL, "Follower Person", "@follower@remote.example")
	site.following(t, alice, bothURL, "Both As Following", "@both@remote.example")
	site.follower(t, alice, bothURL, "Both As Follower", "@both@remote.example")

	t.Run("someone the caller follows is described from the Following record", func(t *testing.T) {
		account, known := knownRemoteAccount(site.factory, session, m1Auth(alice), followedURL)
		require.True(t, known)
		require.Equal(t, model.EncodeRemoteAccountID(followedURL), account.ID)
		require.Equal(t, "Followed Person", account.DisplayName)
		require.Equal(t, "followed", account.Username)
		require.Equal(t, "followed@remote.example", account.Acct)
	})

	t.Run("someone who follows the caller is described from the Follower record", func(t *testing.T) {
		account, known := knownRemoteAccount(site.factory, session, m1Auth(alice), followerURL)
		require.True(t, known)
		require.Equal(t, "Follower Person", account.DisplayName)
		require.Equal(t, "follower@remote.example", account.Acct)
	})

	t.Run("the Following record wins when both exist", func(t *testing.T) {
		account, known := knownRemoteAccount(site.factory, session, m1Auth(alice), bothURL)
		require.True(t, known)
		require.Equal(t, "Both As Following", account.DisplayName)
	})

	t.Run("anyone else is unknown, and so is everyone to another caller", func(t *testing.T) {
		for _, address := range []string{"https://remote.example/users/stranger", "", "not a url", "HTTPS://REMOTE.EXAMPLE/users/followed"} {
			account, known := knownRemoteAccount(site.factory, session, m1Auth(alice), address)
			require.False(t, known, "%q", address)
			require.Equal(t, object.Account{}, account)
		}

		_, known := knownRemoteAccount(site.factory, session, m1Auth(bob), followedURL)
		require.False(t, known)

		_, known = knownRemoteAccount(site.factory, session, model.Authorization{}, followerURL)
		require.False(t, known)
	})

	t.Run("a failed lookup reads as unknown", func(t *testing.T) {
		_, known := knownRemoteAccount(site.factory, site.deadSession(t), m1Auth(alice), followedURL)
		require.False(t, known)
	})

	t.Run("knownProfileURL finds a handle among follows, then followers", func(t *testing.T) {
		require.Equal(t, followedURL, knownProfileURL(site.factory, session, alice.UserID, "followed@remote.example"))
		require.Equal(t, followerURL, knownProfileURL(site.factory, session, alice.UserID, "follower@remote.example"))
		require.Equal(t, bothURL, knownProfileURL(site.factory, session, alice.UserID, "both@remote.example"))
	})

	t.Run("knownProfileURL returns nothing for an unknown handle or another User", func(t *testing.T) {
		for _, acct := range []string{"", "stranger@remote.example", "@followed@remote.example", "FOLLOWED@remote.example", "followed"} {
			require.Empty(t, knownProfileURL(site.factory, session, alice.UserID, acct), "%q", acct)
		}

		require.Empty(t, knownProfileURL(site.factory, session, bob.UserID, "followed@remote.example"))
		require.Empty(t, knownProfileURL(site.factory, session, primitive.NilObjectID, "followed@remote.example"))
		require.Empty(t, knownProfileURL(site.factory, site.deadSession(t), alice.UserID, "followed@remote.example"))
	})

	t.Run("a Following with no profile address falls through to the Follower", func(t *testing.T) {
		site.following(t, bob, "", "No Address", "@noaddress@remote.example")
		require.Empty(t, knownProfileURL(site.factory, session, bob.UserID, "noaddress@remote.example"))

		site.follower(t, bob, "https://remote.example/users/noaddress", "As Follower", "@noaddress@remote.example")
		require.Equal(t, "https://remote.example/users/noaddress", knownProfileURL(site.factory, session, bob.UserID, "noaddress@remote.example"))
	})
}

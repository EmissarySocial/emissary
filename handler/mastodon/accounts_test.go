package mastodon

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/toot"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// m1StatusIDs returns the IDs of a list of statuses, in order
func m1StatusIDs(statuses []object.Status) []string {

	result := make([]string, len(statuses))

	for index, status := range statuses {
		result[index] = status.ID
	}

	return result
}

// m1AccountNames returns the usernames of a list of accounts, in order
func m1AccountNames(accounts []object.Account) []string {

	result := make([]string, len(accounts))

	for index, account := range accounts {
		result[index] = account.Username
	}

	return result
}

// TestAccountsContainID confirms an account is found by its exact ID
func TestAccountsContainID(t *testing.T) {

	accounts := []object.Account{{ID: "1"}, {ID: "u_abc"}, {ID: ""}}

	require.True(t, accountsContainID(accounts, "1"))
	require.True(t, accountsContainID(accounts, "u_abc"))
	require.True(t, accountsContainID(accounts, ""), "a blank ID matches an account with a blank ID")
	require.False(t, accountsContainID(accounts, "U_ABC"))
	require.False(t, accountsContainID(accounts, "2"))
	require.False(t, accountsContainID(nil, "1"))
}

// TestAccounts_NeverSupported covers the endpoints that answer without a server
func TestAccounts_NeverSupported(t *testing.T) {

	auth := model.Authorization{}

	_, err := PostAccount_Unpin(nil)(auth, txn.PostAccount_Unpin{ID: "1"})
	require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
	require.Equal(t, "handler.mastodon_PostAccount_Unpin", derp.Location(err))

	_, err = PostAccount_Pin(nil)(auth, txn.PostAccount_Pin{ID: "1"})
	require.Equal(t, "handler.mastodon_PostAccount_Pin", derp.Location(err))
	require.Equal(t, "Featured accounts are not supported on this server yet", derp.Message(err))

	accounts, pageInfo, err := GetAccount_Endorsements(nil)(auth, txn.GetAccount_Endorsements{ID: "1", Limit: 40})
	require.NoError(t, err)
	require.Equal(t, []object.Account{}, accounts)
	require.Equal(t, toot.PageInfo{}, pageInfo)

	familiar, err := GetAccount_FamiliarFollowers(nil)(auth, txn.GetAccount_FamiliarFollowers{IDs: []string{"1", "2"}})
	require.NoError(t, err)
	require.Equal(t, object.FamiliarFollowers{}, familiar)
}

// TestDocumentToStatus_Shapes confirms a status is built from whatever a remote post provides
func TestDocumentToStatus_Shapes(t *testing.T) {

	account := object.Account{ID: "u_abc", Acct: "amy@a.example"}

	t.Run("a full note", func(t *testing.T) {
		document := streams.NewDocument(map[string]any{
			"id":        "https://a.example/notes/1",
			"url":       "https://a.example/@amy/1",
			"type":      "Note",
			"content":   `<p>Hello <a href="https://a.example/search?q=%23Cats">#Cats</a></p>`,
			"published": "2026-01-02T03:04:05Z",
			"summary":   "content warning",
			"to":        []any{vocab.NamespaceActivityStreamsPublic},
			"tag":       []any{map[string]any{"type": "Hashtag", "name": "#Cats", "href": "https://a.example/search?q=%23Cats"}},
		})

		status := documentToStatus(document, account)

		require.Equal(t, model.EncodeRemoteStatusID("https://a.example/notes/1"), status.ID)
		require.Equal(t, "https://a.example/notes/1", status.URI)
		require.Equal(t, "https://a.example/@amy/1", status.URL)
		require.Equal(t, "2026-01-02T03:04:05.000Z", status.CreatedAt)
		require.Equal(t, "public", status.Visibility)
		require.Equal(t, account, status.Account)
		require.Equal(t, "content warning", status.SpoilerText)
		require.True(t, status.Sensitive)
		require.EqualValues(t, []object.StatusTag{{Name: "Cats", URL: "https://a.example/tags/Cats"}}, status.Tags)
		require.Contains(t, status.Content, `href="https://a.example/tags/Cats"`, "the hashtag link is rewritten to match the tag")
		require.Contains(t, status.Content, `class="mention hashtag"`)
	})

	t.Run("a post with no url uses its ID, and one with nothing at all is still a status", func(t *testing.T) {
		status := documentToStatus(streams.NewDocument(map[string]any{"id": "https://a.example/notes/2", "type": "Note"}), account)
		require.Equal(t, "https://a.example/notes/2", status.URL)
		require.Empty(t, status.SpoilerText)
		require.False(t, status.Sensitive)
		require.Empty(t, status.Content)
		require.Empty(t, status.Tags)
		require.Empty(t, status.Mentions)
		require.Empty(t, status.MediaAttachments)

		for _, document := range []streams.Document{streams.NilDocument(), streams.NewDocument(map[string]any{}), streams.NewDocument("just a string"), streams.NewDocument(42)} {
			blank := documentToStatus(document, object.Account{})
			require.Empty(t, blank.Content)
			require.Empty(t, blank.SpoilerText)
		}

		require.Equal(t, "p_", documentToStatus(streams.NewDocument(map[string]any{}), object.Account{}).ID)
	})

	// Found by fuzzing: the content warning is sanitized on the way in, which rewrites a carriage return
	t.Run("a content warning is sanitized, so a carriage return becomes a line feed", func(t *testing.T) {
		status := documentToStatus(streams.NewDocument(map[string]any{"id": "0", "type": "Note", "content": "0", "summary": "0\r"}), account)
		require.Equal(t, "0\n", status.SpoilerText)
		require.True(t, status.Sensitive)
	})
}

// TestAccountIDs covers the three ID conversions against real Users
func TestAccountIDs(t *testing.T) {

	site := m1NewSite(t)
	session := site.session(t)
	alice := site.user(t, "alice")

	const remoteURL = "https://remote.example/users/amy"

	t.Run("loadUserByAccountID accepts a hex ID or a profile address, in any letter case", func(t *testing.T) {
		for _, id := range []string{alice.UserID.Hex(), strings.ToUpper(alice.UserID.Hex()), alice.ProfileURL, strings.ToUpper(alice.ProfileURL)} {
			user, err := loadUserByAccountID(site.factory, session, id)
			require.NoError(t, err, id)
			require.Equal(t, alice.UserID, user.UserID)
		}
	})

	t.Run("loadUserByAccountID finds nothing for any other ID", func(t *testing.T) {
		for _, id := range []string{"", "alice", "@alice", primitive.NewObjectID().Hex(), remoteURL, model.EncodeRemoteAccountID(alice.ProfileURL), "\xff", alice.ProfileURL + "/"} {
			_, err := loadUserByAccountID(site.factory, session, id)
			require.True(t, derp.IsNotFound(err), "%q", id)
		}
	})

	t.Run("resolveAccountURL returns a User's address, a decoded address, or a bare absolute address", func(t *testing.T) {
		check := func(id string, expected string) {
			t.Helper()
			address, err := resolveAccountURL(site.factory, session, id)
			require.NoError(t, err, id)
			require.Equal(t, expected, address)
		}

		check(alice.UserID.Hex(), alice.ProfileURL)
		check(alice.ProfileURL, alice.ProfileURL)
		check(model.EncodeRemoteAccountID(remoteURL), remoteURL)
		check(model.EncodeRemoteAccountID(alice.ProfileURL), alice.ProfileURL)
		check(remoteURL, remoteURL)

		// Any absolute address passes, whatever its scheme. This looks wrong for a value later fetched or followed.
		check("mailto:amy@remote.example", "mailto:amy@remote.example")
		check("javascript:alert(1)", "javascript:alert(1)")
		check("x:", "x:")
	})

	t.Run("resolveAccountURL refuses anything else as a 404", func(t *testing.T) {
		for _, id := range []string{"", "alice", "12345", primitive.NewObjectID().Hex(), "u_", "u_!!!", "u_" + "bm90LWEtdXJs", "/relative", "//remote.example/users/amy", "http://[::1", "\xff"} {
			address, err := resolveAccountURL(site.factory, session, id)
			require.True(t, derp.IsNotFound(err), "%q", id)
			require.Equal(t, "handler.mastodon_resolveAccountURL", derp.Location(err))
			require.Empty(t, address)
		}
	})

	t.Run("resolveAccountID is the hex ID for a User, and the encoded address for anyone else", func(t *testing.T) {
		require.Equal(t, alice.UserID.Hex(), resolveAccountID(site.factory, session, alice.ProfileURL))
		require.Equal(t, alice.UserID.Hex(), resolveAccountID(site.factory, session, alice.UserID.Hex()))
		require.Equal(t, model.EncodeRemoteAccountID(remoteURL), resolveAccountID(site.factory, session, remoteURL))
		require.Equal(t, "u_", resolveAccountID(site.factory, session, ""))

		// A failing database makes a local User look remote
		require.Equal(t, model.EncodeRemoteAccountID(alice.ProfileURL), resolveAccountID(site.factory, site.deadSession(t), alice.ProfileURL))
	})

	t.Run("the round trip from address to ID and back is stable", func(t *testing.T) {
		for _, address := range []string{alice.ProfileURL, remoteURL} {
			resolved, err := resolveAccountURL(site.factory, session, resolveAccountID(site.factory, session, address))
			require.NoError(t, err)
			require.Equal(t, address, resolved)
		}
	})
}

// TestMapDocumentToAccount confirms each field of a remote actor reaches the account
func TestMapDocumentToAccount(t *testing.T) {

	site := m1NewSite(t)
	session := site.session(t)
	alice := site.user(t, "alice")

	// The hostnames end in ".com" because hannibal refuses to load a link whose host has no real suffix
	const actorURL = "https://a.example.com/users/amy"

	client := &fakeClient{documents: map[string]map[string]any{
		actorURL + "/followers": {"id": actorURL + "/followers", "type": "OrderedCollection", "totalItems": 12},
		actorURL + "/following": {"id": actorURL + "/following", "type": "OrderedCollection", "totalItems": 34},
		actorURL + "/outbox":    {"id": actorURL + "/outbox", "type": "OrderedCollection", "totalItems": 56},
	}}

	// actor builds an actor document, adding properties to the minimum, and loads it through the client
	actor := func(properties map[string]any) streams.Document {
		value := map[string]any{"id": actorURL, "type": "Person", "preferredUsername": "amy"}
		for key, item := range properties {
			value[key] = item
		}

		client.documents[actorURL] = value
		document, err := client.Load(actorURL)
		require.NoError(t, err)

		return document
	}

	t.Run("a full actor", func(t *testing.T) {
		account := mapDocumentToAccount(site.factory, session, actor(map[string]any{
			"name":                      "Amy A.",
			"summary":                   "<p>About Amy</p>",
			"url":                       "https://a.example.com:8443/@amy",
			"published":                 "2019-03-26T00:00:00Z",
			"icon":                      map[string]any{"type": "Image", "url": "https://a.example.com/avatar.png"},
			"image":                     map[string]any{"type": "Image", "url": "https://a.example.com/header.png"},
			"followers":                 actorURL + "/followers",
			"following":                 actorURL + "/following",
			"outbox":                    actorURL + "/outbox",
			"manuallyApprovesFollowers": true,
			"discoverable":              true,
			"movedTo":                   "https://b.example/users/amy",
			"attachment":                []any{map[string]any{"type": "PropertyValue", "name": "Site", "value": "https://amy.example"}},
		}))

		require.Equal(t, model.EncodeRemoteAccountID(actorURL), account.ID)
		require.Equal(t, "amy", account.Username)
		require.Equal(t, "amy@a.example.com", account.Acct, "the port is not part of the handle")
		require.Equal(t, "Amy A.", account.DisplayName)
		require.Equal(t, "About Amy", account.Note, "the summary's markup is stripped on the way in")
		require.Equal(t, "https://a.example.com:8443/@amy", account.URL)
		require.Equal(t, "2019-03-26T00:00:00.000Z", account.CreatedAt)
		require.Equal(t, "https://a.example.com/avatar.png", account.Avatar)
		require.Equal(t, account.Avatar, account.AvatarStatic)
		require.Equal(t, "https://a.example.com/header.png", account.Header)
		require.Equal(t, account.Header, account.HeaderStatic)
		require.Equal(t, 12, account.FollowersCount)
		require.Equal(t, 34, account.FollowingCount)
		require.Equal(t, 56, account.StatusesCount)
		require.True(t, account.Locked)
		require.True(t, account.Discoverable)
		require.False(t, account.Bot)
		require.False(t, account.Group)
		require.EqualValues(t, []object.AccountField{{Name: "Site", Value: "https://amy.example"}}, account.Fields)
		require.NotNil(t, account.Moved)
		require.Equal(t, model.EncodeRemoteAccountID("https://b.example/users/amy"), account.Moved.ID)
	})

	t.Run("the least an actor can say", func(t *testing.T) {
		before := time.Now().Add(-time.Second)
		account := mapDocumentToAccount(site.factory, session, actor(nil))

		require.Equal(t, "amy", account.Acct, "with no url there is no domain to add")
		require.Empty(t, account.URL)
		require.Empty(t, account.DisplayName)
		require.Zero(t, account.FollowersCount+account.FollowingCount+account.StatusesCount)
		require.Contains(t, account.Avatar, "default-avatar", "this server's default picture stands in")
		require.Contains(t, account.Header, "default-header")
		require.Nil(t, account.Moved)
		require.False(t, account.Locked || account.Discoverable || account.Bot || account.Group)

		created, err := time.Parse("2006-01-02T15:04:05.000Z", account.CreatedAt)
		require.NoError(t, err)
		require.True(t, created.After(before), "a missing published date becomes now")
	})

	t.Run("the kind of actor sets bot and group", func(t *testing.T) {
		require.True(t, mapDocumentToAccount(site.factory, session, actor(map[string]any{"type": "Service"})).Bot)
		require.True(t, mapDocumentToAccount(site.factory, session, actor(map[string]any{"type": "Application"})).Bot)

		group := mapDocumentToAccount(site.factory, session, actor(map[string]any{"type": "Group"}))
		require.True(t, group.Group)
		require.False(t, group.Bot)
	})

	t.Run("collections that cannot be read count as zero, and an unusable url adds no domain", func(t *testing.T) {
		account := mapDocumentToAccount(site.factory, session, actor(map[string]any{
			"url":       "/relative/@amy",
			"followers": "https://gone.example.com/followers",
			"following": map[string]any{"type": "Collection", "totalItems": "many"},
			"outbox":    42,
			"movedTo":   "javascript:alert(1)",
		}))

		require.Equal(t, "amy", account.Acct)
		require.Zero(t, account.FollowersCount+account.FollowingCount+account.StatusesCount)
		require.Nil(t, account.Moved)
	})

	t.Run("an actor whose address is a User here gets that User's ID", func(t *testing.T) {
		account := mapDocumentToAccount(site.factory, session, streams.NewDocument(map[string]any{"id": alice.ProfileURL, "type": "Person", "preferredUsername": "alice"}))
		require.Equal(t, alice.UserID.Hex(), account.ID)
	})

	t.Run("a document that is no actor at all still yields an account", func(t *testing.T) {
		for _, document := range []streams.Document{streams.NilDocument(), streams.NewDocument(map[string]any{}), streams.NewDocument("https://gone.example/users/x", streams.WithClient(client))} {
			account := mapDocumentToAccount(site.factory, session, document)
			require.NotEmpty(t, account.CreatedAt)
			require.NotEmpty(t, account.Avatar)
		}
	})
}

// TestAccountReads covers the endpoints that read one or more accounts
func TestAccountReads(t *testing.T) {

	site := m1NewSite(t)
	remote := m1NewRemote(t)
	alice := site.user(t, "alice")
	bob := site.user(t, "bob")
	site.post(t, bob, "Bob's only post", "")

	amyURL := remote.actor("amy")
	amyID := model.EncodeRemoteAccountID(amyURL)
	ghostID := model.EncodeRemoteAccountID(m1DeadURL)
	notAnActor := remote.note("/notes/1", amyURL, "<p>a note</p>", nil)

	t.Run("verify_credentials answers with the caller's own account and its source", func(t *testing.T) {
		account, err := GetAccount_VerifyCredentials(site.server)(m1Auth(alice), txn.GetAccount_VerifyCredentials{Host: site.host})
		require.NoError(t, err)
		require.Equal(t, alice.UserID.Hex(), account.ID)
		require.Equal(t, "alice", account.Username)
		require.NotNil(t, account.Source)
		require.Equal(t, "public", account.Source.Privacy)
	})

	t.Run("verify_credentials refuses a caller who is not a User", func(t *testing.T) {
		for _, auth := range []model.Authorization{{}, {UserID: primitive.NewObjectID()}} {
			account, err := GetAccount_VerifyCredentials(site.server)(auth, txn.GetAccount_VerifyCredentials{Host: site.host})
			m1RequireFailure(t, err, "Unrecognized User")
			require.Equal(t, object.Account{}, account)
		}
	})

	t.Run("GetAccount reads a local User by ID or address, for any caller", func(t *testing.T) {
		for _, auth := range []model.Authorization{m1Auth(alice), m1Auth(bob), {}} {
			for _, id := range []string{bob.UserID.Hex(), bob.ProfileURL} {
				account, err := GetAccount(site.server)(auth, txn.GetAccount{Host: site.host, ID: id})
				require.NoError(t, err)
				require.Equal(t, bob.UserID.Hex(), account.ID)
				require.Equal(t, 1, account.StatusesCount)
				require.Nil(t, account.Source, "the source is only for the caller's own credentials")
			}
		}
	})

	t.Run("GetAccount reads a private User too", func(t *testing.T) {
		hidden := site.user(t, "hidden")
		hidden.IsPublic = false
		m1Save(t, site.session(t), "User", &hidden)

		// AGENTS.md records this as a known gap: IsPublic is not consulted
		account, err := GetAccount(site.server)(model.Authorization{}, txn.GetAccount{Host: site.host, ID: hidden.UserID.Hex()})
		require.NoError(t, err)
		require.Equal(t, "hidden", account.Username)
		require.False(t, account.Discoverable)
	})

	t.Run("GetAccount fetches a remote actor by its encoded ID or bare address", func(t *testing.T) {
		for _, id := range []string{amyID, amyURL} {
			account, err := GetAccount(site.server)(m1Auth(alice), txn.GetAccount{Host: site.host, ID: id})
			require.NoError(t, err)
			require.Equal(t, amyID, account.ID)
			require.Equal(t, "Remote amy", account.DisplayName)
			require.Equal(t, "amy@127.0.0.1", account.Acct)
			require.Equal(t, 3, account.FollowersCount)
			require.Equal(t, 2, account.FollowingCount)
			require.Equal(t, 1, account.StatusesCount)
		}
	})

	t.Run("GetAccount answers 404 for an ID that is no account", func(t *testing.T) {
		for _, id := range []string{"", "12345", "nobody", primitive.NewObjectID().Hex(), "u_!!!"} {
			_, err := GetAccount(site.server)(m1Auth(alice), txn.GetAccount{Host: site.host, ID: id})
			require.True(t, derp.IsNotFound(err), "%q", id)
			m1RequireFailure(t, err, "Unrecognized account")
		}
	})

	t.Run("GetAccount answers 502 for a remote account that cannot be reached", func(t *testing.T) {
		_, err := GetAccount(site.server)(m1Auth(alice), txn.GetAccount{Host: site.host, ID: ghostID})
		require.Equal(t, http.StatusBadGateway, derp.ErrorCode(err))
		m1RequireFailure(t, err, "Loading remote account")
	})

	t.Run("GetAccount describes an unreachable account from the caller's own follow records", func(t *testing.T) {
		site.following(t, alice, m1DeadURL, "Ghost Label", "@ghost@127.0.0.1")

		account, err := GetAccount(site.server)(m1Auth(alice), txn.GetAccount{Host: site.host, ID: ghostID})
		require.NoError(t, err)
		require.Equal(t, ghostID, account.ID)
		require.Equal(t, "Ghost Label", account.DisplayName)

		_, err = GetAccount(site.server)(m1Auth(bob), txn.GetAccount{Host: site.host, ID: ghostID})
		require.Equal(t, http.StatusBadGateway, derp.ErrorCode(err), "another caller has no such record")
	})

	t.Run("GetAccounts lists what it can find, in the order asked, and skips the rest", func(t *testing.T) {
		accounts, err := GetAccounts(site.server)(m1Auth(bob), txn.GetAccounts{Host: site.host, IDs: []string{
			amyID, "nobody", bob.UserID.Hex(), ghostID, "", alice.ProfileURL, bob.UserID.Hex(),
		}})
		require.NoError(t, err)
		require.Equal(t, []string{"amy", "bob", "alice", "bob"}, m1AccountNames(accounts), "a repeat is answered twice")
		require.Equal(t, 1, accounts[1].StatusesCount)

		accounts, err = GetAccounts(site.server)(m1Auth(bob), txn.GetAccounts{Host: site.host})
		require.NoError(t, err)
		require.Equal(t, []object.Account{}, accounts)
	})

	t.Run("lookup fetches by address and answers with the handle that was asked for", func(t *testing.T) {
		account, err := GetAccount_Lookup(site.server)(m1Auth(alice), txn.GetAccount_Lookup{Host: site.host, Acct: amyURL})
		require.NoError(t, err)
		require.Equal(t, amyID, account.ID)
		require.Equal(t, amyURL, account.Acct, "the caller's own spelling replaces the derived handle")
		require.Equal(t, "amy", account.Username)
	})

	t.Run("lookup maps whatever document it is given, actor or not", func(t *testing.T) {
		// This looks wrong: a Note is answered as an account
		account, err := GetAccount_Lookup(site.server)(m1Auth(alice), txn.GetAccount_Lookup{Host: site.host, Acct: notAnActor})
		require.NoError(t, err)
		require.Equal(t, model.EncodeRemoteAccountID(notAnActor), account.ID)
		require.Empty(t, account.Username)
	})

	t.Run("lookup answers 502 for anything it cannot load, a local username included", func(t *testing.T) {
		for _, acct := range []string{"", m1DeadURL, "not a handle", "alice", "@ghost@127.0.0.1:1"} {
			account, err := GetAccount_Lookup(site.server)(m1Auth(alice), txn.GetAccount_Lookup{Host: site.host, Acct: acct})
			require.Equal(t, http.StatusBadGateway, derp.ErrorCode(err), "%q", acct)
			require.Equal(t, object.Account{}, account)
		}
	})

	t.Run("an unknown host is refused by every read", func(t *testing.T) {
		const host = "unknown.example"

		_, err := GetAccount_VerifyCredentials(site.server)(m1Auth(alice), txn.GetAccount_VerifyCredentials{Host: host})
		m1RequireFailure(t, err, "Unrecognized Domain")

		_, err = GetAccount(site.server)(m1Auth(alice), txn.GetAccount{Host: host, ID: alice.UserID.Hex()})
		m1RequireFailure(t, err, "Unrecognized Domain")

		_, err = GetAccounts(site.server)(m1Auth(alice), txn.GetAccounts{Host: host, IDs: []string{alice.UserID.Hex()}})
		m1RequireFailure(t, err, "Unrecognized Domain")

		_, err = GetAccount_Lookup(site.server)(m1Auth(alice), txn.GetAccount_Lookup{Host: host, Acct: amyURL})
		m1RequireFailure(t, err, "Unrecognized Domain")

		_, _, err = GetAccount_Search(site.server)(m1Auth(alice), txn.GetAccount_Search{Host: host, Q: "a"})
		m1RequireFailure(t, err, "Unrecognized Domain")

		_, err = GetAccount_Relationships(site.server)(m1Auth(alice), txn.GetAccount_Relationships{Host: host})
		m1RequireFailure(t, err, "Unrecognized Domain")
	})

	t.Run("a closed database fails the caller's own account, and hides everyone else's", func(t *testing.T) {
		closed := m1ClosedSite(t)

		_, err := GetAccount_VerifyCredentials(closed.server)(m1Auth(alice), txn.GetAccount_VerifyCredentials{Host: closed.host})
		m1RequireFailure(t, err, "Unrecognized User")

		// This looks wrong: a database failure is answered as "no such account"
		_, err = GetAccount(closed.server)(m1Auth(alice), txn.GetAccount{Host: closed.host, ID: alice.UserID.Hex()})
		m1RequireFailure(t, err, "Unrecognized account")
		require.True(t, derp.IsNotFound(err))

		accounts, err := GetAccounts(closed.server)(m1Auth(alice), txn.GetAccounts{Host: closed.host, IDs: []string{alice.UserID.Hex()}})
		require.NoError(t, err)
		require.Empty(t, accounts)
	})
}

// TestAccountSearch covers the type-ahead search of local Users and of the caller's follows
func TestAccountSearch(t *testing.T) {

	site := m1NewSite(t)
	remote := m1NewRemote(t)
	session := site.session(t)

	viewer := site.user(t, "viewer")
	anna := site.user(t, "anna")
	site.user(t, "annabel")
	site.user(t, "ANNIKA")
	site.user(t, "bob")

	secret := site.user(t, "annsecret")
	secret.IsPublic = false
	m1Save(t, session, "User", &secret)

	amyURL := remote.actor("amy")
	site.following(t, viewer, amyURL, "Annie Remote", "@amy@remote.example")
	site.following(t, viewer, "https://remote.example/users/zed", "Zed", "@annotator@remote.example")
	site.following(t, anna, "https://remote.example/users/other", "Annoying", "@other@remote.example")

	search := func(auth model.Authorization, query txn.GetAccount_Search) []string {
		t.Helper()
		query.Host = site.host
		accounts, pageInfo, err := GetAccount_Search(site.server)(auth, query)
		require.NoError(t, err)
		require.Equal(t, toot.PageInfo{}, pageInfo)
		require.NotNil(t, accounts)
		return m1AccountNames(accounts)
	}

	t.Run("public local usernames are matched by prefix, in any letter case", func(t *testing.T) {
		require.ElementsMatch(t, []string{"anna", "annabel", "ANNIKA"}, search(m1Auth(viewer), txn.GetAccount_Search{Q: "ann"}))
		require.ElementsMatch(t, []string{"anna", "annabel", "ANNIKA"}, search(m1Auth(viewer), txn.GetAccount_Search{Q: "@ANN  "}), "a leading @ and trailing spaces are dropped")

		// The @ is trimmed before the spaces, so a space in front of it leaves the @ in the query
		require.Empty(t, search(m1Auth(viewer), txn.GetAccount_Search{Q: "  @ANN"}))
		require.ElementsMatch(t, []string{"anna", "annabel"}, search(model.Authorization{}, txn.GetAccount_Search{Q: "anna"}), "an anonymous caller may search")
		require.Empty(t, search(m1Auth(viewer), txn.GetAccount_Search{Q: "nna"}), "only a prefix matches")
		require.Empty(t, search(m1Auth(viewer), txn.GetAccount_Search{Q: "annsecret"}), "a private User is never found")
	})

	t.Run("a blank query finds nobody", func(t *testing.T) {
		for _, query := range []string{"", " ", "@", " @ ", "\t\n"} {
			require.Empty(t, search(m1Auth(viewer), txn.GetAccount_Search{Q: query}), "%q", query)
		}
	})

	t.Run("the limit and offset page the matches", func(t *testing.T) {
		all := search(m1Auth(viewer), txn.GetAccount_Search{Q: "ann"})
		require.Len(t, all, 3)

		require.Equal(t, all[:1], search(m1Auth(viewer), txn.GetAccount_Search{Q: "ann", Limit: 1}))
		require.Equal(t, all[1:], search(m1Auth(viewer), txn.GetAccount_Search{Q: "ann", Offset: 1}))
		require.Equal(t, all[1:2], search(m1Auth(viewer), txn.GetAccount_Search{Q: "ann", Limit: 1, Offset: 1}))
		require.Empty(t, search(m1Auth(viewer), txn.GetAccount_Search{Q: "ann", Offset: 3}))
		require.Empty(t, search(m1Auth(viewer), txn.GetAccount_Search{Q: "ann", Offset: 1 << 30}))
		require.Equal(t, all, search(m1Auth(viewer), txn.GetAccount_Search{Q: "ann", Limit: -5, Offset: -5}), "negative values mean the defaults")
		require.Equal(t, all, search(m1Auth(viewer), txn.GetAccount_Search{Q: "ann", Limit: 1 << 30}))
	})

	t.Run("following=true searches the caller's own follows by handle or label", func(t *testing.T) {
		require.ElementsMatch(t, []string{"amy", "annotator"}, search(m1Auth(viewer), txn.GetAccount_Search{Q: "ann", Following: true}), "one by label, one by handle")
		require.Equal(t, []string{"amy"}, search(m1Auth(viewer), txn.GetAccount_Search{Q: "AMY", Following: true}))
		require.Equal(t, []string{"amy"}, search(m1Auth(viewer), txn.GetAccount_Search{Q: "@amy", Following: true}))
		require.Empty(t, search(m1Auth(viewer), txn.GetAccount_Search{Q: "other", Following: true}), "another User's follows are theirs alone")
		require.Empty(t, search(model.Authorization{}, txn.GetAccount_Search{Q: "ann", Following: true}))

		// The limit does not bound the query itself, only the answer
		require.Len(t, search(m1Auth(viewer), txn.GetAccount_Search{Q: "ann", Following: true, Limit: 1}), 1)
	})

	t.Run("an exact address or handle is resolved when the prefix search leaves room", func(t *testing.T) {
		require.Equal(t, []string{"amy"}, search(m1Auth(viewer), txn.GetAccount_Search{Q: amyURL}))
		require.Equal(t, []string{"anna"}, search(m1Auth(viewer), txn.GetAccount_Search{Q: "anna@" + site.host}), "a handle on this domain is a local User")
		require.Empty(t, search(m1Auth(viewer), txn.GetAccount_Search{Q: m1DeadURL}), "a miss is no result, not an error")
		require.Empty(t, search(m1Auth(viewer), txn.GetAccount_Search{Q: amyURL, Offset: 1}))

		// A followed account found by address is not listed twice
		require.Equal(t, []string{"amy"}, search(m1Auth(viewer), txn.GetAccount_Search{Q: "amy", Following: true}))
	})

	t.Run("searchAccounts reports a failed query", func(t *testing.T) {
		_, err := searchAccounts(t.Context(), site.factory, site.deadSession(t), m1Auth(viewer), site.host, "ann", false, true, false, 10, 0)
		m1RequireFailure(t, err, "Querying users")

		_, err = searchAccounts(t.Context(), site.factory, site.deadSession(t), m1Auth(viewer), site.host, "ann", true, true, false, 10, 0)
		m1RequireFailure(t, err, "Querying followings")
	})

	t.Run("a closed database fails the search", func(t *testing.T) {
		closed := m1ClosedSite(t)
		accounts, _, err := GetAccount_Search(closed.server)(m1Auth(viewer), txn.GetAccount_Search{Host: closed.host, Q: "ann"})
		m1RequireFailure(t, err, "Searching accounts")
		require.Nil(t, accounts)
	})
}

// FuzzResolveAccountID confirms an encoded remote ID always decodes back to an absolute address
func FuzzResolveAccountID(f *testing.F) {

	for _, seed := range []string{"https://remote.example/users/amy", "", "u_", "u_!!!", "mailto:a@b", "/relative", "\xff", "http://[::1", strconv.Itoa(12345)} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, value string) {

		// These are the two steps of resolveAccountURL and resolveAccountID that need no database
		encoded := model.EncodeRemoteAccountID(value)
		decoded, ok := model.DecodeRemoteAccountID(encoded)

		if ok {
			require.Equal(t, value, decoded)
		}

		if address, ok := model.DecodeRemoteAccountID(value); ok {
			require.NotEmpty(t, address)
			require.True(t, strings.HasPrefix(value, "u_"))
		}

		require.Equal(t, value == "x", accountsContainID([]object.Account{{ID: "x"}}, value))
	})
}

// FuzzDocumentToStatus confirms any post content builds a status that keeps its address and warning
func FuzzDocumentToStatus(f *testing.F) {

	f.Add("https://a.example/notes/1", "<p>Hello <a href=\"/x\">#Cats</a></p>", "warning", "#Cats")
	f.Add("", "", "", "")
	f.Add("not a url", "<script>alert(1)</script>", "\xff", "\xff")
	f.Add("https://a.example/notes/2", "<a>#</a><a>#a</a>", "", "a")
	f.Add("0", "0", "0\r", "0")

	f.Fuzz(func(t *testing.T, id string, content string, summary string, tagName string) {

		document := streams.NewDocument(map[string]any{
			"id":      id,
			"type":    "Note",
			"content": content,
			"summary": summary,
			"tag":     []any{map[string]any{"type": "Hashtag", "name": tagName, "href": "https://a.example/search?q=" + tagName}},
		})

		status := documentToStatus(document, object.Account{})

		require.Equal(t, model.EncodeRemoteStatusID(id), status.ID)
		require.Equal(t, id, status.URI)

		// RULE: the summary passes through hannibal's sanitizer, so only its emptiness is held to
		require.Equal(t, status.SpoilerText != "", status.Sensitive)

		// This looks wrong: a post addressed to nobody at all is labelled public
		require.Equal(t, "public", status.Visibility)
	})
}

// TestAccountStatuses covers a local User's posts and a remote account's outbox, pins and feed
func TestAccountStatuses(t *testing.T) {

	site := m1NewSite(t)
	remote := m1NewRemote(t)
	session := site.session(t)
	alice := site.user(t, "alice")
	bob := site.user(t, "bob")

	list := func(auth model.Authorization, query txn.GetAccount_Statuses) ([]object.Status, toot.PageInfo) {
		t.Helper()
		query.Host = site.host
		statuses, pageInfo, err := GetAccount_Statuses(site.server)(auth, query)
		require.NoError(t, err, m1ErrorText(err))
		return statuses, pageInfo
	}

	t.Run("a User with no posts has an empty list and no cursors", func(t *testing.T) {
		statuses, pageInfo := list(m1Auth(bob), txn.GetAccount_Statuses{ID: alice.UserID.Hex()})
		require.Empty(t, statuses)
		require.Equal(t, toot.PageInfo{}, pageInfo)
	})

	// Five posts, oldest first: plain, tagged, pinned, a reply to bob, and a reply to herself
	_, bobPost := site.post(t, bob, "Bob's post", "")
	_, plain := site.post(t, alice, "A plain post", "")
	_, tagged := site.post(t, alice, "A post about #Gardening", "")
	_, pinned := site.post(t, alice, "A pinned post", "")
	_, replyToBob := site.reply(t, alice, "A reply to bob", bobPost.URL)
	_, replyToSelf := site.reply(t, alice, "A reply to myself", plain.URL)
	hidden := m1HiddenArticle(t, site, alice)

	pinned.IsFeatured = true

	// Give each post its own create date, so the order and the cursors are certain
	base := time.Now().UnixMilli() - 10000

	for index, stream := range []*model.Stream{&plain, &tagged, &pinned, &replyToBob, &replyToSelf} {
		stream.CreateDate = base + int64(index)*1000
		m1Save(t, session, "Stream", stream)
	}

	// One post has an uploaded picture
	picture := model.NewAttachment(model.AttachmentObjectTypeStream, tagged.StreamID)
	picture.ContentType = "image/png"
	picture.URL = "https://emissary.example/picture.png"
	m1Save(t, session, "Attachment", &picture)

	all := []string{replyToSelf.StreamID.Hex(), replyToBob.StreamID.Hex(), pinned.StreamID.Hex(), tagged.StreamID.Hex(), plain.StreamID.Hex()}

	t.Run("posts are listed newest first, for the owner, a stranger and an anonymous caller", func(t *testing.T) {
		for _, auth := range []model.Authorization{m1Auth(alice), m1Auth(bob), {}} {
			for _, id := range []string{alice.UserID.Hex(), alice.ProfileURL} {
				statuses, pageInfo := list(auth, txn.GetAccount_Statuses{ID: id})
				require.Equal(t, all, m1StatusIDs(statuses), "the unpublished article is never listed, even to its author")
				require.Equal(t, strconv.FormatInt(plain.CreateDate, 10), pageInfo.MaxID)
				require.Equal(t, strconv.FormatInt(replyToSelf.CreateDate, 10), pageInfo.MinID)
			}
		}

		require.NotContains(t, all, hidden.StreamID.Hex())
	})

	t.Run("pinned=true lists only the featured posts", func(t *testing.T) {
		statuses, pageInfo := list(m1Auth(bob), txn.GetAccount_Statuses{ID: alice.UserID.Hex(), Pinned: true})
		require.Equal(t, []string{pinned.StreamID.Hex()}, m1StatusIDs(statuses))
		require.Equal(t, pageInfo.MaxID, pageInfo.MinID)
	})

	t.Run("tagged lists only posts with that hashtag, with or without the number sign", func(t *testing.T) {
		for _, tag := range []string{"Gardening", "#Gardening"} {
			statuses, _ := list(m1Auth(bob), txn.GetAccount_Statuses{ID: alice.UserID.Hex(), Tagged: tag})
			require.Equal(t, []string{tagged.StreamID.Hex()}, m1StatusIDs(statuses), tag)
		}

		// This looks wrong: with no SearchTag on record, a lower-case name misses the tag as it was written
		statuses, _ := list(m1Auth(bob), txn.GetAccount_Statuses{ID: alice.UserID.Hex(), Tagged: "gardening"})
		require.Empty(t, statuses)

		statuses, _ = list(m1Auth(bob), txn.GetAccount_Statuses{ID: alice.UserID.Hex(), Tagged: "Unused"})
		require.Empty(t, statuses)

		statuses, _ = list(m1Auth(bob), txn.GetAccount_Statuses{ID: alice.UserID.Hex(), Tagged: "#"})
		require.Len(t, statuses, 5, "a bare number sign is no filter")
	})

	t.Run("only_media keeps posts with an upload, and exclude_replies keeps replies to the owner's own posts", func(t *testing.T) {
		statuses, _ := list(m1Auth(bob), txn.GetAccount_Statuses{ID: alice.UserID.Hex(), OnlyMedia: true})
		require.Equal(t, []string{tagged.StreamID.Hex()}, m1StatusIDs(statuses))

		statuses, _ = list(m1Auth(bob), txn.GetAccount_Statuses{ID: alice.UserID.Hex(), ExcludeReplies: true})
		require.Equal(t, []string{replyToSelf.StreamID.Hex(), pinned.StreamID.Hex(), tagged.StreamID.Hex(), plain.StreamID.Hex()}, m1StatusIDs(statuses))

		statuses, _ = list(m1Auth(bob), txn.GetAccount_Statuses{ID: alice.UserID.Hex(), ExcludeReplies: true, OnlyMedia: true, Pinned: true})
		require.Empty(t, statuses)
	})

	t.Run("the limit and each kind of cursor page the list", func(t *testing.T) {
		statuses, first := list(m1Auth(bob), txn.GetAccount_Statuses{ID: alice.UserID.Hex(), Limit: 2})
		require.Equal(t, all[:2], m1StatusIDs(statuses))

		statuses, second := list(m1Auth(bob), txn.GetAccount_Statuses{ID: alice.UserID.Hex(), Limit: 2, MaxID: first.MaxID})
		require.Equal(t, all[2:4], m1StatusIDs(statuses))

		statuses, _ = list(m1Auth(bob), txn.GetAccount_Statuses{ID: alice.UserID.Hex(), Limit: 2, MaxID: second.MaxID})
		require.Equal(t, all[4:], m1StatusIDs(statuses))

		// A client may send a status ID as the cursor, which is resolved to that post's date
		statuses, _ = list(m1Auth(bob), txn.GetAccount_Statuses{ID: alice.UserID.Hex(), MaxID: pinned.StreamID.Hex()})
		require.Equal(t, all[3:], m1StatusIDs(statuses))

		statuses, _ = list(m1Auth(bob), txn.GetAccount_Statuses{ID: alice.UserID.Hex(), MinID: pinned.StreamID.Hex()})
		require.Equal(t, all[:2], m1StatusIDs(statuses))

		statuses, _ = list(m1Auth(bob), txn.GetAccount_Statuses{ID: alice.UserID.Hex(), SinceID: strconv.FormatInt(replyToBob.CreateDate, 10)})
		require.Equal(t, all[:1], m1StatusIDs(statuses))

		// A cursor that names nothing is ignored
		statuses, _ = list(m1Auth(bob), txn.GetAccount_Statuses{ID: alice.UserID.Hex(), MaxID: primitive.NewObjectID().Hex(), MinID: "garbage"})
		require.Len(t, statuses, 5)

		for _, limit := range []int64{-1, 0, 41, 1 << 40} {
			statuses, _ = list(m1Auth(bob), txn.GetAccount_Statuses{ID: alice.UserID.Hex(), Limit: limit})
			require.Len(t, statuses, 5)
		}
	})

	t.Run("a filter reads further batches to fill the page", func(t *testing.T) {
		statuses, _ := list(m1Auth(bob), txn.GetAccount_Statuses{ID: alice.UserID.Hex(), Limit: 1, OnlyMedia: true})
		require.Equal(t, []string{tagged.StreamID.Hex()}, m1StatusIDs(statuses), "found in the fourth batch of one")

		statuses, _ = list(m1Auth(bob), txn.GetAccount_Statuses{ID: alice.UserID.Hex(), Limit: 1, ExcludeReplies: true, MaxID: strconv.FormatInt(replyToSelf.CreateDate, 10)})
		require.Equal(t, []string{pinned.StreamID.Hex()}, m1StatusIDs(statuses))
	})

	t.Run("an ID that is no account is refused", func(t *testing.T) {
		for _, id := range []string{"", "nobody", primitive.NewObjectID().Hex(), "u_!!!"} {
			statuses, _, err := GetAccount_Statuses(site.server)(m1Auth(bob), txn.GetAccount_Statuses{Host: site.host, ID: id})
			m1RequireFailure(t, err, "Unrecognized User")
			require.True(t, derp.IsNotFound(err), "%q", id)
			require.Nil(t, statuses)
		}
	})

	// A remote account whose outbox holds two posts, a boost, a reply, a post with a picture, and junk
	posterURL := remote.actor("poster")
	posterID := model.EncodeRemoteAccountID(posterURL)

	note := func(path string, extra map[string]any) map[string]any {
		value := map[string]any{"id": remote.url(path), "type": "Note", "attributedTo": posterURL, "content": "<p>" + path + "</p>", "published": "2026-01-02T03:04:05Z"}
		for key, item := range extra {
			value[key] = item
		}
		return value
	}

	create := func(object any) map[string]any {
		return map[string]any{"type": "Create", "actor": posterURL, "object": object}
	}

	remote.put("/users/poster/outbox", map[string]any{"type": "OrderedCollection", "totalItems": 7, "orderedItems": []any{
		create(note("/notes/one", nil)),
		map[string]any{"type": "Announce", "actor": posterURL, "object": "https://elsewhere.example/notes/boosted"},
		create(note("/notes/reply", map[string]any{"inReplyTo": remote.url("/notes/one")})),
		create(note("/notes/media", map[string]any{"attachment": []any{map[string]any{"type": "Document", "mediaType": "image/png", "url": remote.url("/media/1.png")}}})),
		create(map[string]any{"type": "Note", "content": "<p>no address</p>"}),
		create(note("/notes/empty", map[string]any{"content": ""})),
		create(note("/notes/two", nil)),
	}})

	remote.put("/users/poster/featured", map[string]any{"type": "OrderedCollection", "orderedItems": []any{remote.url("/notes/pinned"), remote.url("/notes/missing"), remote.url("/notes/hollow")}})
	remote.note("/notes/pinned", posterURL, "<p>pinned on the other server</p>", nil)
	remote.put("/notes/hollow", map[string]any{"type": "Note", "attributedTo": posterURL})
	remote.documents["/users/poster"]["featured"] = remote.url("/users/poster/featured")

	uris := func(statuses []object.Status) []string {
		result := make([]string, len(statuses))
		for index, status := range statuses {
			result[index] = strings.TrimPrefix(status.URI, remote.server.URL)
		}
		return result
	}

	t.Run("a remote account's posts come from its outbox, skipping boosts and unusable items", func(t *testing.T) {
		statuses, pageInfo := list(m1Auth(bob), txn.GetAccount_Statuses{ID: posterID})
		require.Equal(t, []string{"/notes/one", "/notes/reply", "/notes/media", "/notes/two"}, uris(statuses))
		require.Equal(t, toot.PageInfo{}, pageInfo, "the one page is all there is")

		require.Equal(t, "poster", statuses[0].Account.Username)
		require.Equal(t, model.EncodeRemoteStatusID(remote.url("/notes/one")), statuses[0].ID)
		require.Equal(t, model.EncodeRemoteStatusID(remote.url("/notes/one")), statuses[1].InReplyToID)
		require.Len(t, statuses[2].MediaAttachments, 1)
	})

	t.Run("the remote list honours exclude_replies, only_media and the limit", func(t *testing.T) {
		statuses, _ := list(m1Auth(bob), txn.GetAccount_Statuses{ID: posterID, ExcludeReplies: true})
		require.Equal(t, []string{"/notes/one", "/notes/media", "/notes/two"}, uris(statuses))

		statuses, _ = list(m1Auth(bob), txn.GetAccount_Statuses{ID: posterID, OnlyMedia: true})
		require.Equal(t, []string{"/notes/media"}, uris(statuses))

		statuses, _ = list(m1Auth(bob), txn.GetAccount_Statuses{ID: posterID, Limit: 2})
		require.Equal(t, []string{"/notes/one", "/notes/reply"}, uris(statuses))
	})

	t.Run("asking a remote account for another page gets an empty one", func(t *testing.T) {
		for _, query := range []txn.GetAccount_Statuses{{MaxID: "1"}, {MinID: "1"}, {SinceID: "1"}} {
			query.ID = posterID
			statuses, pageInfo := list(m1Auth(bob), query)
			require.Equal(t, []object.Status{}, statuses)
			require.Equal(t, toot.PageInfo{}, pageInfo)
		}
	})

	t.Run("a remote account's pinned posts come from its featured collection", func(t *testing.T) {
		statuses, pageInfo := list(m1Auth(bob), txn.GetAccount_Statuses{ID: posterID, Pinned: true, MaxID: "ignored"})
		require.Equal(t, []string{"/notes/pinned"}, uris(statuses), "a post that cannot be read, or has no content, is left out")
		require.True(t, statuses[0].Pinned)
		require.Equal(t, toot.PageInfo{}, pageInfo)

		statuses, _ = list(m1Auth(bob), txn.GetAccount_Statuses{ID: model.EncodeRemoteAccountID(m1DeadURL), Pinned: true})
		require.Equal(t, []object.Status{}, statuses, "an unreachable account has no pins")
	})

	t.Run("a post already in the caller's feed keeps its NewsItem ID", func(t *testing.T) {
		newsItem := site.newsItem(t, bob, remote.url("/notes/two"), posterURL, 700)

		statuses, _ := list(m1Auth(bob), txn.GetAccount_Statuses{ID: posterID})
		require.Equal(t, newsItem.NewsItemID.Hex(), statuses[3].ID)

		statuses, _ = list(m1Auth(alice), txn.GetAccount_Statuses{ID: posterID})
		require.Equal(t, model.EncodeRemoteStatusID(remote.url("/notes/two")), statuses[3].ID, "another caller still gets the encoded address")
	})

	t.Run("an account with an empty or unreadable outbox falls back to the caller's news feed", func(t *testing.T) {
		quietURL := remote.actor("quiet")
		quietNote := remote.note("/notes/quiet-1", quietURL, "<p>seen in the feed</p>", nil)
		quietReply := remote.note("/notes/quiet-2", quietURL, "<p>a reply seen in the feed</p>", nil)
		boosted := remote.note("/notes/quiet-boost", posterURL, "<p>boosted by quiet</p>", nil)

		primary := site.newsItem(t, bob, quietNote, quietURL, 300)

		reply := site.newsItem(t, bob, quietReply, quietURL, 200)
		reply.Origin.Type = model.OriginTypeReply
		m1Save(t, session, "NewsFeed", &reply)

		announce := site.newsItem(t, bob, boosted, quietURL, 100)
		announce.Origin.Type = model.OriginTypeAnnounce
		m1Save(t, session, "NewsFeed", &announce)

		quietID := model.EncodeRemoteAccountID(quietURL)

		statuses, pageInfo := list(m1Auth(bob), txn.GetAccount_Statuses{ID: quietID})
		require.Equal(t, []string{primary.NewsItemID.Hex(), reply.NewsItemID.Hex()}, m1StatusIDs(statuses), "a boost is not the account's own post")
		require.Equal(t, toot.PageInfo{MaxID: "200", MinID: "300"}, pageInfo)

		statuses, _ = list(m1Auth(bob), txn.GetAccount_Statuses{ID: quietID, ExcludeReplies: true})
		require.Equal(t, []string{primary.NewsItemID.Hex()}, m1StatusIDs(statuses))

		statuses, pageInfo = list(m1Auth(bob), txn.GetAccount_Statuses{ID: quietID, OnlyMedia: true})
		require.Empty(t, statuses)
		require.Equal(t, toot.PageInfo{MaxID: "200", MinID: "300"}, pageInfo, "the cursors still cover the whole page read")

		statuses, _ = list(m1Auth(bob), txn.GetAccount_Statuses{ID: quietID, Limit: 1})
		require.Equal(t, []string{primary.NewsItemID.Hex()}, m1StatusIDs(statuses))

		statuses, _ = list(m1Auth(alice), txn.GetAccount_Statuses{ID: quietID})
		require.Empty(t, statuses, "another caller's feed holds nothing from this account")

		// An account that cannot be reached at all is served from the feed too
		ghostItem := site.newsItem(t, bob, quietNote+"?copy", m1DeadURL, 50)
		statuses, _ = list(m1Auth(bob), txn.GetAccount_Statuses{ID: model.EncodeRemoteAccountID(m1DeadURL)})
		require.Equal(t, []string{ghostItem.NewsItemID.Hex()}, m1StatusIDs(statuses))
	})

	t.Run("accountStatusesFromNewsFeed reports a failed query", func(t *testing.T) {
		_, _, err := accountStatusesFromNewsFeed(site.factory, site.deadSession(t), m1Auth(bob), txn.GetAccount_Statuses{}, posterURL)
		m1RequireFailure(t, err, "Querying news feed")
	})

	t.Run("an unknown host is refused, and a closed database reads as no such User", func(t *testing.T) {
		_, _, err := GetAccount_Statuses(site.server)(m1Auth(bob), txn.GetAccount_Statuses{Host: "unknown.example", ID: alice.UserID.Hex()})
		m1RequireFailure(t, err, "Unrecognized Domain")

		closed := m1ClosedSite(t)
		_, _, err = GetAccount_Statuses(closed.server)(m1Auth(bob), txn.GetAccount_Statuses{Host: closed.host, ID: alice.UserID.Hex()})
		m1RequireFailure(t, err, "Unrecognized User")
	})
}

// TestAccountFollowLists covers the follower and following lists of local and remote accounts
func TestAccountFollowLists(t *testing.T) {

	site := m1NewSite(t)
	remote := m1NewRemote(t)
	session := site.session(t)
	alice := site.user(t, "alice")
	bob := site.user(t, "bob")

	amyURL := remote.actor("amy")
	boURL := remote.actor("bo")

	// A remote account that publishes who follows it, and whom it follows
	starURL := remote.actor("star")
	remote.put("/users/star/followers", map[string]any{"type": "OrderedCollection", "totalItems": 2, "orderedItems": []any{amyURL, boURL}})
	remote.put("/users/star/following", map[string]any{"type": "OrderedCollection", "totalItems": 1, "orderedItems": []any{boURL}})
	starID := model.EncodeRemoteAccountID(starURL)

	followers := GetAccount_Followers(site.server)
	following := GetAccount_Following(site.server)

	t.Run("a User with no followers and no follows has two empty lists", func(t *testing.T) {
		accounts, pageInfo, err := followers(m1Auth(alice), txn.GetAccount_Followers{Host: site.host, ID: alice.UserID.Hex()})
		require.NoError(t, err)
		require.Equal(t, []object.Account{}, accounts)
		require.Equal(t, toot.PageInfo{}, pageInfo)

		accounts, pageInfo, err = following(m1Auth(alice), txn.GetAccount_Following{Host: site.host, ID: alice.UserID.Hex()})
		require.NoError(t, err)
		require.Equal(t, []object.Account{}, accounts)
		require.Equal(t, toot.PageInfo{}, pageInfo)
	})

	// alice's followers: two active people, one pending, one with no profile, and one of her Stream's
	first := site.follower(t, alice, amyURL, "Amy Follower", "@amy@remote.example")
	second := site.follower(t, alice, boURL, "Bo Follower", "@bo@remote.example")

	pending := site.follower(t, alice, "https://remote.example/users/pending", "Pending", "@pending@remote.example")
	pending.StateID = model.FollowerStatePending
	m1Save(t, session, "Follower", &pending)

	site.follower(t, alice, "", "Email Subscriber", "")

	streamFollower := site.follower(t, alice, "https://remote.example/users/stream-fan", "Stream Fan", "@fan@remote.example")
	streamFollower.ParentType = model.FollowerTypeStream
	m1Save(t, session, "Follower", &streamFollower)

	first.CreateDate = 1000
	m1Save(t, session, "Follower", &first)
	second.CreateDate = 2000
	m1Save(t, session, "Follower", &second)

	t.Run("the owner sees their own active followers, newest first", func(t *testing.T) {
		accounts, pageInfo, err := followers(m1Auth(alice), txn.GetAccount_Followers{Host: site.host, ID: alice.UserID.Hex()})
		require.NoError(t, err)
		require.Equal(t, []string{"bo", "amy"}, m1AccountNames(accounts))
		require.Equal(t, "Bo Follower", accounts[0].DisplayName)
		require.Equal(t, model.EncodeRemoteAccountID(boURL), accounts[0].ID)
		require.Equal(t, toot.PageInfo{}, pageInfo, "the list has no cursors")

		// The limit is applied before followers with no profile are dropped, so a page can come back short.
		// Here the single newest follower is the email subscriber, and the page is empty.
		accounts, _, err = followers(m1Auth(alice), txn.GetAccount_Followers{Host: site.host, ID: alice.ProfileURL, Limit: 1})
		require.NoError(t, err)
		require.Empty(t, accounts)

		followers, _, err := ownFollowers(site.factory, session, bob.UserID, exp.All(), 20)
		require.NoError(t, err)
		require.Empty(t, followers)

		_, _, err = ownFollowers(site.factory, site.deadSession(t), alice.UserID, exp.All(), 20)
		require.Error(t, err, "a failed query is an error")
	})

	t.Run("nobody else sees a local User's followers or follows", func(t *testing.T) {
		for _, auth := range []model.Authorization{m1Auth(bob), {}} {
			accounts, _, err := followers(auth, txn.GetAccount_Followers{Host: site.host, ID: alice.UserID.Hex()})
			require.NoError(t, err)
			require.Equal(t, []object.Account{}, accounts)

			accounts, _, err = following(auth, txn.GetAccount_Following{Host: site.host, ID: alice.UserID.Hex()})
			require.NoError(t, err)
			require.Equal(t, []object.Account{}, accounts)
		}
	})

	t.Run("the owner's follows are fetched live, or described from the record when they cannot be", func(t *testing.T) {
		site.following(t, alice, amyURL, "Amy Label", "@amy@remote.example")
		site.following(t, alice, m1DeadURL, "Ghost Label", "@ghost@remote.example")

		noProfile := site.following(t, alice, "", "No Profile", "")
		noProfile.URL = "http://127.0.0.1:1/feeds/rss"
		m1Save(t, session, "Following", &noProfile)

		accounts, pageInfo, err := following(m1Auth(alice), txn.GetAccount_Following{Host: site.host, ID: alice.UserID.Hex(), Limit: 1})
		require.NoError(t, err)
		require.Equal(t, toot.PageInfo{}, pageInfo)
		require.Len(t, accounts, 3, "the limit is not applied to the caller's own list")

		byID := map[string]object.Account{}
		for _, account := range accounts {
			byID[account.ID] = account
		}

		require.Equal(t, "Remote amy", byID[model.EncodeRemoteAccountID(amyURL)].DisplayName, "a reachable account is described by its own server")
		require.Equal(t, 3, byID[model.EncodeRemoteAccountID(amyURL)].FollowersCount)
		require.Equal(t, "Ghost Label", byID[model.EncodeRemoteAccountID(m1DeadURL)].DisplayName)
		require.Contains(t, byID, model.EncodeRemoteAccountID("http://127.0.0.1:1/feeds/rss"), "a follow with no profile is listed by its own address")
	})

	t.Run("a remote account's lists come from its own collections", func(t *testing.T) {
		accounts, _, err := followers(m1Auth(alice), txn.GetAccount_Followers{Host: site.host, ID: starID})
		require.NoError(t, err)
		require.Equal(t, []string{"amy", "bo"}, m1AccountNames(accounts))

		accounts, _, err = following(m1Auth(alice), txn.GetAccount_Following{Host: site.host, ID: starURL})
		require.NoError(t, err)
		require.Equal(t, []string{"bo"}, m1AccountNames(accounts))

		// An anonymous caller may read a published list, and a whole page is returned whatever the limit
		accounts, _, err = followers(model.Authorization{}, txn.GetAccount_Followers{Host: site.host, ID: starID, Limit: 1})
		require.NoError(t, err)
		require.Equal(t, []string{"amy", "bo"}, m1AccountNames(accounts))
	})

	t.Run("a remote account that cannot be reached has empty lists", func(t *testing.T) {
		ghostID := model.EncodeRemoteAccountID("http://127.0.0.1:1/users/nobody")

		accounts, _, err := followers(m1Auth(bob), txn.GetAccount_Followers{Host: site.host, ID: ghostID})
		require.NoError(t, err)
		require.Equal(t, []object.Account{}, accounts)

		accounts, _, err = following(m1Auth(bob), txn.GetAccount_Following{Host: site.host, ID: ghostID})
		require.NoError(t, err)
		require.Equal(t, []object.Account{}, accounts)
	})

	t.Run("an ID that is no account is a 404", func(t *testing.T) {
		for _, id := range []string{"", "nobody", primitive.NewObjectID().Hex(), "u_!!!"} {
			_, _, err := followers(m1Auth(alice), txn.GetAccount_Followers{Host: site.host, ID: id})
			require.True(t, derp.IsNotFound(err), "%q", id)
			m1RequireFailure(t, err, "Unrecognized account")

			_, _, err = following(m1Auth(alice), txn.GetAccount_Following{Host: site.host, ID: id})
			require.True(t, derp.IsNotFound(err), "%q", id)
		}
	})

	t.Run("an unknown host is refused", func(t *testing.T) {
		_, _, err := followers(m1Auth(alice), txn.GetAccount_Followers{Host: "unknown.example", ID: alice.UserID.Hex()})
		m1RequireFailure(t, err, "Unrecognized Domain")

		_, _, err = following(m1Auth(alice), txn.GetAccount_Following{Host: "unknown.example", ID: alice.UserID.Hex()})
		m1RequireFailure(t, err, "Unrecognized Domain")
	})
}

// TestAccountRelationships covers following, blocking, muting, notes and removing followers
func TestAccountRelationships(t *testing.T) {

	site := m1NewSite(t)
	remote := m1NewRemote(t)
	session := site.session(t)
	alice := site.user(t, "alice")
	bob := site.user(t, "bob")

	amyURL := remote.actor("amy")
	amyID := model.EncodeRemoteAccountID(amyURL)
	boURL := remote.actor("bo")
	boID := model.EncodeRemoteAccountID(boURL)

	relationship := func(auth model.Authorization, id string) object.Relationship {
		t.Helper()
		result, err := GetAccount_Relationships(site.server)(auth, txn.GetAccount_Relationships{Host: site.host, IDs: []string{id}})
		require.NoError(t, err)
		require.Len(t, result, 1)
		return result[0]
	}

	t.Run("strangers have a blank relationship, which echoes the ID that was asked", func(t *testing.T) {
		for _, id := range []string{amyID, amyURL, bob.UserID.Hex(), "", "garbage", primitive.NewObjectID().Hex()} {
			require.Equal(t, object.Relationship{ID: id, Languages: []string{}}, relationship(m1Auth(alice), id), "%q", id)
		}

		none, err := GetAccount_Relationships(site.server)(m1Auth(alice), txn.GetAccount_Relationships{Host: site.host})
		require.NoError(t, err)
		require.Equal(t, []object.Relationship{}, none)
	})

	t.Run("following a remote account saves the follow for the caller, and echoes the caller's ID", func(t *testing.T) {
		result, err := PostAccount_Follow(site.server)(m1Auth(alice), txn.PostAccount_Follow{Host: site.host, ID: amyID})
		require.NoError(t, err, m1ErrorText(err))
		require.Equal(t, amyID, result.ID)
		require.True(t, result.Following)

		stored := model.NewFollowing()
		require.NoError(t, site.factory.Following().LoadByURL(session, alice.UserID, amyURL, &stored))
		require.Equal(t, alice.UserID, stored.UserID)
		require.Equal(t, "Remote amy", stored.Label, "the record is filled in from the account's own server")

		after := relationship(m1Auth(alice), amyID)
		require.True(t, after.Following)
		require.True(t, after.ShowingReblogs)
		require.False(t, after.FollowedBy)

		require.False(t, relationship(m1Auth(bob), amyID).Following, "nobody else is following")
	})

	t.Run("following the same account twice keeps one record", func(t *testing.T) {
		_, err := PostAccount_Follow(site.server)(m1Auth(alice), txn.PostAccount_Follow{Host: site.host, ID: amyURL})
		require.NoError(t, err, m1ErrorText(err))

		records, err := site.factory.Following().RangeByUserID(session, alice.UserID)
		require.NoError(t, err)

		count := 0
		for range records {
			count++
		}

		require.Equal(t, 1, count)
	})

	t.Run("a private note is kept on the follow, and only there", func(t *testing.T) {
		result, err := PostAccount_Note(site.server)(m1Auth(alice), txn.PostAccount_Note{Host: site.host, ID: amyID, Comment: "met at the conference"})
		require.NoError(t, err, m1ErrorText(err))
		require.Equal(t, amyID, result.ID)
		require.Equal(t, "met at the conference", result.Note)
		require.True(t, result.Following)

		result, err = PostAccount_Note(site.server)(m1Auth(alice), txn.PostAccount_Note{Host: site.host, ID: amyID, Comment: ""})
		require.NoError(t, err)
		require.Empty(t, result.Note, "an empty comment clears the note")

		// The Following schema refuses markup in a note, and the earlier note is kept
		_, err = PostAccount_Note(site.server)(m1Auth(alice), txn.PostAccount_Note{Host: site.host, ID: amyID, Comment: "met at <b>the</b> conference"})
		m1RequireFailure(t, err, "Validating Following record")

		_, err = PostAccount_Note(site.server)(m1Auth(alice), txn.PostAccount_Note{Host: site.host, ID: boID, Comment: "not followed"})
		require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err))
		require.Equal(t, "Notes can only be added to accounts you follow", derp.Message(err))

		_, err = PostAccount_Note(site.server)(m1Auth(alice), txn.PostAccount_Note{Host: site.host, ID: "garbage", Comment: "x"})
		require.True(t, derp.IsNotFound(err))
		m1RequireFailure(t, err, "Unrecognized Account")
	})

	t.Run("unfollowing removes the caller's record, and fails when there is none", func(t *testing.T) {
		result, err := PostAccount_Unfollow(site.server)(m1Auth(alice), txn.PostAccount_Unfollow{Host: site.host, ID: amyID})
		require.NoError(t, err, m1ErrorText(err))
		require.Equal(t, amyID, result.ID)

		require.False(t, result.Following)
		require.False(t, relationship(m1Auth(alice), amyID).Following, "the stored relationship is gone")

		_, err = PostAccount_Unfollow(site.server)(m1Auth(alice), txn.PostAccount_Unfollow{Host: site.host, ID: amyID})
		m1RequireFailure(t, err, "Loading following")
		require.True(t, derp.IsNotFound(err))

		_, err = PostAccount_Unfollow(site.server)(m1Auth(alice), txn.PostAccount_Unfollow{Host: site.host, ID: "garbage"})
		m1RequireFailure(t, err, "Resolving account")
	})

	t.Run("following an ID that is no account is a 404, and nothing is saved", func(t *testing.T) {
		for _, id := range []string{"", "garbage", primitive.NewObjectID().Hex()} {
			_, err := PostAccount_Follow(site.server)(m1Auth(bob), txn.PostAccount_Follow{Host: site.host, ID: id})
			require.True(t, derp.IsNotFound(err), "%q", id)
			m1RequireFailure(t, err, "Resolving account")
		}
	})

	t.Run("following an account that cannot be reached fails", func(t *testing.T) {
		_, err := PostAccount_Follow(site.server)(m1Auth(bob), txn.PostAccount_Follow{Host: site.host, ID: model.EncodeRemoteAccountID("http://127.0.0.1:1/users/unreachable")})
		m1RequireFailure(t, err, "Saving following")
	})

	t.Run("blocking saves a BLOCK Rule for the caller", func(t *testing.T) {
		result, err := PostAccount_Block(site.server)(m1Auth(alice), txn.PostAccount_Block{Host: site.host, ID: boID})
		require.NoError(t, err, m1ErrorText(err))
		require.Equal(t, object.Relationship{ID: boID, Blocking: true}, result)

		after := relationship(m1Auth(alice), boID)
		require.True(t, after.Blocking)
		require.False(t, after.Muting)
		require.False(t, relationship(m1Auth(bob), boID).Blocking)
	})

	t.Run("a blocked account cannot be followed", func(t *testing.T) {
		_, err := PostAccount_Follow(site.server)(m1Auth(alice), txn.PostAccount_Follow{Host: site.host, ID: boID})
		m1RequireFailure(t, err, "Saving following")
		require.False(t, relationship(m1Auth(alice), boID).Following)
	})

	t.Run("muting an account that is already blocked turns the block into a mute", func(t *testing.T) {
		result, err := PostAccount_Mute(site.server)(m1Auth(alice), txn.PostAccount_Mute{Host: site.host, ID: boID})
		require.NoError(t, err, m1ErrorText(err))
		require.Equal(t, object.Relationship{ID: boID, Muting: true}, result)

		after := relationship(m1Auth(alice), boID)
		require.True(t, after.Muting)
		require.False(t, after.Blocking, "one Rule per account, so the mute replaced the block")
	})

	t.Run("unmute and unblock both remove whichever Rule the caller has", func(t *testing.T) {
		result, err := PostAccount_Unblock(site.server)(m1Auth(alice), txn.PostAccount_Unblock{Host: site.host, ID: boID})
		require.NoError(t, err, m1ErrorText(err))
		require.Equal(t, object.Relationship{ID: boID}, result, "the mute is removed by an unblock")
		require.False(t, relationship(m1Auth(alice), boID).Muting)

		_, err = PostAccount_Block(site.server)(m1Auth(alice), txn.PostAccount_Block{Host: site.host, ID: boURL})
		require.NoError(t, err)

		result, err = PostAccount_Unmute(site.server)(m1Auth(alice), txn.PostAccount_Unmute{Host: site.host, ID: boURL})
		require.NoError(t, err, m1ErrorText(err))
		require.Equal(t, object.Relationship{ID: boURL}, result, "the block is removed by an unmute")
		require.False(t, relationship(m1Auth(alice), boID).Blocking)
	})

	t.Run("unblocking or unmuting with no Rule fails, as does any ID that is no account", func(t *testing.T) {
		_, err := PostAccount_Unblock(site.server)(m1Auth(alice), txn.PostAccount_Unblock{Host: site.host, ID: boID})
		m1RequireFailure(t, err, "Loading rule")
		require.True(t, derp.IsNotFound(err))

		_, err = PostAccount_Unmute(site.server)(m1Auth(alice), txn.PostAccount_Unmute{Host: site.host, ID: boID})
		m1RequireFailure(t, err, "Loading rule")

		_, err = PostAccount_Block(site.server)(m1Auth(alice), txn.PostAccount_Block{Host: site.host, ID: "garbage"})
		m1RequireFailure(t, err, "Unrecognized Account")
		_, err = PostAccount_Unblock(site.server)(m1Auth(alice), txn.PostAccount_Unblock{Host: site.host, ID: "garbage"})
		m1RequireFailure(t, err, "Unrecognized Account")
		_, err = PostAccount_Mute(site.server)(m1Auth(alice), txn.PostAccount_Mute{Host: site.host, ID: ""})
		m1RequireFailure(t, err, "Unrecognized Account")
		_, err = PostAccount_Unmute(site.server)(m1Auth(alice), txn.PostAccount_Unmute{Host: site.host, ID: ""})
		m1RequireFailure(t, err, "Unrecognized Account")
	})

	t.Run("blocking or muting an account that cannot be reached is refused", func(t *testing.T) {
		ghostID := model.EncodeRemoteAccountID("http://127.0.0.1:1/users/unreachable")

		_, err := PostAccount_Block(site.server)(m1Auth(alice), txn.PostAccount_Block{Host: site.host, ID: ghostID})
		m1RequireFailure(t, err, "Saving rule")

		_, err = PostAccount_Mute(site.server)(m1Auth(alice), txn.PostAccount_Mute{Host: site.host, ID: ghostID})
		m1RequireFailure(t, err, "Saving rule")
	})

	t.Run("a relationship shows who follows the caller, and a block of the account's whole server", func(t *testing.T) {
		site.follower(t, alice, amyURL, "Amy", "@amy@remote.example")

		pending := site.follower(t, alice, boURL, "Bo", "@bo@remote.example")
		pending.StateID = model.FollowerStatePending
		m1Save(t, session, "Follower", &pending)

		require.True(t, relationship(m1Auth(alice), amyID).FollowedBy)
		require.False(t, relationship(m1Auth(alice), boID).FollowedBy, "a pending follower does not count")

		rule := model.NewRule()
		rule.UserID = alice.UserID
		rule.Type = model.RuleTypeDomain
		rule.Action = model.RuleActionBlock
		rule.Trigger = "127.0.0.1"
		rule.MatchKey = model.RuleMatchKey(model.RuleTypeDomain, "127.0.0.1")
		m1Save(t, session, "Rule", &rule)

		require.True(t, relationship(m1Auth(alice), amyID).DomainBlocking)
		require.False(t, relationship(m1Auth(alice), "https://elsewhere.example/users/x").DomainBlocking)
		require.False(t, relationship(m1Auth(bob), amyID).DomainBlocking, "another User's block is their own")

		require.NoError(t, session.Collection("Rule").HardDelete(exp.Equal("_id", rule.RuleID)))
	})

	t.Run("buildRelationship survives a failing database with a blank answer", func(t *testing.T) {
		result := buildRelationship(site.factory, site.deadSession(t), m1Auth(alice), amyID)
		require.Equal(t, object.Relationship{ID: amyID, Languages: []string{}}, result)
	})

	removeFollower := PostAccount_RemoveFromFollowers(site.server)

	t.Run("removing a follower deletes the record and answers with the relationship", func(t *testing.T) {
		require.True(t, relationship(m1Auth(alice), amyID).FollowedBy)

		result, err := removeFollower(m1Auth(alice), txn.PostAccount_RemoveFromFollowers{Host: site.host, ID: amyID})
		require.NoError(t, err, m1ErrorText(err))
		require.Equal(t, amyID, result.ID)
		require.False(t, result.FollowedBy)

		follower := model.NewFollower()
		require.True(t, derp.IsNotFound(site.factory.Follower().LoadByActor(session, alice.UserID, amyURL, &follower)))
	})

	t.Run("removing someone who is not a follower counts as done", func(t *testing.T) {
		for _, id := range []string{amyID, bob.UserID.Hex(), "https://elsewhere.example/users/x"} {
			result, err := removeFollower(m1Auth(alice), txn.PostAccount_RemoveFromFollowers{Host: site.host, ID: id})
			require.NoError(t, err, id)
			require.Equal(t, id, result.ID)
			require.False(t, result.FollowedBy)
		}
	})

	t.Run("a follower of one of the caller's Streams is left alone", func(t *testing.T) {
		fanURL := "https://remote.example/users/fan"
		fan := site.follower(t, alice, fanURL, "Fan", "@fan@remote.example")
		fan.ParentType = model.FollowerTypeStream
		m1Save(t, session, "Follower", &fan)

		_, err := removeFollower(m1Auth(alice), txn.PostAccount_RemoveFromFollowers{Host: site.host, ID: fanURL})
		require.NoError(t, err)

		follower := model.NewFollower()
		require.NoError(t, site.factory.Follower().LoadByActor(session, alice.UserID, fanURL, &follower), "the Stream's follower is still there")
	})

	t.Run("a follower who did not arrive by ActivityPub is removed without a Reject", func(t *testing.T) {
		emailURL := "https://remote.example/users/by-email"
		byEmail := site.follower(t, alice, emailURL, "By Email", "")
		byEmail.Method = model.FollowerMethodEmail
		m1Save(t, session, "Follower", &byEmail)

		_, err := removeFollower(m1Auth(alice), txn.PostAccount_RemoveFromFollowers{Host: site.host, ID: emailURL})
		require.NoError(t, err, m1ErrorText(err))

		follower := model.NewFollower()
		require.True(t, derp.IsNotFound(site.factory.Follower().LoadByActor(session, alice.UserID, emailURL, &follower)))
	})

	t.Run("a caller with a follower but no User record loses the follower and then fails", func(t *testing.T) {
		phantom := model.User{UserID: primitive.NewObjectID()}
		site.follower(t, phantom, boURL, "Bo", "@bo@remote.example")

		// The follower is removed before the User is loaded to sign the Reject
		_, err := removeFollower(m1Auth(phantom), txn.PostAccount_RemoveFromFollowers{Host: site.host, ID: boID})
		m1RequireFailure(t, err, "Loading user")

		follower := model.NewFollower()
		require.True(t, derp.IsNotFound(site.factory.Follower().LoadByActor(session, phantom.UserID, boURL, &follower)))
	})

	t.Run("an ID that is no account is a 404", func(t *testing.T) {
		for _, id := range []string{"", "garbage", primitive.NewObjectID().Hex()} {
			_, err := removeFollower(m1Auth(alice), txn.PostAccount_RemoveFromFollowers{Host: site.host, ID: id})
			require.True(t, derp.IsNotFound(err), "%q", id)
			m1RequireFailure(t, err, "Unrecognized account")
		}
	})

	t.Run("an unknown host is refused by every write", func(t *testing.T) {
		const host = "unknown.example"

		_, err := PostAccount_Follow(site.server)(m1Auth(alice), txn.PostAccount_Follow{Host: host, ID: amyID})
		m1RequireFailure(t, err, "Unrecognized Domain")
		_, err = PostAccount_Unfollow(site.server)(m1Auth(alice), txn.PostAccount_Unfollow{Host: host, ID: amyID})
		m1RequireFailure(t, err, "Unrecognized Domain")
		_, err = PostAccount_Block(site.server)(m1Auth(alice), txn.PostAccount_Block{Host: host, ID: amyID})
		m1RequireFailure(t, err, "Unrecognized Domain")
		_, err = PostAccount_Unblock(site.server)(m1Auth(alice), txn.PostAccount_Unblock{Host: host, ID: amyID})
		m1RequireFailure(t, err, "Unrecognized Domain")
		_, err = PostAccount_Mute(site.server)(m1Auth(alice), txn.PostAccount_Mute{Host: host, ID: amyID})
		m1RequireFailure(t, err, "Unrecognized Domain")
		_, err = PostAccount_Unmute(site.server)(m1Auth(alice), txn.PostAccount_Unmute{Host: host, ID: amyID})
		m1RequireFailure(t, err, "Unrecognized Domain")
		_, err = PostAccount_Note(site.server)(m1Auth(alice), txn.PostAccount_Note{Host: host, ID: amyID})
		m1RequireFailure(t, err, "Unrecognized Domain")
		_, err = removeFollower(m1Auth(alice), txn.PostAccount_RemoveFromFollowers{Host: host, ID: amyID})
		m1RequireFailure(t, err, "Unrecognized Domain")
	})

	t.Run("a closed database fails the writes that read first", func(t *testing.T) {
		closed := m1ClosedSite(t)

		_, err := PostAccount_Note(closed.server)(m1Auth(alice), txn.PostAccount_Note{Host: closed.host, ID: amyID})
		m1RequireFailure(t, err, "Loading following")
		require.False(t, derp.IsNotFound(err))

		_, err = PostAccount_RemoveFromFollowers(closed.server)(m1Auth(alice), txn.PostAccount_RemoveFromFollowers{Host: closed.host, ID: amyID})
		m1RequireFailure(t, err, "Loading follower")

		_, err = PostAccount_Unfollow(closed.server)(m1Auth(alice), txn.PostAccount_Unfollow{Host: closed.host, ID: amyID})
		m1RequireFailure(t, err, "Loading following")

		_, err = PostAccount_Unblock(closed.server)(m1Auth(alice), txn.PostAccount_Unblock{Host: closed.host, ID: amyID})
		m1RequireFailure(t, err, "Loading rule")

		_, err = PostAccount_Unmute(closed.server)(m1Auth(alice), txn.PostAccount_Unmute{Host: closed.host, ID: amyID})
		m1RequireFailure(t, err, "Loading rule")
	})
}

// m1ProfileFields builds the profile fields of an update request, keyed by position
func m1ProfileFields(t *testing.T, pairs ...string) txn.PatchAccount_UpdateCredentials {

	t.Helper()

	// The field type is anonymous, so the values are decoded into it instead of written as a literal
	fields := map[string]map[string]string{}

	for index := 0; index+1 < len(pairs); index += 2 {
		fields[strconv.Itoa(index/2)] = map[string]string{"name": pairs[index], "value": pairs[index+1]}
	}

	encoded, err := json.Marshal(map[string]any{"fields_attributes": fields})
	require.NoError(t, err)

	result := txn.PatchAccount_UpdateCredentials{}
	require.NoError(t, json.Unmarshal(encoded, &result))

	return result
}

// TestPatchAccount_UpdateCredentials covers each field a client may change on its own profile
func TestPatchAccount_UpdateCredentials(t *testing.T) {

	site := m1NewSite(t)
	session := site.session(t)
	alice := site.user(t, "alice")

	patch := PatchAccount_UpdateCredentials(site.server)

	// stored returns the User as the database holds it
	stored := func() model.User {
		t.Helper()
		result := model.NewUser()
		require.NoError(t, site.factory.User().LoadByID(session, alice.UserID, &result))
		return result
	}

	pointer := func(value string) *string { return &value }
	no, yes := false, true

	t.Run("an empty update changes nothing", func(t *testing.T) {
		account, err := patch(m1Auth(alice), txn.PatchAccount_UpdateCredentials{Host: site.host})
		require.NoError(t, err, m1ErrorText(err))
		require.Equal(t, alice.UserID.Hex(), account.ID)
		require.Equal(t, "Display alice", account.DisplayName)
		require.NotNil(t, account.Source)
		require.True(t, stored().IsPublic)
	})

	t.Run("only the fields that were sent are changed", func(t *testing.T) {
		account, err := patch(m1Auth(alice), txn.PatchAccount_UpdateCredentials{Host: site.host, DisplayName: pointer("Alice A.")})
		require.NoError(t, err, m1ErrorText(err))
		require.Equal(t, "Alice A.", account.DisplayName)

		account, err = patch(m1Auth(alice), txn.PatchAccount_UpdateCredentials{Host: site.host, Note: pointer("A plain bio")})
		require.NoError(t, err, m1ErrorText(err))
		require.Equal(t, "Alice A.", account.DisplayName, "the name sent earlier is kept")
		require.Equal(t, "A plain bio", account.Source.Note)
		require.Equal(t, "A plain bio", stored().StatusMessage)

		account, err = patch(m1Auth(alice), txn.PatchAccount_UpdateCredentials{Host: site.host, Discoverable: &no})
		require.NoError(t, err, m1ErrorText(err))
		require.False(t, account.Discoverable)
		require.False(t, stored().IsPublic)

		_, err = patch(m1Auth(alice), txn.PatchAccount_UpdateCredentials{Host: site.host, Discoverable: &yes, Locked: &yes, Bot: &yes})
		require.NoError(t, err, m1ErrorText(err))
		require.True(t, stored().IsPublic, "locked and bot are accepted and ignored")
	})

	t.Run("a blank note clears the bio", func(t *testing.T) {
		account, err := patch(m1Auth(alice), txn.PatchAccount_UpdateCredentials{Host: site.host, Note: pointer("")})
		require.NoError(t, err, m1ErrorText(err))
		require.Empty(t, account.Source.Note)
		require.Empty(t, stored().StatusMessage)
	})

	t.Run("profile fields replace the User's links, in the order sent", func(t *testing.T) {
		update := m1ProfileFields(t, "Site", "https://alice.example", "Code", "git.example/alice", "", "")
		update.Host = site.host

		account, err := patch(m1Auth(alice), update)
		require.NoError(t, err, m1ErrorText(err))
		require.Len(t, account.Source.Fields, 2, "a blank pair is dropped")
		require.Equal(t, "Site", account.Source.Fields[0].Name)
		require.Equal(t, "Code", account.Source.Fields[1].Name)

		links := stored().Links
		require.Len(t, links, 2)
		require.Equal(t, "https://alice.example", links[0].ProfileURL)
		require.Equal(t, "https://git.example/alice", links[1].ProfileURL, "a bare address gets a scheme")

		// An empty set of fields clears them, while leaving them out keeps them
		_, err = patch(m1Auth(alice), txn.PatchAccount_UpdateCredentials{Host: site.host, DisplayName: pointer("Alice B.")})
		require.NoError(t, err)
		require.Len(t, stored().Links, 2)

		cleared := m1ProfileFields(t)
		cleared.Host = site.host
		_, err = patch(m1Auth(alice), cleared)
		require.NoError(t, err)
		require.Empty(t, stored().Links)
	})

	t.Run("a field that is not a web address, or has no label, is a 422 and nothing is saved", func(t *testing.T) {
		for _, pair := range [][]string{{"Pronouns", "they/them are fine"}, {"", "https://alice.example"}} {
			update := m1ProfileFields(t, pair...)
			update.Host = site.host
			update.DisplayName = pointer("Must Not Be Saved")

			account, err := patch(m1Auth(alice), update)
			require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err), "%v", pair)
			m1RequireFailure(t, err, "Reading profile fields")
			require.Equal(t, object.Account{}, account)
		}

		require.Equal(t, "Alice B.", stored().DisplayName)
	})

	t.Run("an uploaded avatar and header are saved on the User", func(t *testing.T) {
		account, err := patch(m1Auth(alice), txn.PatchAccount_UpdateCredentials{
			Host:   site.host,
			Avatar: m1Upload(t, "avatar.png", testPNG(t, 8, 8)),
			Header: m1Upload(t, "header.png", testPNG(t, 30, 10)),
		})
		require.NoError(t, err, m1ErrorText(err))
		require.NotContains(t, account.Avatar, "default-avatar")
		require.NotContains(t, account.Header, "default-header")

		user := stored()
		require.False(t, user.IconID.IsZero())
		require.False(t, user.ImageID.IsZero())
	})

	t.Run("an upload that is not an image is refused, and the rest of the update with it", func(t *testing.T) {
		before := stored()

		_, err := patch(m1Auth(alice), txn.PatchAccount_UpdateCredentials{Host: site.host, DisplayName: pointer("Must Not Be Saved"), Avatar: m1Upload(t, "a.png", []byte("not an image"))})
		m1RequireFailure(t, err, "Saving avatar")
		require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err))

		_, err = patch(m1Auth(alice), txn.PatchAccount_UpdateCredentials{Host: site.host, Header: m1Upload(t, "h.png", []byte("not an image"))})
		m1RequireFailure(t, err, "Saving header")

		after := stored()
		require.Equal(t, before.DisplayName, after.DisplayName)
		require.Equal(t, before.IconID, after.IconID)
		require.Equal(t, before.ImageID, after.ImageID)
	})

	t.Run("an overlong display name and bio are cut to the schema's lengths, without an error", func(t *testing.T) {
		long := strings.Repeat("x", 5000)

		account, err := patch(m1Auth(alice), txn.PatchAccount_UpdateCredentials{Host: site.host, DisplayName: &long, Note: &long})
		require.NoError(t, err, m1ErrorText(err))
		require.Equal(t, strings.Repeat("x", 64), account.DisplayName)
		require.Equal(t, long, stored().StatusMessage, "five thousand characters of bio fit")
	})

	t.Run("a caller who is not a User, an unknown host and a closed database are refused", func(t *testing.T) {
		for _, auth := range []model.Authorization{{}, {UserID: primitive.NewObjectID()}} {
			_, err := patch(auth, txn.PatchAccount_UpdateCredentials{Host: site.host, DisplayName: pointer("Nobody")})
			m1RequireFailure(t, err, "Unrecognized User")
		}

		_, err := patch(m1Auth(alice), txn.PatchAccount_UpdateCredentials{Host: "unknown.example"})
		m1RequireFailure(t, err, "Unrecognized Domain")

		closed := m1ClosedSite(t)
		_, err = PatchAccount_UpdateCredentials(closed.server)(m1Auth(alice), txn.PatchAccount_UpdateCredentials{Host: closed.host})
		m1RequireFailure(t, err, "Unrecognized User")
	})
}

// TestPostAccount covers registering an account through the API
func TestPostAccount(t *testing.T) {

	site := m1NewSite(t)
	session := site.session(t)

	// An OAuth client for the app that is signing the person up
	client := model.NewOAuthClient()
	client.Name = "Signup App"
	client.RedirectURIs = []string{"urn:ietf:wg:oauth:2.0:oob"}
	client.Scopes = []string{"read", "write"}
	require.NoError(t, site.factory.OAuthClient().Save(session, &client, "Seeded by a test"))

	auth := model.Authorization{ClientID: client.ClientID, Scope: "read"}
	register := PostAccount(site.server)

	request := func(username string) txn.PostAccount {
		return txn.PostAccount{Host: site.host, Username: username, Email: username + "@example.com", Password: "correct horse battery staple", Agreement: true, Locale: "en", Reason: "I like it here"}
	}

	// userNamed reports whether a User with this username exists
	userNamed := func(username string) (model.User, bool) {
		user := model.NewUser()
		err := site.factory.User().LoadByUsername(session, username, &user)
		return user, err == nil
	}

	t.Run("a domain with no registration form refuses every signup", func(t *testing.T) {
		token, err := register(auth, request("early"))
		require.True(t, derp.IsForbidden(err))
		require.Equal(t, "Signup is not allowed on this domain", derp.Message(err))
		require.Equal(t, object.Token{}, token)

		_, found := userNamed("early")
		require.False(t, found)
	})

	// Open the domain for signups
	domain := model.NewWritableDomain()
	require.NoError(t, site.factory.Domain().Load(session, &domain))
	domain.RegistrationID = "registration-simple"
	require.NoError(t, site.factory.Domain().Save(session, &domain, "Opened by a test"))
	require.True(t, site.factory.Domain().HasRegistrationForm())

	t.Run("the terms must be agreed to", func(t *testing.T) {
		refused := request("disagrees")
		refused.Agreement = false

		_, err := register(auth, refused)
		require.True(t, derp.IsForbidden(err))
		require.Equal(t, "You must agree to the terms of service", derp.Message(err))

		_, found := userNamed("disagrees")
		require.False(t, found)
	})

	t.Run("a signup creates the User and answers with a working token", func(t *testing.T) {
		token, err := register(auth, request("newcomer"))
		require.NoError(t, err, m1ErrorText(err))
		require.Equal(t, "Bearer", token.TokenType)
		require.Equal(t, "read", token.Scope)
		require.NotEmpty(t, token.AccessToken)
		require.NotEmpty(t, token.RefreshToken)

		user, found := userNamed("newcomer")
		require.True(t, found)
		require.Equal(t, "newcomer@example.com", user.EmailAddress)
		require.Equal(t, "en", user.Locale)
		require.Equal(t, "I like it here", user.SignupNote)
		require.NotEmpty(t, user.Password)
		require.NotEqual(t, "correct horse battery staple", user.Password, "the password is stored hashed")

		// The token signs the new User in
		authorization, err := Authorizer(site.server)(site.request(http.MethodGet, "/api/v1/accounts/verify_credentials", token.AccessToken))
		require.NoError(t, err, m1ErrorText(err))
		require.Equal(t, user.UserID, authorization.UserID)
	})

	t.Run("a signup with no email address is refused", func(t *testing.T) {
		missing := request("noemail")
		missing.Email = ""

		_, err := register(auth, missing)
		m1RequireFailure(t, err, "Saving user")

		_, found := userNamed("noemail")
		require.False(t, found)
	})

	t.Run("a signup from an app that is not registered saves the User and then fails", func(t *testing.T) {
		_, err := register(model.Authorization{ClientID: primitive.NewObjectID()}, request("orphan"))
		m1RequireFailure(t, err, "Creating OAuth token")

		// This looks wrong: outside a transaction, the account exists with no way for the app to use it
		_, found := userNamed("orphan")
		require.True(t, found)
	})

	t.Run("an unknown host is refused", func(t *testing.T) {
		unknown := request("elsewhere")
		unknown.Host = "unknown.example"

		_, err := register(auth, unknown)
		m1RequireFailure(t, err, "Unrecognized Domain")
	})
}

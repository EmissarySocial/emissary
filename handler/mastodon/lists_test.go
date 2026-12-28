package mastodon

import (
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/server"
	"github.com/benpate/derp"
	"github.com/benpate/toot"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// m0Following inserts a healthy Following of a remote actor for a User, filed in a Folder
func (site *m0Site) m0Following(t *testing.T, userID primitive.ObjectID, folderID primitive.ObjectID, actorURL string, label string) model.Following {

	t.Helper()

	following := model.NewFollowing()
	following.UserID = userID
	following.FolderID.Set(folderID)
	following.Label = label
	following.URL = actorURL
	following.ProfileURL = actorURL
	following.IconURL = actorURL + "/icon.png"

	// RULE: A healthy Following is never reconnected when it is saved, so no request leaves the test
	following.Status = model.FollowingStatusSuccess
	following.Method = model.FollowingMethodActivityPub

	site.insert(t, "Following", &following)
	return following
}

// TestLists runs every list handler against one site
func TestLists(t *testing.T) {

	site := m0NewSite(t)

	t.Run("CRUD", func(t *testing.T) { m0TestListsCRUD(t, site) })
	t.Run("BadRequests", func(t *testing.T) { m0TestListsBadRequests(t, site) })
	t.Run("Accounts", func(t *testing.T) { m0TestListsAccounts(t, site) })
}

// m0TestListsCRUD walks a list through create, read, rename and delete, and checks each is scoped to its owner
func m0TestListsCRUD(t *testing.T, site *m0Site) {

	_, alice := site.user(t, "crudalice")
	_, bob := site.user(t, "crudbob")

	// Alice starts with whatever folders a new User is given
	before, err := GetLists(site.server)(alice, txn.GetLists{Host: site.host})
	require.NoError(t, err)

	// Create
	created, err := PostList(site.server)(alice, txn.PostList{Host: site.host, Title: "Friends", RepliesPolicy: "none"})
	require.NoError(t, err)
	require.Equal(t, "Friends", created.Title)
	require.Equal(t, object.ListRepliesPolicyFollowed, created.RepliesPolicy, "the requested replies policy is ignored")

	listID, err := primitive.ObjectIDFromHex(created.ID)
	require.NoError(t, err)

	t.Run("the new list belongs to the token's User", func(t *testing.T) {
		folder := model.NewFolder()
		require.NoError(t, site.factory.Folder().LoadByID(site.session(t), alice.UserID, listID, &folder))
		require.Equal(t, alice.UserID, folder.UserID)
	})

	t.Run("the owner lists it", func(t *testing.T) {
		lists, err := GetLists(site.server)(alice, txn.GetLists{Host: site.host})
		require.NoError(t, err)
		require.Len(t, lists, len(before)+1)
		require.Contains(t, lists, created)
	})

	t.Run("another User does not list it", func(t *testing.T) {
		lists, err := GetLists(site.server)(bob, txn.GetLists{Host: site.host})
		require.NoError(t, err)
		require.NotContains(t, lists, created)
	})

	t.Run("an anonymous caller lists nothing", func(t *testing.T) {
		lists, err := GetLists(site.server)(model.Authorization{}, txn.GetLists{Host: site.host})
		require.NoError(t, err)
		require.Empty(t, lists)
	})

	t.Run("the owner reads it", func(t *testing.T) {
		list, err := GetList(site.server)(alice, txn.GetList{Host: site.host, ID: created.ID})
		require.NoError(t, err)
		require.Equal(t, created, list)
	})

	t.Run("another User cannot read, rename or delete it", func(t *testing.T) {
		_, err := GetList(site.server)(bob, txn.GetList{Host: site.host, ID: created.ID})
		require.True(t, derp.IsNotFound(err))

		_, err = PutList(site.server)(bob, txn.PutList{Host: site.host, ID: created.ID, Title: "Stolen"})
		require.True(t, derp.IsNotFound(err))

		_, err = DeleteList(site.server)(bob, txn.DeleteList{Host: site.host, ID: created.ID})
		require.True(t, derp.IsNotFound(err))

		list, err := GetList(site.server)(alice, txn.GetList{Host: site.host, ID: created.ID})
		require.NoError(t, err)
		require.Equal(t, "Friends", list.Title)
	})

	t.Run("the owner renames it", func(t *testing.T) {
		renamed, err := PutList(site.server)(alice, txn.PutList{Host: site.host, ID: created.ID, Title: "Close Friends"})
		require.NoError(t, err)
		require.Equal(t, object.List{ID: created.ID, Title: "Close Friends", RepliesPolicy: object.ListRepliesPolicyFollowed}, renamed)
	})

	t.Run("an empty title is refused", func(t *testing.T) {
		list, err := PostList(site.server)(alice, txn.PostList{Host: site.host})
		require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))
		require.Equal(t, object.List{}, list)

		_, err = PutList(site.server)(alice, txn.PutList{Host: site.host, ID: created.ID})
		require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err))

		kept, err := GetList(site.server)(alice, txn.GetList{Host: site.host, ID: created.ID})
		require.NoError(t, err)
		require.Equal(t, "Close Friends", kept.Title)
	})

	t.Run("the owner deletes it", func(t *testing.T) {
		_, err := DeleteList(site.server)(alice, txn.DeleteList{Host: site.host, ID: created.ID})
		require.NoError(t, err)

		_, err = GetList(site.server)(alice, txn.GetList{Host: site.host, ID: created.ID})
		require.True(t, derp.IsNotFound(err))

		_, err = DeleteList(site.server)(alice, txn.DeleteList{Host: site.host, ID: created.ID})
		require.True(t, derp.IsNotFound(err), "deleting twice is a 404")
	})
}

// m0TestListsBadRequests covers garbled IDs, unknown hosts and a failing database for every list handler
func m0TestListsBadRequests(t *testing.T, site *m0Site) {

	broken := m0BrokenSite(t)
	_, alice := site.user(t, "badalice")
	missing := primitive.NewObjectID().Hex()

	// Every handler that takes a list ID, as a function of the host and ID
	byID := map[string]func(server *server.Factory, host string, id string) error{
		"GetList": func(server *server.Factory, host string, id string) error {
			_, err := GetList(server)(alice, txn.GetList{Host: host, ID: id})
			return err
		},
		"PutList": func(server *server.Factory, host string, id string) error {
			_, err := PutList(server)(alice, txn.PutList{Host: host, ID: id, Title: "x"})
			return err
		},
		"DeleteList": func(server *server.Factory, host string, id string) error {
			_, err := DeleteList(server)(alice, txn.DeleteList{Host: host, ID: id})
			return err
		},
		"GetList_Accounts": func(server *server.Factory, host string, id string) error {
			_, _, err := GetList_Accounts(server)(alice, txn.GetList_Accounts{Host: host, ID: id})
			return err
		},
	}

	for name, call := range byID {
		t.Run(name, func(t *testing.T) {

			for _, id := range []string{"", "not-hex", "zzzzzzzzzzzzzzzzzzzzzzzz", missing + "00", "https://other.test/list", "\x00"} {
				err := call(site.server, site.host, id)
				require.Error(t, err, "%q", id)
				require.True(t, derp.IsNotFound(err), "a garbled ID %q names no list", id)
			}

			// The ID is checked before the host
			require.True(t, derp.IsNotFound(call(site.server, m0UnknownHost, "not-hex")))
			m0RequireMisdirected(t, call(site.server, m0UnknownHost, missing))
			require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(call(broken.server, broken.host, missing)))
		})
	}

	t.Run("a list that does not exist", func(t *testing.T) {
		require.True(t, derp.IsNotFound(byID["GetList"](site.server, site.host, missing)))
		require.True(t, derp.IsNotFound(byID["PutList"](site.server, site.host, missing)))
		require.True(t, derp.IsNotFound(byID["DeleteList"](site.server, site.host, missing)))

		// A missing list has no accounts, which is not an error
		accounts, pageInfo, err := GetList_Accounts(site.server)(alice, txn.GetList_Accounts{Host: site.host, ID: missing})
		require.NoError(t, err)
		require.Empty(t, accounts)
		require.Equal(t, toot.PageInfo{}, pageInfo)
	})

	t.Run("GetLists", func(t *testing.T) {
		lists, err := GetLists(site.server)(alice, txn.GetLists{Host: m0UnknownHost})
		m0RequireMisdirected(t, err)
		require.Nil(t, lists)

		_, err = GetLists(broken.server)(alice, txn.GetLists{Host: broken.host})
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
	})

	t.Run("PostList", func(t *testing.T) {
		_, err := PostList(site.server)(alice, txn.PostList{Host: m0UnknownHost, Title: "x"})
		m0RequireMisdirected(t, err)

		_, err = PostList(broken.server)(alice, txn.PostList{Host: broken.host, Title: "x"})
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
	})

	t.Run("an anonymous caller creates a list that nobody owns", func(t *testing.T) {

		// This looks wrong: the handler trusts toot-echo to refuse a missing token, and saves for the zero User
		list, err := PostList(site.server)(model.Authorization{}, txn.PostList{Host: site.host, Title: "Orphan"})
		require.NoError(t, err)
		require.Equal(t, "Orphan", list.Title)

		orphans, err := GetLists(site.server)(model.Authorization{}, txn.GetLists{Host: site.host})
		require.NoError(t, err)
		require.Contains(t, orphans, list)
	})

	t.Run("PostList_Accounts and DeleteList_Accounts", func(t *testing.T) {
		_, err := PostList_Accounts(site.server)(alice, txn.PostList_Accounts{Host: m0UnknownHost, ID: missing})
		m0RequireMisdirected(t, err)

		_, err = DeleteList_Accounts(site.server)(alice, txn.DeleteList_Accounts{Host: m0UnknownHost, ID: missing})
		m0RequireMisdirected(t, err)

		_, err = PostList_Accounts(site.server)(alice, txn.PostList_Accounts{Host: site.host, ID: "not-hex", AccountIDs: []string{"x"}})
		require.True(t, derp.IsNotFound(err))

		_, err = DeleteList_Accounts(site.server)(alice, txn.DeleteList_Accounts{Host: site.host, ID: "not-hex", AccountIDs: []string{"x"}})
		require.True(t, derp.IsNotFound(err))

		// With no accounts to move, a list that does not exist is never looked for
		_, err = PostList_Accounts(site.server)(alice, txn.PostList_Accounts{Host: site.host, ID: missing})
		require.NoError(t, err)

		// A broken database skips every account, since none can be found
		_, err = PostList_Accounts(broken.server)(alice, txn.PostList_Accounts{Host: broken.host, ID: missing, AccountIDs: []string{"https://other.test/users/x"}})
		require.NoError(t, err)
	})

	t.Run("GetAccount_Lists", func(t *testing.T) {
		lists, err := GetAccount_Lists(site.server)(alice, txn.GetAccount_Lists{Host: m0UnknownHost, ID: missing})
		m0RequireMisdirected(t, err)
		require.Equal(t, []object.List{}, lists)

		lists, err = GetAccount_Lists(broken.server)(alice, txn.GetAccount_Lists{Host: broken.host, ID: "https://other.test/users/x"})
		require.NoError(t, err)
		require.Equal(t, []object.List{}, lists)
	})
}

// m0TestListsAccounts moves followed accounts in and out of lists
func m0TestListsAccounts(t *testing.T, site *m0Site) {

	_, alice := site.user(t, "accountsalice")
	carol, bob := site.user(t, "accountsbob")

	const ada = "https://other.test/users/ada"
	const grace = "https://other.test/users/grace"

	// Alice has two lists, and follows two people from the first
	first, err := PostList(site.server)(alice, txn.PostList{Host: site.host, Title: "First"})
	require.NoError(t, err)
	second, err := PostList(site.server)(alice, txn.PostList{Host: site.host, Title: "Second"})
	require.NoError(t, err)

	firstID, _ := primitive.ObjectIDFromHex(first.ID)

	followingAda := site.m0Following(t, alice.UserID, firstID, ada, "Ada")
	time.Sleep(5 * time.Millisecond) // The page is sorted by create date, so no two may match
	followingGrace := site.m0Following(t, alice.UserID, firstID, grace, "Grace")

	// accountsIn returns the URLs of the accounts in one of Alice's lists
	accountsIn := func(t *testing.T, auth model.Authorization, listID string) []string {
		t.Helper()
		accounts, _, err := GetList_Accounts(site.server)(auth, txn.GetList_Accounts{Host: site.host, ID: listID})
		require.NoError(t, err)
		urls := make([]string, len(accounts))
		for index, account := range accounts {
			urls[index] = account.URL
		}
		return urls
	}

	t.Run("a list's accounts, newest first", func(t *testing.T) {
		accounts, pageInfo, err := GetList_Accounts(site.server)(alice, txn.GetList_Accounts{Host: site.host, ID: first.ID})
		require.NoError(t, err)
		require.Len(t, accounts, 2)

		require.Equal(t, model.EncodeRemoteAccountID(grace), accounts[0].ID)
		require.Equal(t, grace, accounts[0].URL)
		require.Equal(t, grace+"/icon.png", accounts[0].Avatar)
		require.Equal(t, "Grace", accounts[0].DisplayName)
		require.Equal(t, "grace", accounts[0].Username)
		require.Equal(t, "grace@other.test", accounts[0].Acct)
		require.Equal(t, model.MastodonDate(time.UnixMilli(followingGrace.CreateDate)), accounts[0].CreatedAt)
		require.Equal(t, site.factory.Host()+"/.themes/global/resources/emissary/default-header.png", accounts[0].Header)
		require.Equal(t, model.EncodeRemoteAccountID(ada), accounts[1].ID)

		// The cursors are create dates
		require.Equal(t, strconv.FormatInt(followingGrace.CreateDate, 10), pageInfo.MinID)
		require.Equal(t, strconv.FormatInt(followingAda.CreateDate, 10), pageInfo.MaxID)
	})

	t.Run("another User sees no accounts in it", func(t *testing.T) {
		require.Empty(t, accountsIn(t, bob, first.ID))
	})

	t.Run("the lists that contain an account", func(t *testing.T) {
		lists, err := GetAccount_Lists(site.server)(alice, txn.GetAccount_Lists{Host: site.host, ID: model.EncodeRemoteAccountID(ada)})
		require.NoError(t, err)
		require.Equal(t, []object.List{first}, lists)

		lists, err = GetAccount_Lists(site.server)(alice, txn.GetAccount_Lists{Host: site.host, ID: ada})
		require.NoError(t, err)
		require.Equal(t, []object.List{first}, lists, "a bare actor URL names the account too")
	})

	t.Run("an account that is not followed, or not known, is in no lists", func(t *testing.T) {
		for _, id := range []string{"", "garbage", carol.UserID.Hex(), "https://other.test/users/stranger", followingAda.FollowingID.Hex()} {
			lists, err := GetAccount_Lists(site.server)(alice, txn.GetAccount_Lists{Host: site.host, ID: id})
			require.NoError(t, err, "%q", id)
			require.Equal(t, []object.List{}, lists, "%q", id)
		}

		// Bob does not follow Ada, so Alice's lists never show
		lists, err := GetAccount_Lists(site.server)(bob, txn.GetAccount_Lists{Host: site.host, ID: ada})
		require.NoError(t, err)
		require.Equal(t, []object.List{}, lists)
	})

	t.Run("a followed account filed in no folder, or in one that is gone, is in no lists", func(t *testing.T) {
		site.m0Following(t, alice.UserID, primitive.NilObjectID, "https://other.test/users/unfiled", "Unfiled")
		site.m0Following(t, alice.UserID, primitive.NewObjectID(), "https://other.test/users/misfiled", "Misfiled")

		for _, id := range []string{"https://other.test/users/unfiled", "https://other.test/users/misfiled"} {
			lists, err := GetAccount_Lists(site.server)(alice, txn.GetAccount_Lists{Host: site.host, ID: id})
			require.NoError(t, err, id)
			require.Equal(t, []object.List{}, lists, id)
		}
	})

	t.Run("adding an account moves its Following into the list", func(t *testing.T) {
		_, err := PostList_Accounts(site.server)(alice, txn.PostList_Accounts{
			Host:       site.host,
			ID:         second.ID,
			AccountIDs: []string{model.EncodeRemoteAccountID(ada), "garbage", "", "https://other.test/users/stranger"},
		})
		require.NoError(t, err, "accounts that are unknown or not followed are skipped")

		require.Equal(t, []string{grace}, accountsIn(t, alice, first.ID))
		require.Equal(t, []string{ada}, accountsIn(t, alice, second.ID))
	})

	t.Run("another User cannot move it", func(t *testing.T) {
		_, err := PostList_Accounts(site.server)(bob, txn.PostList_Accounts{Host: site.host, ID: first.ID, AccountIDs: []string{ada}})
		require.NoError(t, err)
		require.Equal(t, []string{ada}, accountsIn(t, alice, second.ID))
	})

	t.Run("adding to a list that is not the caller's fails on the first followed account", func(t *testing.T) {
		_, err := PostList_Accounts(site.server)(alice, txn.PostList_Accounts{Host: site.host, ID: primitive.NewObjectID().Hex(), AccountIDs: []string{"garbage", ada, grace}})
		require.Equal(t, http.StatusBadRequest, derp.ErrorCode(err))
		require.Equal(t, "Saving following", derp.Message(err))
		require.Equal(t, []string{ada}, accountsIn(t, alice, second.ID))
		require.Equal(t, []string{grace}, accountsIn(t, alice, first.ID))
	})

	t.Run("removing an account files it back in the default folder", func(t *testing.T) {
		_, err := DeleteList_Accounts(site.server)(alice, txn.DeleteList_Accounts{Host: site.host, ID: second.ID, AccountIDs: []string{ada}})
		require.NoError(t, err)
		require.Empty(t, accountsIn(t, alice, second.ID))

		// An account that sits in a different list stays where it is
		_, err = DeleteList_Accounts(site.server)(alice, txn.DeleteList_Accounts{Host: site.host, ID: second.ID, AccountIDs: []string{grace}})
		require.NoError(t, err)
		require.Equal(t, []string{grace}, accountsIn(t, alice, first.ID))

		_, err = DeleteList_Accounts(site.server)(alice, txn.DeleteList_Accounts{Host: site.host, ID: first.ID, AccountIDs: []string{grace}})
		require.NoError(t, err)
		require.Empty(t, accountsIn(t, alice, first.ID))

		// The default folder is itself a list, so the account is still in one
		lists, err := GetAccount_Lists(site.server)(alice, txn.GetAccount_Lists{Host: site.host, ID: ada})
		require.NoError(t, err)
		require.Len(t, lists, 1)
		require.NotContains(t, []string{first.ID, second.ID}, lists[0].ID)
	})
}

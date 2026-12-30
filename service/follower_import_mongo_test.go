package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// These tests move Followers between two Users in a real MongoDB. They skip when none is reachable.

// moveFollower exports a stored Follower, and imports it for the given User
func moveFollower(t *testing.T, test importOwnerTest, service *Follower, source model.Follower) model.ImportItem {

	t.Helper()

	require.NoError(t, test.session.Collection("Follower").Save(&source, "test"))

	document, err := service.ExportDocument(test.session, source.ParentID, source.FollowerID)
	require.NoError(t, err)

	importItem := model.NewImportItem()
	importItem.UserID = test.user.UserID
	require.NoError(t, service.Import(test.session, nil, &importItem, &test.user, []byte(document)))
	return importItem
}

// followersOf returns every Follower of the importing User
func followersOf(t *testing.T, test importOwnerTest, service *Follower) []model.Follower {

	t.Helper()

	followers, err := service.QueryByParent(test.session, model.FollowerTypeUser, test.user.UserID)
	require.NoError(t, err)
	return followers
}

// newRemoteFollower returns a Follower that belongs to a User on another server
func newRemoteFollower(method string, address string) model.Follower {

	follower := model.NewFollower()
	follower.ParentType = model.FollowerTypeUser
	follower.ParentID = primitive.NewObjectID()
	follower.StateID = model.FollowerStateActive
	follower.Method = method
	follower.Actor.ProfileURL = address
	follower.Actor.Name = "Alice"
	return follower
}

// TestFollowerImport_RoundTrip confirms that a Follower can be exported and imported, and that they are
// neither counted nor sent anything until they follow the new account
func TestFollowerImport_RoundTrip(t *testing.T) {

	test := newImportOwnerTest(t)
	service := test.cases["Follower"].importer.(*Follower)

	source := newRemoteFollower(model.FollowerMethodActivityPub, "https://remote.example/@alice")
	importItem := moveFollower(t, test, service, source)
	require.Equal(t, source.FollowerID, importItem.RemoteID)

	followers := followersOf(t, test, service)
	require.Len(t, followers, 1)
	require.Equal(t, importItem.LocalID, followers[0].FollowerID)
	require.Equal(t, model.FollowerStateImportPending, followers[0].StateID)
	require.Equal(t, "Alice", followers[0].Actor.Name)

	for range service.RangeFollowers(test.session, model.FollowerTypeUser, test.user.UserID) {
		require.Fail(t, "an imported Follower receives nothing")
	}

	user := model.NewUser()
	require.NoError(t, test.session.Collection("User").Load(exp.Equal("_id", test.user.UserID), &user))
	require.Zero(t, user.FollowerCount)

	// Undo removes them
	require.NoError(t, service.UndoImport(test.session, &importItem))
	require.Empty(t, followersOf(t, test, service))
}

// TestFollowerImport_DropsSecret confirms that an imported email Follower cannot be confirmed with the
// secret in the document, which would subscribe an address without its owner's consent
func TestFollowerImport_DropsSecret(t *testing.T) {

	test := newImportOwnerTest(t)
	service := test.cases["Follower"].importer.(*Follower)

	source := newRemoteFollower(model.FollowerMethodEmail, "victim@remote.example")
	source.Actor.EmailAddress = "victim@remote.example"
	source.Data.SetString(model.FollowerDataSecret, "KNOWN-SECRET")
	importItem := moveFollower(t, test, service, source)

	loaded := model.NewFollower()
	require.Error(t, service.LoadBySecret(test.session, importItem.LocalID, "KNOWN-SECRET", &loaded))

	followers := followersOf(t, test, service)
	require.Len(t, followers, 1)
	require.Empty(t, followers[0].Data)
}

// TestFollowerImport_AlreadyFollowing confirms that someone who already follows the new account keeps
// their one active record, which undoing the import does not remove
func TestFollowerImport_AlreadyFollowing(t *testing.T) {

	check := func(name string, method string, stored string, imported string) {
		t.Run(name, func(t *testing.T) {

			test := newImportOwnerTest(t)
			service := test.cases["Follower"].importer.(*Follower)

			existing := newRemoteFollower(method, stored)
			existing.ParentID = test.user.UserID
			require.NoError(t, test.session.Collection("Follower").Save(&existing, "test"))

			importItem := moveFollower(t, test, service, newRemoteFollower(method, imported))
			require.Len(t, followersOf(t, test, service), 1, "the import adds no second record")
			require.NoError(t, service.UndoImport(test.session, &importItem))

			followers := followersOf(t, test, service)
			require.Len(t, followers, 1)
			require.Equal(t, existing.FollowerID, followers[0].FollowerID)
			require.Equal(t, model.FollowerStateActive, followers[0].StateID)
		})
	}

	check("ActivityPub", model.FollowerMethodActivityPub, "https://remote.example/@alice", "https://remote.example/@alice")
	check("email in another case", model.FollowerMethodEmail, "alice@remote.example", "Alice@Remote.example")
}

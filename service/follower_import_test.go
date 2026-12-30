package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

/******************************************
 * Follower UndoImport
 *
 * UndoImport is the only caller of
 * HardDeleteByID, so it is where a wrong
 * ownership field is actually felt: a rollback
 * that deletes nothing leaves IMPORT-PENDING
 * Followers behind and still reports success.
 ******************************************/

// TestFollowerUndoImport_RemovesTheImportedRecord walks the live rollback path end to end
func TestFollowerUndoImport_RemovesTheImportedRecord(t *testing.T) {

	userID := primitive.NewObjectID()

	follower := model.NewFollower()
	follower.ParentType = model.FollowerTypeUser
	follower.ParentID = userID
	follower.StateID = model.FollowerStateImportPending

	service, session := newFollowerService(follower)

	importItem := model.NewImportItem()
	importItem.UserID = userID
	importItem.LocalID = follower.FollowerID

	require.Nil(t, service.UndoImport(session, &importItem))
	require.Empty(t, session.collection.records)
}

// TestFollowerUndoImport_IsScopedToTheOwner confirms a rollback cannot reach a Follower that
// belongs to a different User
func TestFollowerUndoImport_IsScopedToTheOwner(t *testing.T) {

	follower := model.NewFollower()
	follower.ParentType = model.FollowerTypeUser
	follower.ParentID = primitive.NewObjectID()

	service, session := newFollowerService(follower)

	importItem := model.NewImportItem()
	importItem.UserID = primitive.NewObjectID()
	importItem.LocalID = follower.FollowerID

	require.Nil(t, service.UndoImport(session, &importItem))
	require.Len(t, session.collection.records, 1)
}

// TestFollowerUndoImport_ReportsDatabaseFailure confirms a failed rollback surfaces an error,
// so the import machinery is not told the record is gone when it is still there
func TestFollowerUndoImport_ReportsDatabaseFailure(t *testing.T) {

	userID := primitive.NewObjectID()

	follower := model.NewFollower()
	follower.ParentType = model.FollowerTypeUser
	follower.ParentID = userID

	service, session := newFollowerService(follower)
	session.collection.hardDeleteError = derp.Internal("test", "database is on fire")

	importItem := model.NewImportItem()
	importItem.UserID = userID
	importItem.LocalID = follower.FollowerID

	require.NotNil(t, service.UndoImport(session, &importItem))
	require.Len(t, session.collection.records, 1)
}

// TestFollowerImport_ParseErrorNamesNoSubscriber verifies that a document that cannot be parsed
// is named by its ImportItem, and is not carried by the error
func TestFollowerImport_ParseErrorNamesNoSubscriber(t *testing.T) {

	service, session := newFollowerService()
	importItem := model.NewImportItem()
	user := model.NewUser()

	// A Follower exported by another server, cut off before it ends
	document := []byte(`{"actor":{"emailAddress":"carol@remote.example","name":"Carol Subscriber"},"data":{"secret":"unsubscribe-unsubscribe"`)

	err := service.Import(session, nil, &importItem, &user, document)
	require.Error(t, err)
	require.Empty(t, session.collection.saved, "nothing is saved")

	for _, secret := range []string{"carol@remote.example", "Carol Subscriber", "unsubscribe-unsubscribe"} {
		secretcheck.RequireAbsent(t, err, secret)
	}

	forms, findErr := secretcheck.Find(err, importItem.ImportItemID.Hex())
	require.NoError(t, findErr)
	require.NotEmpty(t, forms, "the error names the ImportItem")
}

// TestSetImportedParent confirms that an imported Follower follows the importing User, whatever
// parent its document names
func TestSetImportedParent(t *testing.T) {

	user := model.NewUser()

	check := func(name string, parentType string, parentID primitive.ObjectID) {
		t.Run(name, func(t *testing.T) {

			follower := model.NewFollower()
			follower.ParentType = parentType
			follower.ParentID = parentID

			setImportedParent(&follower, &user)
			require.Equal(t, model.FollowerTypeUser, follower.ParentType)
			require.Equal(t, user.UserID, follower.ParentID)
		})
	}

	check("no parent", "", primitive.NilObjectID)
	check("another User", model.FollowerTypeUser, primitive.NewObjectID())
	check("a Stream", model.FollowerTypeStream, primitive.NewObjectID())
	check("the domain", model.FollowerTypeSearchDomain, primitive.NilObjectID)
}

package service

import (
	"encoding/json"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// collectionImportTest is a pair of Collection services that import into one User's profile
type collectionImportTest struct {
	collectionItemFixture
	importID     primitive.ObjectID
	user         model.User
	remoteUserID primitive.ObjectID
}

// newCollectionImportTest returns Collection services with one Import in progress, whose User is already mapped
func newCollectionImportTest(t *testing.T) collectionImportTest {

	t.Helper()
	captureReports(t)

	fixture := newCollectionItemFixture(t)
	fixture.collections.importItemService = &ImportItem{}
	fixture.items.importItemService = &ImportItem{}

	result := collectionImportTest{
		collectionItemFixture: fixture,
		importID:              primitive.NewObjectID(),
		user:                  model.NewUser(),
		remoteUserID:          primitive.NewObjectID(),
	}

	result.finish(t, importItemTypeUser, result.remoteUserID, result.user.UserID)
	return result
}

// finish records that this Import has brought a remote record to its local ID
func (test collectionImportTest) finish(t *testing.T, itemType string, remoteID primitive.ObjectID, localID primitive.ObjectID) {

	t.Helper()

	item := test.item()
	item.Type = itemType
	item.RemoteID = remoteID
	item.LocalID = localID
	item.StateID = model.ImportItemStateDone
	require.NoError(t, test.session.Collection("ImportItem").Save(&item, "test"))
}

// item returns the unfinished ImportItem that this Import is working on
func (test collectionImportTest) item() model.ImportItem {
	result := model.NewImportItem()
	result.ImportID = test.importID
	result.UserID = test.user.UserID
	result.StateID = model.ImportItemStateNew
	return result
}

// importCollection imports a Collection, records that it arrived, and returns the local copy
func (test collectionImportTest) importCollection(t *testing.T, remote model.Collection) (model.Collection, error) {

	t.Helper()

	document, err := json.Marshal(remote)
	require.NoError(t, err)

	item := test.item()
	result := model.NewCollection()

	if err := test.collections.Import(test.session, nil, &item, &test.user, document); err != nil {
		return result, err
	}

	require.Equal(t, remote.CollectionID, item.RemoteID)
	test.finish(t, "emissary:collection", item.RemoteID, item.LocalID)
	require.NoError(t, test.collections.LoadByID(test.session, test.user.UserID, item.LocalID, &result))
	return result, nil
}

// importItem imports a CollectionItem, and returns the local copy
func (test collectionImportTest) importItem(t *testing.T, remote model.CollectionItem) (model.CollectionItem, error) {

	t.Helper()

	document, err := json.Marshal(remote)
	require.NoError(t, err)

	item := test.item()
	result := model.NewCollectionItem()

	if err := test.items.Import(test.session, nil, &item, &test.user, document); err != nil {
		return result, err
	}

	require.NoError(t, test.items.LoadByUserID(test.session, test.user.UserID, item.LocalID, &result))
	return result, nil
}

// remoteCollection returns a Collection as the source server exports it
func (test collectionImportTest) remoteCollection(parentID primitive.ObjectID, parentType string, collectionType string) model.Collection {
	result := model.NewCollection()
	result.UserID = test.remoteUserID
	result.ParentID = parentID
	result.ParentType = parentType
	result.CollectionType = collectionType
	return result
}

// remoteItemOf returns an item of a Collection as the source server exports it
func remoteItemOf(collection model.Collection, uri string) model.CollectionItem {
	result := model.NewCollectionItem()
	result.UserID = collection.UserID
	result.CollectionID = collection.CollectionID
	result.ParentID = collection.ParentID
	result.CollectionType = collection.CollectionType
	result.URI = uri
	return result
}

// TestCollection_Import_OrdinaryMove confirms that each kind of Collection arrives beneath its own parent, where readers find its items
func TestCollection_Import_OrdinaryMove(t *testing.T) {

	test := newCollectionImportTest(t)
	remoteStreamID := primitive.NewObjectID()
	localStreamID := primitive.NewObjectID()
	test.finish(t, importItemTypeStream, remoteStreamID, localStreamID)

	check := func(name string, remoteParentID primitive.ObjectID, parentType string, collectionType string, localParentID primitive.ObjectID) {
		t.Run(name, func(t *testing.T) {

			remote := test.remoteCollection(remoteParentID, parentType, collectionType)
			collection, err := test.importCollection(t, remote)
			require.NoError(t, err)
			require.Equal(t, test.user.UserID, collection.UserID)
			require.Equal(t, localParentID, collection.ParentID)
			require.Equal(t, parentType, collection.ParentType)
			require.Equal(t, collectionType, collection.CollectionType)

			item, err := test.importItem(t, remoteItemOf(remote, "https://elsewhere.example/1"))
			require.NoError(t, err)
			require.Equal(t, test.user.UserID, item.UserID)
			require.Equal(t, collection.CollectionID, item.CollectionID)
			require.Equal(t, localParentID, item.ParentID)
			require.Equal(t, collectionType, item.CollectionType)

			count, err := test.collections.CountItems(test.session, &collection)
			require.NoError(t, err)
			require.Equal(t, int64(1), count)
		})
	}

	check("a Stream's replies", remoteStreamID, model.CollectionParentTypeStream, model.CollectionTypeReplies, localStreamID)
	check("a Stream's quotes", remoteStreamID, model.CollectionParentTypeStream, model.CollectionTypeQuotes, localStreamID)
	check("a User's collection", test.remoteUserID, model.CollectionParentTypeUser, model.CollectionTypeCustom, test.user.UserID)
	check("a conversation, which has no parent", primitive.NilObjectID, "", model.CollectionTypeCustom, primitive.NilObjectID)
}

// TestCollection_Import_RefusesForeignParent confirms that no Collection is attached to another User's Stream
func TestCollection_Import_RefusesForeignParent(t *testing.T) {

	test := newCollectionImportTest(t)
	victimID := primitive.NewObjectID()

	refused := func(name string, parentID primitive.ObjectID) {
		t.Run(name, func(t *testing.T) {
			_, err := test.importCollection(t, test.remoteCollection(parentID, model.CollectionParentTypeStream, model.CollectionTypeQuotes))
			require.Error(t, err)
		})
	}

	refused("another User's Stream", victimID)

	// Another User imported this Stream
	stranger := test
	stranger.user = model.NewUser()
	strangerID := primitive.NewObjectID()
	stranger.finish(t, importItemTypeStream, strangerID, victimID)
	refused("a Stream that another User imported", strangerID)

	// This User brought it in a different Import
	other := test
	other.importID = primitive.NewObjectID()
	otherID := primitive.NewObjectID()
	other.finish(t, importItemTypeStream, otherID, victimID)
	refused("a Stream from another Import", otherID)

	folderID := primitive.NewObjectID()
	test.finish(t, "emissary:folder", folderID, victimID)
	refused("a folder", folderID)

	count, err := test.session.Collection("Collection").Count(exp.All())
	require.NoError(t, err)
	require.Zero(t, count)
}

// TestCollection_Import_IgnoresParentType confirms that a Collection's parent type comes from the record that was imported
func TestCollection_Import_IgnoresParentType(t *testing.T) {

	test := newCollectionImportTest(t)

	collection, err := test.importCollection(t, test.remoteCollection(test.remoteUserID, model.CollectionParentTypeStream, model.CollectionTypeCustom))
	require.NoError(t, err)
	require.Equal(t, model.CollectionParentTypeUser, collection.ParentType)
}

// TestCollectionItem_Import_RefusesForeignParent confirms that no reply, like, or quote is planted on another User's Stream
func TestCollectionItem_Import_RefusesForeignParent(t *testing.T) {

	test := newCollectionImportTest(t)
	victimID := primitive.NewObjectID()

	remoteStreamID := primitive.NewObjectID()
	test.finish(t, importItemTypeStream, remoteStreamID, primitive.NewObjectID())

	remote := test.remoteCollection(remoteStreamID, model.CollectionParentTypeStream, model.CollectionTypeReplies)
	collection, err := test.importCollection(t, remote)
	require.NoError(t, err)

	refused := func(name string, edit func(*model.CollectionItem)) {
		t.Run(name, func(t *testing.T) {
			item := remoteItemOf(remote, "https://attacker.example/"+primitive.NewObjectID().Hex())
			edit(&item)
			_, err := test.importItem(t, item)
			require.Error(t, err)
		})
	}

	refused("another User's Stream", func(item *model.CollectionItem) { item.ParentID = victimID })
	refused("a different parent from the same Import", func(item *model.CollectionItem) { item.ParentID = test.remoteUserID })
	refused("another User's Collection", func(item *model.CollectionItem) { item.CollectionID = primitive.NewObjectID() })
	refused("no Collection", func(item *model.CollectionItem) { item.CollectionID = primitive.NilObjectID })
	refused("a Collection that is a Stream", func(item *model.CollectionItem) { item.CollectionID = remoteStreamID })

	planted, err := test.items.Count(test.session, exp.Equal("parentId", victimID))
	require.NoError(t, err)
	require.Zero(t, planted)

	// An item takes its Collection's parent and type, whatever the document says
	item := remoteItemOf(remote, "https://attacker.example/quote")
	item.ParentID = primitive.NilObjectID
	item.CollectionType = model.CollectionTypeQuotes

	stored, err := test.importItem(t, item)
	require.NoError(t, err)
	require.Equal(t, collection.ParentID, stored.ParentID)
	require.Equal(t, model.CollectionTypeReplies, stored.CollectionType)
}

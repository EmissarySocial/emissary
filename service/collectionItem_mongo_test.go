package service

import (
	"encoding/json"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/sliceof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// These tests run against the local replica set, because what they pin is which stored
// fields a real MongoDB query matches (BUG-006101).

// collectionItemFixture is a Collection and CollectionItem service pair wired to a real database
type collectionItemFixture struct {
	collections *Collection
	items       *CollectionItem
	session     data.Session
}

// newCollectionItemFixture wires the two services to each other on a throwaway database
func newCollectionItemFixture(t *testing.T) collectionItemFixture {

	t.Helper()

	_, session := newReplicaSetSession(t)

	collections := NewCollection()
	items := NewCollectionItem()
	collections.collectionItemService = &items
	items.collectionService = &collections

	return collectionItemFixture{
		collections: &collections,
		items:       &items,
		session:     session,
	}
}

// newContext saves a thread's Context the way Stream.CalcContext does, and adds the provided URIs in order
func (fixture collectionItemFixture) newContext(t *testing.T, userID primitive.ObjectID, uris ...string) model.Collection {

	t.Helper()

	collection := model.NewCollection()
	collection.UserID = userID
	collection.ParentID = primitive.NewObjectID()
	collection.ParentType = model.CollectionParentTypeStream
	collection.CollectionType = model.CollectionTypeContext
	collection.Read = sliceof.String{vocab.NamespacePublic}
	collection.Write = sliceof.String{vocab.NamespacePublic}

	require.NoError(t, fixture.collections.Save(fixture.session, &collection, "test"))

	for _, uri := range uris {
		require.NoError(t, fixture.collections.AddItem(fixture.session, &collection, uri, ""))
	}

	return collection
}

// servedURIs reads one page of the collection the way collection.Serve does
func (fixture collectionItemFixture) servedURIs(t *testing.T, collection *model.Collection, startAfter string) []string {

	t.Helper()

	iterator, err := fixture.items.CollectionIterator(fixture.session, collection, exp.All())(startAfter)
	require.NoError(t, err)

	result := make([]string, 0)
	for item := range iterator {
		result = append(result, item.GetString(vocab.PropertyID))
	}

	return result
}

// A Context is served with every item, although its items carry the Stream's ID and not the owner's.
func TestCollectionItem_ServesContextItems(t *testing.T) {

	fixture := newCollectionItemFixture(t)
	userID := primitive.NewObjectID()
	collection := fixture.newContext(t, userID, "https://example.test/root", "https://example.test/local-reply", "https://remote.test/reply")

	count, err := fixture.items.CollectionCount(fixture.session, &collection, exp.All())()
	require.NoError(t, err)
	require.Equal(t, int64(3), count)

	require.Equal(t,
		[]string{"https://remote.test/reply", "https://example.test/local-reply", "https://example.test/root"},
		fixture.servedURIs(t, &collection, ""),
		"items are served newest first",
	)

	// The stored totalItems agrees with the served count
	stored := model.NewCollection()
	require.NoError(t, fixture.collections.LoadByID(fixture.session, userID, collection.CollectionID, &stored))
	require.Equal(t, 3, stored.TotalItems)
}

// A Collection serves only its own items, even when another Collection shares its parent.
func TestCollectionItem_ServesOnlyItsOwnCollection(t *testing.T) {

	fixture := newCollectionItemFixture(t)
	userID := primitive.NewObjectID()
	first := fixture.newContext(t, userID, "https://example.test/first")
	second := fixture.newContext(t, userID, "https://example.test/second-a", "https://example.test/second-b")

	require.Equal(t, []string{"https://example.test/first"}, fixture.servedURIs(t, &first, ""))
	require.Equal(t, []string{"https://example.test/second-b", "https://example.test/second-a"}, fixture.servedURIs(t, &second, ""))
}

// Each page starts from the caller's criteria, so an earlier page's cursor does not narrow a later one.
func TestCollectionItem_IteratorPagesIndependently(t *testing.T) {

	fixture := newCollectionItemFixture(t)
	collection := fixture.newContext(t, primitive.NewObjectID(), "https://example.test/1", "https://example.test/2", "https://example.test/3")

	page := fixture.items.CollectionIterator(fixture.session, &collection, exp.All())

	read := func(startAfter string) []string {
		iterator, err := page(startAfter)
		require.NoError(t, err)
		result := make([]string, 0)
		for item := range iterator {
			result = append(result, item.GetString(vocab.PropertyID))
		}
		return result
	}

	require.Equal(t, []string{"https://example.test/1"}, read("https://example.test/2"))
	require.Equal(t, []string{"https://example.test/2", "https://example.test/1"}, read("https://example.test/3"))
	require.Equal(t, []string{"https://example.test/3", "https://example.test/2", "https://example.test/1"}, read(""))

	// An unknown cursor is ignored, and serves from the start
	require.Equal(t, []string{"https://example.test/3", "https://example.test/2", "https://example.test/1"}, read("https://example.test/missing"))
}

// An empty Collection serves no items and counts zero.
func TestCollectionItem_ServesEmptyCollection(t *testing.T) {

	fixture := newCollectionItemFixture(t)
	collection := fixture.newContext(t, primitive.NewObjectID())

	count, err := fixture.items.CollectionCount(fixture.session, &collection, exp.All())()
	require.NoError(t, err)
	require.Zero(t, count)
	require.Empty(t, fixture.servedURIs(t, &collection, ""))
}

// Deleting a Collection deletes its items, and leaves another Collection's items alone.
func TestCollectionItem_DeleteByCollection(t *testing.T) {

	fixture := newCollectionItemFixture(t)
	userID := primitive.NewObjectID()
	doomed := fixture.newContext(t, userID, "https://example.test/a", "https://example.test/b")
	kept := fixture.newContext(t, userID, "https://example.test/c")

	require.NoError(t, fixture.collections.Delete(fixture.session, &doomed, "test"))

	remaining, err := fixture.items.Count(fixture.session, exp.Equal("collectionId", doomed.CollectionID))
	require.NoError(t, err)
	require.Zero(t, remaining)

	require.Equal(t, []string{"https://example.test/c"}, fixture.servedURIs(t, &kept, ""))
}

// The data export loads an item by the User who owns it, and refuses anyone else.
func TestCollectionItem_ExportDocument(t *testing.T) {

	fixture := newCollectionItemFixture(t)
	userID := primitive.NewObjectID()
	collection := fixture.newContext(t, userID, "https://example.test/exported")

	ids, err := fixture.items.ExportCollection(fixture.session, userID)
	require.NoError(t, err)
	require.Len(t, ids, 1)

	document, err := fixture.items.ExportDocument(fixture.session, userID, ids[0].ID)
	require.NoError(t, err)

	exported := model.NewCollectionItem()
	require.NoError(t, json.Unmarshal([]byte(document), &exported))
	require.Equal(t, "https://example.test/exported", exported.URI)
	require.Equal(t, collection.CollectionID, exported.CollectionID)
	require.Equal(t, collection.ParentID, exported.ParentID)

	// Another User cannot export it
	_, err = fixture.items.ExportDocument(fixture.session, primitive.NewObjectID(), ids[0].ID)
	require.True(t, derp.IsNotFound(err), "another User's export is not found: %v", err)
}

package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// These tests run Import.doUndo against a real MongoDB, because it reads and deletes ImportItems.

// stubImportable records each record it is asked to remove, and fails for the one named in failOn
type stubImportable struct {
	removed *[]primitive.ObjectID
	failOn  primitive.ObjectID
}

// Import is never called by doUndo. Implements the Importable interface.
func (stub stubImportable) Import(data.Session, *model.Import, *model.ImportItem, *model.User, []byte) error {
	return derp.Internal("stubImportable.Import", "Not expected")
}

// UndoImport records the LocalID it removes, and fails for failOn. Implements the Importable interface.
func (stub stubImportable) UndoImport(_ data.Session, item *model.ImportItem) error {

	if item.LocalID == stub.failOn {
		return derp.Internal("stubImportable.UndoImport", "Removing the record failed")
	}

	*stub.removed = append(*stub.removed, item.LocalID)
	return nil
}

// importUndoTest holds an Import service wired to a test database and a stub importable
type importUndoTest struct {
	session data.Session
	items   *ImportItem
	service Import
	record  model.Import
	removed []primitive.ObjectID
}

// newImportUndoTest returns an Import service whose locator knows only the "stub" type
func newImportUndoTest(t *testing.T, failOn primitive.ObjectID) *importUndoTest {

	t.Helper()

	_, session := newReplicaSetSession(t)

	test := &importUndoTest{session: session, items: &ImportItem{}}
	test.record = model.NewImport()
	test.record.UserID = primitive.NewObjectID()

	stub := stubImportable{removed: &test.removed, failOn: failOn}

	test.service = Import{
		importItemService: test.items,
		locator: func(name string) (Importable, error) {
			if name == "stub" {
				return stub, nil
			}
			return nil, derp.BadRequest("test.locator", "Unknown type", name)
		},
	}

	return test
}

// addItem saves an ImportItem of this Import, in the given state and type, and returns it
func (test *importUndoTest) addItem(t *testing.T, stateID string, itemType string) model.ImportItem {

	t.Helper()

	item := model.NewImportItem()
	item.ImportID = test.record.ImportID
	item.UserID = test.record.UserID
	item.LocalID = primitive.NewObjectID()
	item.ImportURL = "https://source.example/items/" + item.ImportItemID.Hex()
	item.Type = itemType
	item.StateID = stateID

	require.NoError(t, test.items.Save(test.session, &item, "test"))
	return item
}

// remainingItems returns the IDs of this Import's ImportItems that are not deleted
func (test *importUndoTest) remainingItems(t *testing.T) []primitive.ObjectID {

	t.Helper()

	items, err := test.items.RangeByImportID(test.session, test.record.UserID, test.record.ImportID)
	require.NoError(t, err)

	result := make([]primitive.ObjectID, 0)
	for item := range items {
		result = append(result, item.ImportItemID)
	}

	return result
}

// TestImport_DoUndo_RemovesEveryItem confirms that a finished item's record is removed, and every item is deleted
func TestImport_DoUndo_RemovesEveryItem(t *testing.T) {

	test := newImportUndoTest(t, primitive.NilObjectID)

	done := test.addItem(t, model.ImportItemStateDone, "stub")
	pending := test.addItem(t, model.ImportItemStateNew, "stub")
	failed := test.addItem(t, model.ImportItemStateError, "stub")
	unknown := test.addItem(t, model.ImportItemStateDone, "unknown")

	require.NoError(t, test.service.doUndo(test.session, &test.record))

	require.Equal(t, []primitive.ObjectID{done.LocalID}, test.removed, "only a finished item of a known type imported a record")
	require.Empty(t, test.remainingItems(t))
	require.NotZero(t, test.record.DeleteDate)

	// The other three were deleted without asking anything to remove a record
	require.NotContains(t, test.removed, pending.LocalID)
	require.NotContains(t, test.removed, failed.LocalID)
	require.NotContains(t, test.removed, unknown.LocalID)
}

// TestImport_DoUndo_FailureStopsTheUndo confirms that a record that cannot be removed fails the undo and keeps its item
func TestImport_DoUndo_FailureStopsTheUndo(t *testing.T) {

	// Each item is the one that fails once, so the failure is caught wherever the database puts it
	for index := range 2 {

		t.Run("failing item "+string(rune('A'+index)), func(t *testing.T) {

			test := newImportUndoTest(t, primitive.NilObjectID)
			items := []model.ImportItem{
				test.addItem(t, model.ImportItemStateDone, "stub"),
				test.addItem(t, model.ImportItemStateDone, "stub"),
			}

			broken := items[index]
			test.service.locator = func(string) (Importable, error) {
				return stubImportable{removed: &test.removed, failOn: broken.LocalID}, nil
			}

			err := test.service.doUndo(test.session, &test.record)

			require.Error(t, err)
			require.Equal(t, "service.Import.doUndo", derp.Location(err))
			require.Zero(t, test.record.DeleteDate, "a failed undo does not mark the Import deleted")
			require.Contains(t, test.remainingItems(t), broken.ImportItemID, "the item that failed is kept, so the undo can run again")
			require.NotContains(t, test.removed, broken.LocalID)
		})
	}
}

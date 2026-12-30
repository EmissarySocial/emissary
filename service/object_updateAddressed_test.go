package service

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	mockdb "github.com/benpate/data-mock"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

const (
	testBob   = "https://remote.example/@bob"
	testCarol = "https://remote.example/@carol"
)

// newTestStoredNote creates a Note from userID, addressed to bob, that carries a summary, two
// attachments, and a context, and returns the services, the session, and the Note's URL
func newTestStoredNote(t *testing.T, userID primitive.ObjectID) (*Object, data.Session, string) {

	t.Helper()

	objectService, _ := newTestObjectServices()
	session, err := mockdb.New().Session(context.Background())
	require.NoError(t, err)

	activity := streams.NewDocument(mapof.Any{
		vocab.PropertyType:  vocab.ActivityTypeCreate,
		vocab.PropertyActor: "https://example.com/@" + userID.Hex(),
		vocab.PropertyTo:    []any{testBob},
		vocab.PropertyObject: map[string]any{
			vocab.PropertyType:       vocab.ObjectTypeNote,
			vocab.PropertyContent:    "Helo, Bob",
			vocab.PropertySummary:    "greeting",
			vocab.PropertyContext:    "https://example.com/@" + userID.Hex() + "/pub/collections/1",
			vocab.PropertyAttachment: []any{"https://example.com/a.png", "https://example.com/b.png"},
			vocab.PropertyTo:         []any{testBob},
		},
	})

	objectURL, _, err := objectService.CreateAddressed(session, userID, activity)
	require.NoError(t, err)

	return objectService, session, objectURL
}

// newTestUpdateActivity returns an Update from userID, addressed to bob, whose object is the provided fragment
func newTestUpdateActivity(userID primitive.ObjectID, object map[string]any) streams.Document {
	return streams.NewDocument(mapof.Any{
		vocab.PropertyType:   vocab.ActivityTypeUpdate,
		vocab.PropertyActor:  "https://example.com/@" + userID.Hex(),
		vocab.PropertyTo:     []any{testBob},
		vocab.PropertyObject: object,
	})
}

// loadTestObject returns the one Object that userID owns
func loadTestObject(t *testing.T, session data.Session, userID primitive.ObjectID) model.Object {

	t.Helper()

	object := model.NewObject()
	require.NoError(t, session.Collection("Object").Load(exp.Equal("userId", userID), &object))
	return object
}

// countTestUpdates returns the number of Update activities in the outbox
func countTestUpdates(t *testing.T, session data.Session) int64 {

	t.Helper()

	count, err := session.Collection("OutboxItem").Count(exp.Equal("activityType", vocab.ActivityTypeUpdate))
	require.NoError(t, err)
	return count
}

// TestObject_UpdateAddressed_KeepsOmittedKeys confirms that a partial Update changes only the keys it
// sends, and that recipients receive the whole merged Object
func TestObject_UpdateAddressed_KeepsOmittedKeys(t *testing.T) {

	userID := primitive.NewObjectID()
	objectService, session, objectURL := newTestStoredNote(t, userID)

	activity := newTestUpdateActivity(userID, map[string]any{
		vocab.PropertyID:      objectURL,
		vocab.PropertyType:    vocab.ObjectTypeNote,
		vocab.PropertyContent: "Hello, Bob",
	})

	activityURL, err := objectService.UpdateAddressed(session, userID, activity)
	require.NoError(t, err)
	require.Equal(t, activityURL, activity.ID(), "the delivered activity carries the server's activity id")

	// The stored Object changed only where the Update spoke
	object := loadTestObject(t, session, userID)
	require.Equal(t, "Hello, Bob", object.Value[vocab.PropertyContent])
	require.Equal(t, "greeting", object.Value[vocab.PropertySummary])
	require.Equal(t, []any{"https://example.com/a.png", "https://example.com/b.png"}, object.Value[vocab.PropertyAttachment])
	require.Equal(t, objectURL, object.Value[vocab.PropertyID])
	require.Equal(t, []string{testBob}, []string(object.Permissions), "an Update that names no audience keeps the stored one")
	require.Equal(t, "https://example.com/@"+userID.Hex()+"/pub/collections/1", object.Context)
	require.NotEmpty(t, object.Value[vocab.PropertyUpdated], "the server stamps the time of the edit")

	// Recipients receive the whole merged Object, not the fragment
	item := model.NewOutboxItem()
	require.NoError(t, session.Collection("OutboxItem").Load(exp.Equal("activityType", vocab.ActivityTypeUpdate), &item))
	delivered := streams.NewDocument(item.Activity).Object()
	require.Equal(t, objectURL, delivered.ID())
	require.Equal(t, "Hello, Bob", delivered.Content())
	require.Equal(t, "greeting", delivered.Summary())
	require.Equal(t, 2, delivered.Attachment().Len())
	require.True(t, item.Recipients.Contains(testBob))
}

// TestObject_UpdateAddressed_NoType confirms that an Update whose object leaves out its type keeps the stored one
func TestObject_UpdateAddressed_NoType(t *testing.T) {

	userID := primitive.NewObjectID()
	objectService, session, objectURL := newTestStoredNote(t, userID)

	activity := newTestUpdateActivity(userID, map[string]any{
		vocab.PropertyID:      objectURL,
		vocab.PropertyContent: "Hello, Bob",
	})

	_, err := objectService.UpdateAddressed(session, userID, activity)
	require.NoError(t, err)

	object := loadTestObject(t, session, userID)
	require.Equal(t, vocab.ObjectTypeNote, object.Value[vocab.PropertyType])
	require.Equal(t, "Hello, Bob", object.Value[vocab.PropertyContent])
}

// TestObject_UpdateAddressed_NullRemoves confirms that a null removes a key, and only that key
func TestObject_UpdateAddressed_NullRemoves(t *testing.T) {

	userID := primitive.NewObjectID()
	objectService, session, objectURL := newTestStoredNote(t, userID)

	activity := newTestUpdateActivity(userID, map[string]any{
		vocab.PropertyID:      objectURL,
		vocab.PropertySummary: nil,
		"neverStored":         nil,
	})

	_, err := objectService.UpdateAddressed(session, userID, activity)
	require.NoError(t, err)

	object := loadTestObject(t, session, userID)
	require.NotContains(t, object.Value, vocab.PropertySummary)
	require.NotContains(t, object.Value, "neverStored", "a null for an absent key stores nothing")
	require.Equal(t, "Helo, Bob", object.Value[vocab.PropertyContent])
}

// TestObject_UpdateAddressed_NestedReplacesWhole confirms that a nested value replaces the stored one, and is not merged into it
func TestObject_UpdateAddressed_NestedReplacesWhole(t *testing.T) {

	userID := primitive.NewObjectID()
	objectService, session, objectURL := newTestStoredNote(t, userID)

	activity := newTestUpdateActivity(userID, map[string]any{
		vocab.PropertyID:         objectURL,
		vocab.PropertyAttachment: []any{"https://example.com/c.png"},
	})

	_, err := objectService.UpdateAddressed(session, userID, activity)
	require.NoError(t, err)

	object := loadTestObject(t, session, userID)
	require.Equal(t, []any{"https://example.com/c.png"}, object.Value[vocab.PropertyAttachment])
}

// TestObject_UpdateAddressed_ReplacesAudience confirms that an Update that names an audience replaces the stored one
func TestObject_UpdateAddressed_ReplacesAudience(t *testing.T) {

	userID := primitive.NewObjectID()
	objectService, session, objectURL := newTestStoredNote(t, userID)

	activity := newTestUpdateActivity(userID, map[string]any{
		vocab.PropertyID: objectURL,
		vocab.PropertyTo: []any{testCarol},
		vocab.PropertyCC: testBob,
	})

	_, err := objectService.UpdateAddressed(session, userID, activity)
	require.NoError(t, err)

	object := loadTestObject(t, session, userID)
	require.ElementsMatch(t, []string{testCarol, testBob}, []string(object.Permissions))
}

// TestObject_UpdateAddressed_KeepsIdentity confirms that an Update cannot change the Object's id, add an
// `@id`, or change its author
func TestObject_UpdateAddressed_KeepsIdentity(t *testing.T) {

	userID := primitive.NewObjectID()
	objectService, session, objectURL := newTestStoredNote(t, userID)

	activity := newTestUpdateActivity(userID, map[string]any{
		vocab.PropertyID:           objectURL,
		vocab.PropertyID_Alternate: "https://evil.example/notes/1",
		vocab.PropertyAttributedTo: "https://evil.example/@mallory",
	})

	_, err := objectService.UpdateAddressed(session, userID, activity)
	require.NoError(t, err)

	object := loadTestObject(t, session, userID)
	require.Equal(t, objectURL, object.Value[vocab.PropertyID])
	require.NotContains(t, object.Value, vocab.PropertyID_Alternate)
	require.Equal(t, "https://example.com/@"+userID.Hex(), object.Value[vocab.PropertyAttributedTo])
}

// TestObject_UpdateAddressed_BareURL confirms that an Update whose object is only a URL re-delivers the stored Object
func TestObject_UpdateAddressed_BareURL(t *testing.T) {

	userID := primitive.NewObjectID()
	objectService, session, objectURL := newTestStoredNote(t, userID)

	activity := streams.NewDocument(mapof.Any{
		vocab.PropertyType:   vocab.ActivityTypeUpdate,
		vocab.PropertyActor:  "https://example.com/@" + userID.Hex(),
		vocab.PropertyTo:     []any{testBob},
		vocab.PropertyObject: objectURL,
	})

	_, err := objectService.UpdateAddressed(session, userID, activity)
	require.NoError(t, err)

	object := loadTestObject(t, session, userID)
	require.Equal(t, "Helo, Bob", object.Value[vocab.PropertyContent])
	require.Equal(t, "greeting", activity.Object().Summary(), "the activity carries the whole stored Object")
}

// TestObject_UpdateAddressed_Refusals confirms that each refused Update leaves the Object and the outbox unchanged
func TestObject_UpdateAddressed_Refusals(t *testing.T) {

	// test sends one Update and checks that it is refused with the expected code
	test := func(name string, code int, makeActivity func(userID primitive.ObjectID, objectURL string) streams.Document) {
		t.Run(name, func(t *testing.T) {

			userID := primitive.NewObjectID()
			objectService, session, objectURL := newTestStoredNote(t, userID)

			// The mock database returns its own map, so the snapshot is a copy
			before := loadTestObject(t, session, userID)
			wantValue := maps.Clone(before.Value)
			wantPermissions := slices.Clone(before.Permissions)

			_, err := objectService.UpdateAddressed(session, userID, makeActivity(userID, objectURL))
			require.Error(t, err)
			require.Equal(t, code, derp.ErrorCode(err), "unexpected error: %v", err)

			after := loadTestObject(t, session, userID)
			require.Equal(t, wantValue, after.Value)
			require.Equal(t, wantPermissions, after.Permissions)
			require.Zero(t, countTestUpdates(t, session))
		})
	}

	// edit returns an Update of the stored Note that changes its content and adds the provided properties
	edit := func(properties map[string]any) func(primitive.ObjectID, string) streams.Document {
		return func(userID primitive.ObjectID, objectURL string) streams.Document {

			object := map[string]any{vocab.PropertyID: objectURL, vocab.PropertyContent: "changed"}

			for name, value := range properties {
				object[name] = value
			}

			return newTestUpdateActivity(userID, object)
		}
	}

	// RULE: An Update can make nothing public, from the activity or from the object
	test("public activity", http.StatusNotImplemented, func(userID primitive.ObjectID, objectURL string) streams.Document {
		activity := edit(nil)(userID, objectURL)
		activity.SetProperty(vocab.PropertyTo, vocab.NamespaceActivityStreamsPublic)
		return activity
	})
	test("public object", http.StatusNotImplemented, edit(map[string]any{vocab.PropertyTo: []any{testBob, vocab.NamespaceActivityStreamsPublic}}))
	test("public object in cc", http.StatusNotImplemented, edit(map[string]any{vocab.PropertyCC: vocab.NamespaceASPublic}))

	// RULE: A User may update only their own Objects
	test("another User's Object", http.StatusForbidden, func(userID primitive.ObjectID, objectURL string) streams.Document {
		otherURL := strings.Replace(objectURL, userID.Hex(), primitive.NewObjectID().Hex(), 1)
		return edit(nil)(userID, otherURL)
	})
	test("remote object", http.StatusBadRequest, func(userID primitive.ObjectID, _ string) streams.Document {
		return edit(nil)(userID, "https://remote.example/notes/1")
	})
	test("no object id", http.StatusBadRequest, func(userID primitive.ObjectID, _ string) streams.Document {
		return newTestUpdateActivity(userID, map[string]any{vocab.PropertyContent: "changed"})
	})
	test("missing Object", http.StatusNotFound, func(userID primitive.ObjectID, _ string) streams.Document {
		return edit(nil)(userID, "https://example.com/@"+userID.Hex()+"/pub/objects/"+primitive.NewObjectID().Hex())
	})
}

// TestObject_UpdateAddressed_RefusesOtherActor confirms that an Update sent as someone else is refused and
// never delivered. Outbox2 checks the actor after the Object is saved, so the request's transaction undoes the save.
func TestObject_UpdateAddressed_RefusesOtherActor(t *testing.T) {

	userID := primitive.NewObjectID()
	objectService, session, objectURL := newTestStoredNote(t, userID)

	activity := newTestUpdateActivity(userID, map[string]any{vocab.PropertyID: objectURL, vocab.PropertyContent: "changed"})
	activity.SetProperty(vocab.PropertyActor, "https://example.com/@"+primitive.NewObjectID().Hex())

	_, err := objectService.UpdateAddressed(session, userID, activity)
	require.Equal(t, http.StatusForbidden, derp.ErrorCode(err), "unexpected error: %v", err)
	require.Zero(t, countTestUpdates(t, session))
}

// FuzzObject_UpdateAddressed confirms that any JSON object sent as an Update is merged or refused without
// panicking, and that an accepted one never changes the Object's identity or makes it public
func FuzzObject_UpdateAddressed(f *testing.F) {

	f.Add(`{"content":"Hello, Bob"}`)
	f.Add(`{"summary":null,"attachment":[{"type":"Image"}]}`)
	f.Add(`{"id":"https://evil.example/1","@id":"x","attributedTo":"https://evil.example/@mallory"}`)
	f.Add(`{"to":"https://www.w3.org/ns/activitystreams#Public"}`)
	f.Add(`{"to":[null,1,true,{"id":{"id":"x"}}],"cc":{},"context":[[]],"updated":null,"type":7}`)

	f.Fuzz(func(t *testing.T, document string) {

		fragment := map[string]any{}

		if err := json.Unmarshal([]byte(document), &fragment); err != nil {
			return
		}

		// RULE: JSON null unmarshals into a nil map, which names no object to update
		if fragment == nil {
			return
		}

		userID := primitive.NewObjectID()
		objectService, session, objectURL := newTestStoredNote(t, userID)

		// RULE: The fragment always names the stored Object, which is what a real client does
		fragment[vocab.PropertyID] = objectURL

		if _, err := objectService.UpdateAddressed(session, userID, newTestUpdateActivity(userID, fragment)); err != nil {
			return
		}

		object := loadTestObject(t, session, userID)
		require.Equal(t, objectURL, object.Value[vocab.PropertyID])
		require.NotContains(t, object.Value, vocab.PropertyID_Alternate)
		require.Equal(t, "https://example.com/@"+userID.Hex(), object.Value[vocab.PropertyAttributedTo])
		require.False(t, object.Permissions.ContainsAny(vocab.NamespaceActivityStreamsPublic, vocab.NamespaceASPublic, vocab.NamespacePublic))
	})
}

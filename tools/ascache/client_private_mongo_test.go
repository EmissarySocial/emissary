package ascache

import (
	"context"
	"maps"
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	mongodb "github.com/benpate/data-mongo"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// These tests run on a real replica set, because the actor filter and the unique index are
// MongoDB behavior that the fake database only imitates.

// TestClient_PrivateCopies confirms that a document that is not public is stored once for each
// actor that saves it, and that no other actor, and no client without an actor, can read it.
func TestClient_PrivateCopies(t *testing.T) {

	database := newSaveTestDatabase(t)
	alice := newPrivateTestClient(database, primitive.NewObjectID())
	bob := newPrivateTestClient(database, primitive.NewObjectID())
	anonymous := newPrivateTestClient(database, primitive.NilObjectID)

	const privateURL = "https://remote.social/notes/private"
	const publicURL = "https://remote.social/notes/public"

	privateNote := map[string]any{vocab.PropertyID: privateURL, vocab.PropertyType: vocab.ObjectTypeNote, vocab.PropertyTo: []any{"https://local.social/@alice"}}
	publicNote := map[string]any{vocab.PropertyID: publicURL, vocab.PropertyType: vocab.ObjectTypeNote, vocab.PropertyTo: []any{vocab.NamespaceActivityStreamsPublic}}

	// Alice and Bob each keep a copy of the private note, and a client with no actor keeps none
	require.NoError(t, alice.Save(streams.NewDocument(privateNote)))
	require.NoError(t, alice.Save(streams.NewDocument(privateNote)))
	require.NoError(t, anonymous.Save(streams.NewDocument(privateNote)))
	require.Equal(t, int64(1), countPrivateTestRows(t, database, privateURL))

	require.NoError(t, privateTestLoad(alice, privateURL))
	require.True(t, derp.IsNotFound(privateTestLoad(bob, privateURL)))
	require.True(t, derp.IsNotFound(privateTestLoad(anonymous, privateURL)))

	require.NoError(t, bob.Save(streams.NewDocument(privateNote)))
	require.Equal(t, int64(2), countPrivateTestRows(t, database, privateURL))
	require.NoError(t, privateTestLoad(bob, privateURL))

	// A public note that is saved for everyone is stored once, and everyone reads it
	require.NoError(t, anonymous.Save(streams.NewDocument(publicNote)))
	require.NoError(t, anonymous.Save(streams.NewDocument(publicNote)))
	require.Equal(t, int64(1), countPrivateTestRows(t, database, publicURL))
	require.NoError(t, privateTestLoad(anonymous, publicURL))
	require.NoError(t, privateTestLoad(bob, publicURL))

	// Deleting the note removes every actor's copy
	require.NoError(t, anonymous.Delete(privateURL))
	require.Equal(t, int64(0), countPrivateTestRows(t, database, privateURL))
}

// TestClient_Save_ForOneActor confirms that a document saved by an actor's client is read by that
// actor alone, whatever its addressing, and leaves the copy stored for everyone as it was.
func TestClient_Save_ForOneActor(t *testing.T) {

	const url = "https://remote.social/@carol"

	test := func(name string, addressing map[string]any) {
		t.Run(name, func(t *testing.T) {

			database := newSaveTestDatabase(t)
			alice := newPrivateTestClient(database, primitive.NewObjectID())
			bob := newPrivateTestClient(database, primitive.NewObjectID())
			anonymous := newPrivateTestClient(database, primitive.NilObjectID)

			document := map[string]any{vocab.PropertyID: url, vocab.PropertyType: vocab.ObjectTypeNote, vocab.PropertyName: "Saved by Alice"}
			maps.Copy(document, addressing)

			// With no other copy, Alice reads her own, and no one else reads it
			require.NoError(t, alice.Save(streams.NewDocument(document)))

			loaded, err := alice.Load(url, WithCacheOnly())
			require.NoError(t, err)
			require.Equal(t, "Saved by Alice", loaded.Name())

			require.True(t, derp.IsNotFound(privateTestLoad(bob, url)))
			require.True(t, derp.IsNotFound(privateTestLoad(anonymous, url)))

			// A copy stored for everyone survives Alice's next save, and is what everyone else reads
			require.NoError(t, anonymous.Save(streams.NewDocument(map[string]any{vocab.PropertyID: url, vocab.PropertyType: vocab.ActorTypePerson, vocab.PropertyName: "Genuine"})))
			require.NoError(t, alice.Save(streams.NewDocument(document)))
			require.Equal(t, int64(2), countPrivateTestRows(t, database, url))

			for _, client := range []*Client{bob, anonymous} {
				loaded, err := client.Load(url, WithCacheOnly())
				require.NoError(t, err)
				require.Equal(t, "Genuine", loaded.Name())
			}
		})
	}

	test("no addressing", nil)
	test("public", map[string]any{vocab.PropertyTo: []any{vocab.NamespaceActivityStreamsPublic}})
	test("followers only", map[string]any{vocab.PropertyTo: []any{url + "/followers"}})
}

// TestClient_LegacyPrivateRow confirms that a document that is not public and was stored for
// everyone, as older code stored it, is served to no one and does not hide an actor's own copy.
func TestClient_LegacyPrivateRow(t *testing.T) {

	database := newSaveTestDatabase(t)
	alice := newPrivateTestClient(database, primitive.NewObjectID())
	anonymous := newPrivateTestClient(database, primitive.NilObjectID)

	const url = "https://remote.social/notes/legacy"

	_, err := database.Collection("Document").InsertOne(context.Background(), bson.M{
		"_id":     primitive.NewObjectID(),
		"urls":    bson.A{url},
		"actorId": primitive.NilObjectID,
		"object":  bson.M{vocab.PropertyID: url, vocab.PropertyTo: bson.A{"https://local.social/@alice"}},
	})
	require.NoError(t, err)

	require.True(t, derp.IsNotFound(privateTestLoad(alice, url)))
	require.True(t, derp.IsNotFound(privateTestLoad(anonymous, url)))

	require.NoError(t, alice.Save(streams.NewDocument(map[string]any{vocab.PropertyID: url, vocab.PropertyTo: []any{"https://local.social/@alice"}})))
	require.NoError(t, privateTestLoad(alice, url))
	require.True(t, derp.IsNotFound(privateTestLoad(anonymous, url)))
}

// newPrivateTestClient returns a cache client for one actor, configured as production configures it
func newPrivateTestClient(database *mongo.Database, actorID primitive.ObjectID) *Client {
	return New(&countingClient{}, nil, mongodb.NewServer(database), "User", actorID, "local.social", WithIgnoreHeaders())
}

// privateTestLoad reads a URL from the cache as the client's actor, without fetching it
func privateTestLoad(client *Client, url string) error {

	session, cancel, err := client.timeoutSession(defaultDatabaseTimeout)

	if err != nil {
		return err
	}

	defer cancel()

	value := NewValue()
	return client.loadForActor(session, url, &value)
}

// countPrivateTestRows returns the number of stored rows that answer to a URL, for every actor
func countPrivateTestRows(t *testing.T, database *mongo.Database, url string) int64 {

	count, err := database.Collection("Document").CountDocuments(context.Background(), bson.M{"urls": url})
	require.NoError(t, err)

	return count
}

// TestClient_RowWithoutActor confirms that a row with no actorId, as a writer that forgot the
// field would store it, is read by no one, even when its document is public.
func TestClient_RowWithoutActor(t *testing.T) {

	database := newSaveTestDatabase(t)
	alice := newPrivateTestClient(database, primitive.NewObjectID())
	anonymous := newPrivateTestClient(database, primitive.NilObjectID)

	const url = "https://remote.social/notes/unowned"

	_, err := database.Collection("Document").InsertOne(context.Background(), bson.M{
		"_id":    primitive.NewObjectID(),
		"urls":   bson.A{url},
		"object": bson.M{vocab.PropertyID: url, vocab.PropertyTo: bson.A{vocab.NamespaceActivityStreamsPublic}},
	})
	require.NoError(t, err)

	require.True(t, derp.IsNotFound(privateTestLoad(alice, url)))
	require.True(t, derp.IsNotFound(privateTestLoad(anonymous, url)))
}

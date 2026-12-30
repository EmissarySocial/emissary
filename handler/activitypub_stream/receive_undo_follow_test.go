package activitypub_stream

import (
	"testing"

	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestStreamRouter_UnfollowNeedsTheFollower confirms that a Stream's follower is looked up only for an
// Undo from the actor who followed, whatever the Follow's own document claims
func TestStreamRouter_UnfollowNeedsTheFollower(t *testing.T) {

	const bob = "https://remote.example.com/users/bob"
	const mallory = "https://mallory.example.com/users/mallory"
	const servedFollow = "https://mallory.example.com/follows/1"

	streamURL := "https://this.example.com/" + primitive.NewObjectID().Hex()

	// Mallory's server serves a Follow that names Bob as its actor. Each host has a public suffix,
	// because a Document loads no URL that uri.IsValidURL refuses, and it refuses .example
	client := documentClient{
		servedFollow: mapof.Any{
			vocab.PropertyID:     servedFollow,
			vocab.PropertyType:   vocab.ActivityTypeFollow,
			vocab.PropertyActor:  bob,
			vocab.PropertyObject: streamURL,
		},
	}

	bobsFollow := mapof.Any{
		vocab.PropertyID:     "https://remote.example.com/follows/1",
		vocab.PropertyType:   vocab.ActivityTypeFollow,
		vocab.PropertyActor:  bob,
		vocab.PropertyObject: streamURL,
	}

	// A read is the Follower lookup: the Stream URL is an ObjectID, which ParseURL reads without a query
	test := func(name string, activityType string, actor string, object any, wantForbidden bool, wantReads int) {
		t.Run(name, func(t *testing.T) {

			session := &countingSession{}
			routerContext := Context{factory: &service.Factory{}, session: session}

			activity := streams.NewDocument(mapof.Any{
				vocab.PropertyType:   activityType,
				vocab.PropertyActor:  actor,
				vocab.PropertyObject: object,
			}, streams.WithClient(client))

			err := streamRouter.Handle(routerContext, activity)

			require.Equal(t, wantForbidden, err != nil, "error: %v", err)
			require.Equal(t, wantForbidden, derp.IsForbidden(err), "error: %v", err)
			require.Equal(t, wantReads, session.reads)
		})
	}

	test("the follower undoes their own Follow", vocab.ActivityTypeUndo, bob, bobsFollow, false, 1)
	test("an Undo of another actor's embedded Follow", vocab.ActivityTypeUndo, mallory, bobsFollow, true, 0)
	test("an Undo of another actor's Follow named by URL", vocab.ActivityTypeUndo, mallory, servedFollow, true, 0)
	test("a Delete of a Follow", vocab.ActivityTypeDelete, bob, mapof.Any{vocab.PropertyID: servedFollow, vocab.PropertyType: vocab.ActivityTypeFollow}, true, 0)
}

// TestUndoFollow_FollowCannotBeLoaded confirms that an Undo naming a Follow that will not load
// removes nothing and returns no error
func TestUndoFollow_FollowCannotBeLoaded(t *testing.T) {

	session := &countingSession{}

	activity := streams.NewDocument(mapof.Any{
		vocab.PropertyType:   vocab.ActivityTypeUndo,
		vocab.PropertyActor:  "https://remote.example.com/users/bob",
		vocab.PropertyObject: "https://remote.example.com/follows/gone",
	}, streams.WithClient(documentClient{}))

	require.NoError(t, undoFollow(Context{factory: &service.Factory{}, session: session}, activity))
	require.Zero(t, session.reads)
}

/******************************************
 * documentClient serves documents from
 * a map, and nothing else
 ******************************************/

// documentClient is a streams.Client that serves the documents it holds, keyed by URL
type documentClient map[string]mapof.Any

// Load returns the document at this URL, or NotFound
func (client documentClient) Load(url string, _ ...any) (streams.Document, error) {

	if value, exists := client[url]; exists {
		return streams.NewDocument(value, streams.WithClient(client)), nil
	}

	return streams.NilDocument(), derp.NotFound("documentClient.Load", "No document at this URL", url)
}

// SetRootClient implements the streams.Client interface
func (client documentClient) SetRootClient(streams.Client) {}

// Save implements the streams.Client interface
func (client documentClient) Save(streams.Document) error { return nil }

// Delete implements the streams.Client interface
func (client documentClient) Delete(string) error { return nil }

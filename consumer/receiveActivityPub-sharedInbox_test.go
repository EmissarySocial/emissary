package consumer

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/hannibal/proof"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/require"
)

// TestReceiveActivityPubSharedInbox_Priority confirms that a relayed activity runs behind
// deliveries, at a priority that keeps it in the database
func TestReceiveActivityPubSharedInbox_Priority(t *testing.T) {

	task := queue.NewTask(service.TaskReceiveSharedInbox, mapof.NewAny())
	require.Equal(t, "ReceiveActivityPub-SharedInbox", task.Name)
	require.Equal(t, -1, task.Priority)

	require.NoError(t, PreProcessor(&task))

	// RULE: Assert the EXACT value.  A name that matches no case leaves Priority at the -1 sentinel.
	require.Equal(t, 512, task.Priority)
}

// TestReceiveActivityPubSharedInbox_NoActivity confirms that a task with no activity is finished
// before anything is read, so nothing a relay sends is retried or left in the queue
func TestReceiveActivityPubSharedInbox_NoActivity(t *testing.T) {
	require.Equal(t, queue.Success(), ReceiveActivityPubSharedInbox(nil, nil, nil))
	require.Equal(t, queue.Success(), ReceiveActivityPubSharedInbox(nil, nil, mapof.Any{"sender": "https://relay.example/actor"}))
	require.Equal(t, queue.Success(), ReceiveActivityPubSharedInbox(nil, nil, mapof.Any{"activity": "https://remote.example/activities/1"}))
}

// relayedActorClient is a streams.Client that serves one actor document, and counts its loads
type relayedActorClient struct {
	actor mapof.Any
	loads int
}

// SetRootClient implements streams.Client
func (client *relayedActorClient) SetRootClient(streams.Client) {}

// Load implements streams.Client
func (client *relayedActorClient) Load(uri string, _ ...any) (streams.Document, error) {

	client.loads++

	if uri != client.actor.GetString(vocab.PropertyID) {
		return streams.NilDocument(), derp.NotFound("test", "Document not found", uri)
	}

	return streams.NewDocument(client.actor, streams.WithClient(client)), nil
}

// Save implements streams.Client
func (client *relayedActorClient) Save(streams.Document) error {
	return nil
}

// Delete implements streams.Client
func (client *relayedActorClient) Delete(string) error {
	return nil
}

// TestRelayedAuthor confirms that a forwarded activity has an author only when it carries a
// proof made with the key that its own actor publishes
func TestRelayedAuthor(t *testing.T) {

	const actorID = "https://example.com/users/alice"
	const keyID = actorID + "#ed25519-key"

	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)

	// newClient returns a client that serves alice, with the key she publishes
	newClient := func() *relayedActorClient {
		return &relayedActorClient{actor: mapof.Any{
			vocab.PropertyID:   actorID,
			vocab.PropertyType: vocab.ActorTypePerson,
			vocab.PropertyAssertionMethod: []any{mapof.Any{
				vocab.PropertyID:                 keyID,
				vocab.PropertyType:               vocab.SecurityTypeMultikey,
				vocab.PropertyController:         actorID,
				vocab.PropertyPublicKeyMultibase: proof.EncodeEd25519PublicKey(publicKey),
			}},
		}}
	}

	// newActivity returns a post by alice, as her server would send it
	newActivity := func() mapof.Any {
		return mapof.Any{
			vocab.AtContext:      vocab.ContextTypeActivityStreams,
			vocab.PropertyID:     "https://example.com/activities/1",
			vocab.PropertyType:   vocab.ActivityTypeCreate,
			vocab.PropertyActor:  actorID,
			vocab.PropertyObject: mapof.Any{vocab.PropertyType: vocab.ObjectTypeNote, vocab.PropertyContent: "Hello"},
		}
	}

	t.Run("Proven", func(t *testing.T) {
		proven, err := proof.Sign(newActivity(), keyID, privateKey, time.Now())
		require.NoError(t, err)

		client := newClient()
		authorID, err := relayedAuthor(streams.NewDocument(proven, streams.WithClient(client)))
		require.NoError(t, err)
		require.Equal(t, actorID, authorID)
	})

	t.Run("NoProof", func(t *testing.T) {
		client := newClient()
		authorID, err := relayedAuthor(streams.NewDocument(newActivity(), streams.WithClient(client)))
		require.Error(t, err)
		require.True(t, derp.IsClientError(err), "an unproven activity is dropped, not retried")
		require.Empty(t, authorID)
	})

	t.Run("ChangedAfterSigning", func(t *testing.T) {
		proven, err := proof.Sign(newActivity(), keyID, privateKey, time.Now())
		require.NoError(t, err)
		proven[vocab.PropertyObject] = mapof.Any{vocab.PropertyType: vocab.ObjectTypeNote, vocab.PropertyContent: "Goodbye"}

		authorID, err := relayedAuthor(streams.NewDocument(proven, streams.WithClient(newClient())))
		require.Error(t, err)
		require.True(t, derp.IsClientError(err))
		require.Empty(t, authorID)
	})

	t.Run("SignedBySomeoneElse", func(t *testing.T) {
		_, otherKey, err := ed25519.GenerateKey(rand.Reader)
		require.NoError(t, err)

		proven, err := proof.Sign(newActivity(), keyID, otherKey, time.Now())
		require.NoError(t, err)

		authorID, err := relayedAuthor(streams.NewDocument(proven, streams.WithClient(newClient())))
		require.Error(t, err)
		require.True(t, derp.IsClientError(err))
		require.Empty(t, authorID)
	})

	t.Run("KeyOnAnotherOrigin", func(t *testing.T) {
		proven, err := proof.Sign(newActivity(), "https://evil.example.org/users/mallory#ed25519-key", privateKey, time.Now())
		require.NoError(t, err)

		client := newClient()
		authorID, err := relayedAuthor(streams.NewDocument(proven, streams.WithClient(client)))
		require.Error(t, err)
		require.True(t, derp.IsClientError(err))
		require.Empty(t, authorID)
		require.Zero(t, client.loads, "a key on another origin is refused before anything is fetched")
	})
}

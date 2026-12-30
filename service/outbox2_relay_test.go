package service

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/delivery"
	"github.com/EmissarySocial/hannibal/proof"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/delta"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// addRelay stores one of the domain's relays in the provided state, answered by the provided actor
func (test pipelineTest) addRelay(t *testing.T, host string, stateID string, actorURL string) {

	t.Helper()

	relay := model.NewRelay()
	relay.InboxURL = "https://" + host + "/inbox"
	relay.Label = host
	relay.StateID = delta.NewString(stateID)
	relay.ActorURL = actorURL

	require.NoError(t, test.session.Collection("Relay").Save(&relay, "test"))
}

// publicActivity returns an activity of the provided type that the sending User addresses to Public
func (test pipelineTest) publicActivity(activityType string) mapof.Any {

	return mapof.Any{
		"@context": vocab.ContextTypeActivityStreams,
		"id":       test.actorURL + "/pub/outbox/" + primitive.NewObjectID().Hex(),
		"type":     activityType,
		"actor":    test.actorURL,
		"to":       []any{vocab.NamespaceActivityStreamsPublic},
		"cc":       []any{test.locator.FollowersURL(model.ActorTypeUser, test.userID)},
		"object":   mapof.Any{"id": test.actorURL + "/notes/1", "type": "Note", "content": "Grüße, 世界"},
	}
}

// sentBodies returns the body of every send task queued, as the documents a recipient would parse
func (test pipelineTest) sentBodies(t *testing.T) []mapof.Any {

	t.Helper()

	test.recorder.mutex.Lock()
	defer test.recorder.mutex.Unlock()

	result := make([]mapof.Any, 0, len(test.recorder.tasks))

	for _, task := range test.recorder.tasks {

		if task.Name != delivery.TaskSend {
			continue
		}

		document := mapof.NewAny()
		require.NoError(t, json.Unmarshal([]byte(task.Arguments.GetString("body")), &document))
		result = append(result, document)
	}

	return result
}

// requireProofBy fails the test unless the document carries a proof that the sending User's
// stored Ed25519 key made over exactly this document
func (test pipelineTest) requireProofBy(t *testing.T, document mapof.Any) {

	t.Helper()

	proofValue := document.GetMap(vocab.PropertyProof)
	require.Equal(t, "DataIntegrityProof", proofValue.GetString(vocab.PropertyType))
	require.Equal(t, "eddsa-jcs-2022", proofValue.GetString(vocab.PropertyCryptosuite))
	require.Equal(t, "assertionMethod", proofValue.GetString(vocab.PropertyProofPurpose))
	require.Equal(t, test.actorURL+"#ed25519-key", proofValue.GetString(vocab.PropertyVerificationMethod))

	// RULE: Mastodon requires the proof's @context to begin the document's
	require.Equal(t, []any{vocab.ContextTypeActivityStreams, vocab.ContextTypeDataIntegrity}, document[vocab.AtContext])
	require.Equal(t, document[vocab.AtContext], proofValue[vocab.AtContext])

	// The key is the one stored for this User, which is also the one their actor document publishes
	encryptionKey := model.NewEncryptionKey()
	require.NoError(t, test.service.keyService.LoadByParentID(test.session, model.EncryptionKeyTypeUser, test.userID, model.EncryptionKeyAlgorithmEd25519, &encryptionKey))

	privateKey, err := test.service.keyService.GetEd25519PrivateKey(&encryptionKey)
	require.NoError(t, err)

	// An Ed25519 signature is deterministic, so signing what was received must give the same value
	created, err := time.Parse(time.RFC3339, proofValue.GetString(vocab.PropertyCreated))
	require.NoError(t, err)

	again, err := proof.Sign(document, proofValue.GetString(vocab.PropertyVerificationMethod), privateKey, created)
	require.NoError(t, err)
	require.Equal(t, again.GetMap(vocab.PropertyProof)[vocab.PropertyProofValue], proofValue[vocab.PropertyProofValue])
}

// TestOutbox2_Pipeline_FanOut_Relays confirms that a public post reaches each accepted relay once,
// and no other relay, and that every copy carries its author's proof
func TestOutbox2_Pipeline_FanOut_Relays(t *testing.T) {

	test := newPipelineTest(t, "https://example.com")

	test.addFollowerAt(t, model.FollowerMethodActivityPub, "https://remote.example/@alice", "", model.FollowerStateActive)
	test.addRelay(t, "accepted.example", model.RelayStateAccepted, "https://accepted.example/actor")
	test.addRelay(t, "also-accepted.example", model.RelayStateAccepted, "https://also-accepted.example/actor")
	test.addRelay(t, "pending.example", model.RelayStatePending, "")
	test.addRelay(t, "rejected.example", model.RelayStateRejected, "https://rejected.example/actor")
	test.addRelay(t, "off.example", model.RelayStateOff, "https://off.example/actor")
	test.addRelay(t, "blockeddomain.example", model.RelayStateAccepted, "https://blockeddomain.example/actor")
	test.block(t, model.RuleTypeDomain, "blockeddomain.example")

	activity := test.publicActivity(vocab.ActivityTypeCreate)
	result := test.fanOut(activity)
	require.Equal(t, queue.ResultStatusSuccess, result.Status, result.Error)

	sends, _ := test.recipients()
	require.ElementsMatch(t, []string{
		"https://remote.example/@alice",
		"https://accepted.example/actor",
		"https://also-accepted.example/actor",
	}, sends, "pending, rejected and switched-off relays receive nothing, and neither does one the author blocks")

	// Every pushed copy is signed by its author, and the stored activity is left as it was
	bodies := test.sentBodies(t)
	require.Len(t, bodies, 3)

	for _, body := range bodies {
		test.requireProofBy(t, body)
		require.Equal(t, activity["id"], body["id"])
	}

	require.NotContains(t, activity, vocab.PropertyProof)
	require.Equal(t, vocab.ContextTypeActivityStreams, activity["@context"])
}

// TestOutbox2_Pipeline_FanOut_RelayedTypes confirms which activities go to relays
func TestOutbox2_Pipeline_FanOut_RelayedTypes(t *testing.T) {

	const relayActor = "https://accepted.example/actor"

	cases := map[string]bool{
		vocab.ActivityTypeCreate:   true,
		vocab.ActivityTypeUpdate:   true,
		vocab.ActivityTypeDelete:   true,
		vocab.ActivityTypeAnnounce: false,
		vocab.ActivityTypeLike:     false,
		vocab.ActivityTypeFollow:   false,
		vocab.ActivityTypeUndo:     false,
		vocab.ActivityTypeMove:     false,
	}

	for activityType, relayed := range cases {
		t.Run(activityType, func(t *testing.T) {

			test := newPipelineTest(t, "https://example.com")
			test.addRelay(t, "accepted.example", model.RelayStateAccepted, relayActor)

			result := test.fanOut(test.publicActivity(activityType))
			require.Equal(t, queue.ResultStatusSuccess, result.Status, result.Error)

			sends, _ := test.recipients()
			require.Equal(t, relayed, slices.Contains(sends, relayActor))
		})
	}
}

// TestOutbox2_Pipeline_FanOut_NotPublic confirms that a post which is unlisted, or for followers
// only, reaches no relay
func TestOutbox2_Pipeline_FanOut_NotPublic(t *testing.T) {

	addressing := map[string]func(test pipelineTest, activity mapof.Any){
		"Unlisted": func(test pipelineTest, activity mapof.Any) {
			activity["to"] = []any{test.locator.FollowersURL(model.ActorTypeUser, test.userID)}
			activity["cc"] = []any{vocab.NamespaceActivityStreamsPublic}
		},
		"FollowersOnly": func(test pipelineTest, activity mapof.Any) {
			activity["to"] = []any{test.locator.FollowersURL(model.ActorTypeUser, test.userID)}
			delete(activity, "cc")
		},
		"Direct": func(test pipelineTest, activity mapof.Any) {
			activity["to"] = []any{"https://remote.example/@alice"}
			delete(activity, "cc")
		},
	}

	for name, address := range addressing {
		t.Run(name, func(t *testing.T) {

			test := newPipelineTest(t, "https://example.com")
			test.addFollowerAt(t, model.FollowerMethodActivityPub, "https://remote.example/@alice", "", model.FollowerStateActive)
			test.addRelay(t, "accepted.example", model.RelayStateAccepted, "https://accepted.example/actor")

			activity := test.publicActivity(vocab.ActivityTypeCreate)
			address(test, activity)

			result := test.fanOut(activity)
			require.Equal(t, queue.ResultStatusSuccess, result.Status, result.Error)

			sends, _ := test.recipients()
			require.Equal(t, []string{"https://remote.example/@alice"}, sends)
		})
	}
}

// TestOutbox2_Pipeline_FanOut_LocalDomain confirms that a development server sends nothing to a
// relay on the public network
func TestOutbox2_Pipeline_FanOut_LocalDomain(t *testing.T) {

	test := newPipelineTest(t, "http://localhost:8080")
	test.addRelay(t, "accepted.example", model.RelayStateAccepted, "https://accepted.example/actor")

	result := test.fanOut(test.publicActivity(vocab.ActivityTypeCreate))
	require.Equal(t, queue.ResultStatusSuccess, result.Status, result.Error)

	sends, _ := test.recipients()
	require.Empty(t, sends)
}

// TestOutbox2_Pipeline_FanOut_ProofFails confirms that a post whose proof cannot be made still
// reaches its followers and relays, without one
func TestOutbox2_Pipeline_FanOut_ProofFails(t *testing.T) {

	test := newPipelineTest(t, "https://example.com")
	test.service.keyService = &EncryptionKey{host: "https://example.com"} // No master key
	test.addFollowerAt(t, model.FollowerMethodActivityPub, "https://remote.example/@alice", "", model.FollowerStateActive)
	test.addRelay(t, "accepted.example", model.RelayStateAccepted, "https://accepted.example/actor")

	reports := captureReports(t)

	result := test.fanOut(test.publicActivity(vocab.ActivityTypeCreate))
	require.Equal(t, queue.ResultStatusSuccess, result.Status, result.Error)

	sends, _ := test.recipients()
	require.ElementsMatch(t, []string{"https://remote.example/@alice", "https://accepted.example/actor"}, sends)

	for _, body := range test.sentBodies(t) {
		require.NotContains(t, body, vocab.PropertyProof)
		require.Equal(t, vocab.ContextTypeActivityStreams, body["@context"])
	}

	// RULE: The failure is reported once for the fan-out, not once for each recipient
	require.Len(t, reports.reported(), 1)
}

// TestOutbox2_relayRecipients confirms which actors send to relays at all
func TestOutbox2_relayRecipients(t *testing.T) {

	test := newPipelineTest(t, "https://example.com")
	test.addRelay(t, "accepted.example", model.RelayStateAccepted, "https://accepted.example/actor")
	test.addRelay(t, "no-actor.example", model.RelayStateAccepted, "")

	activity := test.publicActivity(vocab.ActivityTypeCreate)

	collect := func(actorType string, activity map[string]any) []string {
		return slices.Collect(test.service.relayRecipients(test.session, actorType, activity))
	}

	require.Equal(t, []string{"https://accepted.example/actor"}, collect(model.ActorTypeUser, activity))
	require.Equal(t, []string{"https://accepted.example/actor"}, collect(model.ActorTypeStream, activity))
	require.Empty(t, collect(model.ActorTypeSearchQuery, activity))
	require.Empty(t, collect(model.ActorTypeApplication, activity))
	require.Empty(t, collect("", activity))
	require.Empty(t, collect(model.ActorTypeUser, map[string]any{}))
	require.Empty(t, collect(model.ActorTypeUser, nil))

	// A caller that stops early is not handed another relay
	test.addRelay(t, "second.example", model.RelayStateAccepted, "https://second.example/actor")
	count := 0

	for range test.service.relayRecipients(test.session, model.ActorTypeUser, activity) {
		count++
		break
	}

	require.Equal(t, 1, count)
}

// TestOutbox2_prove_OtherActors confirms that an actor with no Ed25519 key sends its activity as it is
func TestOutbox2_prove_OtherActors(t *testing.T) {

	test := newPipelineTest(t, "https://example.com")
	activity := map[string]any{"type": "Follow", "actor": "https://example.com/@application"}

	for _, actorURL := range []string{
		"https://example.com/@application",
		"https://example.com/@search",
		"https://example.com/@search_" + primitive.NewObjectID().Hex(),
		"https://other.example/@" + primitive.NewObjectID().Hex(),
		"",
	} {
		proven, err := test.service.prove(test.session, actorURL, activity)
		require.NoError(t, err)
		require.NotContains(t, proven, vocab.PropertyProof)
		require.Len(t, proven, 2)
	}
}

// TestOutbox2_prove_Stream confirms that a Stream actor's activity is signed with the Stream's own key
func TestOutbox2_prove_Stream(t *testing.T) {

	test := newPipelineTest(t, "https://example.com")
	streamID := primitive.NewObjectID()
	actorURL := "https://example.com/" + streamID.Hex()

	proven, err := test.service.prove(test.session, actorURL, map[string]any{"type": "Create", "actor": actorURL})
	require.NoError(t, err)
	require.Equal(t, actorURL+"#ed25519-key", mapof.Any(proven).GetMap(vocab.PropertyProof)[vocab.PropertyVerificationMethod])

	// The Stream now has a key of its own, apart from the User's
	streamKey := model.NewEncryptionKey()
	require.NoError(t, test.service.keyService.LoadByParentID(test.session, model.EncryptionKeyTypeStream, streamID, model.EncryptionKeyAlgorithmEd25519, &streamKey))

	userKey := model.NewEncryptionKey()
	require.NoError(t, test.service.keyService.LoadByParentID(test.session, model.EncryptionKeyTypeUser, test.userID, model.EncryptionKeyAlgorithmEd25519, &userKey))
	require.NotEqual(t, userKey.PublicPEM, streamKey.PublicPEM)
}

// TestEncryptionKeyType confirms which actors have a key of their own
func TestEncryptionKeyType(t *testing.T) {
	require.Equal(t, model.EncryptionKeyTypeUser, encryptionKeyType(model.ActorTypeUser))
	require.Equal(t, model.EncryptionKeyTypeStream, encryptionKeyType(model.ActorTypeStream))
	require.Empty(t, encryptionKeyType(model.ActorTypeSearchQuery))
	require.Empty(t, encryptionKeyType(""))
}

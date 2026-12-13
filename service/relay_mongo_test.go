package service

import (
	"context"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/queries/sync"
	mongodb "github.com/benpate/data-mongo"
	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/require"
)

// TestRelay_SetStatus_ReplicaSet records a relay's answers with the real $set, which only MongoDB can run
func TestRelay_SetStatus_ReplicaSet(t *testing.T) {

	database := newDomainTestDatabase(t)
	require.NoError(t, sync.Relay(context.Background(), database))

	session, err := mongodb.NewServer(database).Session(context.Background())
	require.NoError(t, err)

	service := NewRelay()
	service.domainService = newTestDomainWithHost("https://example.com", "")
	service.queue = func() *queue.Queue { return nil }

	load := func(relay model.Relay) model.Relay {
		result := model.NewRelay()
		require.NoError(t, service.LoadByID(session, relay.RelayID, &result))
		return result
	}

	// Subscribe, and keep the Follow's ID
	relay := service.New()
	relay.InboxURL = "https://relay.example/inbox"
	require.NoError(t, service.Schema().Set(&relay, "isActive", true))
	require.NoError(t, service.Save(session, &relay, "on"))

	pending := load(relay)
	firstFollowID := pending.FollowActivityID
	require.NotEmpty(t, firstFollowID)

	// The relay accepts
	require.NoError(t, answerRelay(&service, session, model.RelayStateAccepted, firstFollowID, "https://relay.example/actor"))

	accepted := load(relay)
	require.Equal(t, model.RelayStateAccepted, accepted.StateID.Value())
	require.Equal(t, model.RelayStateAccepted, accepted.StateID.Original(), "a decoded answer must not read as a switch move")
	require.Equal(t, "https://relay.example/actor", accepted.ActorURL)
	require.Equal(t, pending.Revision+1, accepted.Revision)
	require.GreaterOrEqual(t, accepted.StateDate, pending.StateDate)

	// Off and on again sends a new Follow, so an answer to the first one now matches nothing
	require.NoError(t, service.Schema().Set(&accepted, "isActive", false))
	require.NoError(t, service.Save(session, &accepted, "off"))

	off := load(relay)
	require.NoError(t, service.Schema().Set(&off, "isActive", true))
	require.NoError(t, service.Save(session, &off, "on again"))

	require.NoError(t, answerRelay(&service, session, model.RelayStateAccepted, firstFollowID, "https://relay.example/actor"))
	require.Equal(t, model.RelayStatePending, load(relay).StateID.Value())

	// The relay refuses the new Follow, which forgets it
	secondFollowID := load(relay).FollowActivityID
	require.NoError(t, answerRelay(&service, session, model.RelayStateRejected, secondFollowID, "https://relay.example/actor"))

	rejected := load(relay)
	require.Equal(t, model.RelayStateRejected, rejected.StateID.Value())
	require.Empty(t, rejected.FollowActivityID)

	// RULE: A relay that refused cannot accept the same Follow afterwards
	require.NoError(t, answerRelay(&service, session, model.RelayStateAccepted, secondFollowID, "https://relay.example/actor"))
	require.Equal(t, model.RelayStateRejected, load(relay).StateID.Value())

	// Off and on again asks once more, and that Follow can be accepted
	require.NoError(t, service.Schema().Set(&rejected, "isActive", false))
	require.NoError(t, service.Save(session, &rejected, "off"))

	off = load(relay)
	require.NoError(t, service.Schema().Set(&off, "isActive", true))
	require.NoError(t, service.Save(session, &off, "on a third time"))

	thirdFollowID := load(relay).FollowActivityID
	require.NotEmpty(t, thirdFollowID)
	require.NotEqual(t, secondFollowID, thirdFollowID)
	require.NoError(t, answerRelay(&service, session, model.RelayStateAccepted, thirdFollowID, "https://relay.example/actor"))
	require.Equal(t, model.RelayStateAccepted, load(relay).StateID.Value())

	// A deleted relay takes no answers
	deleted := load(relay)
	require.NoError(t, service.Delete(session, &deleted, "removed"))
	require.NoError(t, answerRelay(&service, session, model.RelayStateRejected, thirdFollowID, "https://relay.example/actor"))
}

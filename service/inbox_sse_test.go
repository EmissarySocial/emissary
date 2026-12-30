package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/realtime"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// realtimeTopics returns the topics inboxRealtimeArgs publishes for the provided activity, in order
func realtimeTopics(t *testing.T, activity model.InboxActivity) []int {
	t.Helper()

	argsList := inboxRealtimeArgs("https://example.com", &activity)
	result := make([]int, 0, len(argsList))

	for _, args := range argsList {
		require.Equal(t, activity.UserID.Hex(), args.GetString("objectId"))
		require.Equal(t, activity.InboxActivityID.Hex(), args.GetString("recordId"))
		require.Equal(t, "example.com", args.GetString("hostname"))
		result = append(result, args.GetInt("topic"))
	}

	return result
}

// TestInbox_RealtimeTopics confirms the topic cascade: every stored activity nudges the
// generic Inbox topic, direct activities add the DirectMessage topic, and MLS messages add
// the MLS topic on top of both.
func TestInbox_RealtimeTopics(t *testing.T) {

	public := model.InboxActivity{UserID: primitive.NewObjectID(), InboxActivityID: primitive.NewObjectID(), IsPublic: true}
	require.Equal(t, []int{realtime.TopicInboxActivity}, realtimeTopics(t, public))

	// A followers-only post is not public, and is not a direct message either
	limited := model.InboxActivity{UserID: primitive.NewObjectID(), InboxActivityID: primitive.NewObjectID(), IsPublic: false}
	require.Equal(t, []int{realtime.TopicInboxActivity}, realtimeTopics(t, limited))

	directMessage := model.InboxActivity{UserID: primitive.NewObjectID(), InboxActivityID: primitive.NewObjectID(), IsDirect: true}
	require.Equal(t,
		[]int{realtime.TopicInboxActivity, realtime.TopicInboxActivity_DirectMessage},
		realtimeTopics(t, directMessage))

	mls := model.InboxActivity{UserID: primitive.NewObjectID(), InboxActivityID: primitive.NewObjectID(), IsDirect: true, MediaType: vocab.MediaTypeMLS}
	require.Equal(t,
		[]int{realtime.TopicInboxActivity, realtime.TopicInboxActivity_DirectMessage, realtime.TopicInboxActivity_DirectMessage_MLS},
		realtimeTopics(t, mls))
}

// TestInbox_RealtimeLabels confirms that every topic, the main Inbox topic included, carries the
// stored rule labels, as every inbox collection serves them.
func TestInbox_RealtimeLabels(t *testing.T) {

	mls := model.NewInboxActivity()
	mls.UserID = primitive.NewObjectID()
	mls.MediaType = vocab.MediaTypeMLS
	mls.IsDirect = true
	mls.RawActivity = mapof.Any{"type": vocab.ActivityTypeCreate}
	mls.Disposition = model.RuleDisposition{Action: model.RuleActionBlock, Tier: model.RuleOriginUser}

	argsList := inboxRealtimeArgs("https://example.com", &mls)
	require.Len(t, argsList, 3)

	for _, args := range argsList {
		require.Contains(t, args.GetString("data"), model.PropertyEmissaryLabels, "topic %d", args.GetInt("topic"))
	}

	// A clean public activity carries no labels
	public := model.NewInboxActivity()
	public.IsPublic = true
	public.RawActivity = mapof.Any{"type": vocab.ActivityTypeCreate}

	argsList = inboxRealtimeArgs("https://example.com", &public)
	require.Len(t, argsList, 1)
	require.NotContains(t, argsList[0].GetString("data"), model.PropertyEmissaryLabels)
}

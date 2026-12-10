package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/realtime"
	"github.com/benpate/hannibal/vocab"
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
// generic Inbox topic, non-public activities add the DirectMessage topic, and MLS messages add
// the MLS topic on top of both.
func TestInbox_RealtimeTopics(t *testing.T) {

	public := model.InboxActivity{UserID: primitive.NewObjectID(), InboxActivityID: primitive.NewObjectID(), IsPublic: true}
	require.Equal(t, []int{realtime.TopicInboxActivity}, realtimeTopics(t, public))

	directMessage := model.InboxActivity{UserID: primitive.NewObjectID(), InboxActivityID: primitive.NewObjectID(), IsPublic: false}
	require.Equal(t,
		[]int{realtime.TopicInboxActivity, realtime.TopicInboxActivity_DirectMessage},
		realtimeTopics(t, directMessage))

	mls := model.InboxActivity{UserID: primitive.NewObjectID(), InboxActivityID: primitive.NewObjectID(), IsPublic: false, MediaType: vocab.MediaTypeMLS}
	require.Equal(t,
		[]int{realtime.TopicInboxActivity, realtime.TopicInboxActivity_DirectMessage, realtime.TopicInboxActivity_DirectMessage_MLS},
		realtimeTopics(t, mls))
}

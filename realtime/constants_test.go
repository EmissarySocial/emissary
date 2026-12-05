package realtime

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestTopics_Values pins the numeric value of every topic
func TestTopics_Values(t *testing.T) {
	require.Equal(t, 0, TopicAll)
	require.Equal(t, 1, TopicUpdated)
	require.Equal(t, 2, TopicChildUpdated)
	require.Equal(t, 3, TopicNewReplies)
	require.Equal(t, 4, TopicImportProgress)
	require.Equal(t, 5, TopicInboxActivity)
	require.Equal(t, 6, TopicInboxActivity_DirectMessage)
	require.Equal(t, 7, TopicInboxActivity_DirectMessage_MLS)
	require.Equal(t, 8, TopicFollowingUpdated)
	require.Equal(t, 9, TopicNotification)
	require.Equal(t, 10, TopicStreamSourceUpdated)
	require.Equal(t, 11, TopicNewsItem)
	require.Equal(t, 12, TopicDirectMessageSent)
}

// TestTopics_Distinct confirms no two topics share a value, so a subscription never receives another topic
func TestTopics_Distinct(t *testing.T) {

	topics := []int{
		TopicAll, TopicUpdated, TopicChildUpdated, TopicNewReplies, TopicImportProgress,
		TopicFollowingUpdated, TopicInboxActivity, TopicInboxActivity_DirectMessage,
		TopicInboxActivity_DirectMessage_MLS, TopicNotification, TopicStreamSourceUpdated,
		TopicNewsItem, TopicDirectMessageSent,
	}

	seen := make(map[int]bool, len(topics))

	for _, topic := range topics {
		require.False(t, seen[topic], "topic %d is defined twice", topic)
		seen[topic] = true
	}
}

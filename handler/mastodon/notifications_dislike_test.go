package mastodon

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
)

// TestHasMastodonType hides a DISLIKE, which has no Mastodon type, and shows every other kind
func TestHasMastodonType(t *testing.T) {

	for _, notificationType := range []string{
		model.NotificationTypeDirect, model.NotificationTypeMention, model.NotificationTypeReply,
		model.NotificationTypeLike, model.NotificationTypeAnnounce, model.NotificationTypeQuote, model.NotificationTypeFollow,
	} {
		notification := model.NewNotification()
		notification.Type = notificationType
		require.True(t, notification.HasMastodonType(), notificationType)
		require.NotEmpty(t, notification.MastodonType(), "every shown kind has a Mastodon type: %s", notificationType)
	}

	dislike := model.NewNotification()
	dislike.Type = model.NotificationTypeDislike
	require.False(t, dislike.HasMastodonType())
	require.Empty(t, dislike.MastodonType(), "a DISLIKE has no Mastodon type, which is why it is hidden")
}

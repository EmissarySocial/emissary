package mastodon

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/toot/object"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestHomeMarker answers an empty marker for an empty feed, and the oldest unread item otherwise
func TestHomeMarker(t *testing.T) {

	t.Run("EmptyFeed", func(t *testing.T) {
		marker, err := homeMarker(func(*model.NewsItem) error { return derp.NotFound("test", "no messages") })
		require.NoError(t, err)
		require.Equal(t, object.Marker{}, marker)
	})

	t.Run("DatabaseDown", func(t *testing.T) {
		_, err := homeMarker(func(*model.NewsItem) error { return derp.Internal("test", "database down") })
		require.Error(t, err)
	})

	t.Run("OldestUnread", func(t *testing.T) {
		newsItemID := primitive.NewObjectID()

		marker, err := homeMarker(func(message *model.NewsItem) error {
			message.NewsItemID = newsItemID
			message.Revision = 3
			return nil
		})

		require.NoError(t, err)
		require.Equal(t, newsItemID.Hex(), marker.LastReadID)
		require.Equal(t, 3, marker.Version)
	})
}

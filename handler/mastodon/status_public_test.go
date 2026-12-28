package mastodon

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/toot/object"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestLoadPublicStream_NotAStreamID confirms an anonymous caller is refused, as "not found", before any lookup
func TestLoadPublicStream_NotAStreamID(t *testing.T) {

	tests := []struct {
		name string
		id   string
	}{
		{"empty", ""},
		{"word", "nope"},
		{"permalink", "https://example.com/6b1dfc52733de020cc818cdf"},
		{"remote status ID", model.EncodeRemoteStatusID("https://example.com/@someone/123")},
		{"too short", "6b1dfc52733de020cc818cd"},
		{"too long", "6b1dfc52733de020cc818cdf0"},
		{"not hex", "6b1dfc52733de020cc818cdz"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {

			// A nil factory proves the ID is rejected before the database is reached
			stream := model.NewStream()
			err := loadPublicStream(nil, nil, test.id, &stream, "test")

			require.Error(t, err)
			require.True(t, derp.IsNotFound(err), "the refusal must be Not Found, so nothing is revealed")
		})
	}
}

// TestMarkReacted_Anonymous confirms an anonymous caller is shown no reactions, without a lookup
func TestMarkReacted_Anonymous(t *testing.T) {

	statuses := []object.Status{{URI: "https://example.com/1"}}

	// A nil factory would panic if the lookup ran, and a zero userId would match every remote reactor
	markReacted(nil, nil, primitive.NilObjectID, statuses)

	require.False(t, statuses[0].Favourited)
	require.False(t, statuses[0].Reblogged)
}

// TestMarkBookmarked_Anonymous confirms an anonymous caller is shown no bookmarks, without a lookup
func TestMarkBookmarked_Anonymous(t *testing.T) {

	statuses := []object.Status{{URI: "https://example.com/1"}}

	markBookmarked(nil, nil, primitive.NilObjectID, statuses)

	require.False(t, statuses[0].Bookmarked)
}

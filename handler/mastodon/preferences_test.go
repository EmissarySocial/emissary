package mastodon

import (
	"encoding/json"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestGetPreferences confirms every caller gets the same fixed preferences
func TestGetPreferences(t *testing.T) {

	// The handler never reads its factory, so none is needed
	handler := GetPreferences(nil)

	want := object.Preferences{
		PostingDefaultVisibility: "public",
		PostingDefaultSensitive:  false,
		PostingDefaultLanguage:   "",
		ReadingExpandMedia:       "default",
		ReadingExpandSpoilers:    false,
	}

	anonymous, err := handler(model.Authorization{}, txn.GetPreferences{})
	require.NoError(t, err)
	require.Equal(t, want, anonymous)

	signedIn, err := handler(model.Authorization{UserID: primitive.NewObjectID(), DomainOwner: true}, txn.GetPreferences{})
	require.NoError(t, err)
	require.Equal(t, want, signedIn)
}

// TestGetPreferences_JSON confirms the keys that apps read
func TestGetPreferences_JSON(t *testing.T) {

	preferences, err := GetPreferences(nil)(model.Authorization{}, txn.GetPreferences{})
	require.NoError(t, err)

	encoded, err := json.Marshal(preferences)
	require.NoError(t, err)

	var decoded map[string]any
	require.NoError(t, json.Unmarshal(encoded, &decoded))

	require.Equal(t, "public", decoded["posting:default:visibility"])
	require.Equal(t, false, decoded["posting:default:sensitive"])
	require.Equal(t, "default", decoded["reading:expand:media"])
	require.Equal(t, false, decoded["reading:expand:spoilers"])
}

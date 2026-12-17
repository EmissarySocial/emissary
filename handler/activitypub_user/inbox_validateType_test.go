package activitypub_user

import (
	"testing"

	"github.com/benpate/derp"
	"github.com/benpate/hannibal/streams"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// TestInboxValidateActivity_RequiresType refuses an activity with no type, or an empty one, before any lookup
func TestInboxValidateActivity_RequiresType(t *testing.T) {

	for name, activity := range map[string]mapof.Any{
		"missing": {"id": "https://remote.example/activities/1", "actor": "https://remote.example/users/ann"},
		"empty":   {"id": "https://remote.example/activities/2", "actor": "https://remote.example/users/ann", "type": ""},
	} {
		_, err := inbox_ValidateActivity(Context{}, streams.NewDocument(activity))
		require.Error(t, err, name)
		require.Equal(t, 400, derp.ErrorCode(err), name)
	}
}

package mastodon

import (
	"net/http"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/toot"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
)

// TestScheduledStatuses confirms there are never any scheduled posts: an empty list, and a 404 for any one
func TestScheduledStatuses(t *testing.T) {

	// None of these handlers reads the server factory, so nil is enough
	auth := model.Authorization{}

	t.Run("the list is empty and has no paging cursors", func(t *testing.T) {
		statuses, pageInfo, err := GetScheduledStatuses(nil)(auth, txn.GetScheduledStatuses{Host: "anything.example", Limit: 40, MaxID: "9"})
		require.NoError(t, err)
		require.Equal(t, []object.ScheduledStatus{}, statuses)
		require.Equal(t, toot.PageInfo{}, pageInfo)
	})

	t.Run("reading one is a 404", func(t *testing.T) {
		status, err := GetScheduledStatus(nil)(auth, txn.GetScheduledStatus{ID: "1"})
		require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))
		require.Equal(t, "handler.mastodon.GetScheduledStatus", derp.Location(err))
		require.Equal(t, "Scheduled post not found", derp.Message(err))
		require.Equal(t, object.ScheduledStatus{}, status)
	})

	t.Run("changing one is a 404", func(t *testing.T) {
		status, err := PutScheduledStatus(nil)(auth, txn.PutScheduledStatus{ID: "1"})
		require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))
		require.Equal(t, "handler.mastodon.PutScheduledStatus", derp.Location(err))
		require.Equal(t, object.ScheduledStatus{}, status)
	})

	t.Run("removing one is a 404", func(t *testing.T) {
		_, err := DeleteScheduledStatus(nil)(auth, txn.DeleteScheduledStatus{ID: ""})
		require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))
		require.Equal(t, "handler.mastodon.DeleteScheduledStatus", derp.Location(err))
	})
}

package mastodon

import (
	"errors"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
)

// TestRemoveFollower sends the Reject before deleting, and keeps the Follower when the Reject fails
func TestRemoveFollower(t *testing.T) {

	run := func(method string, rejectErr error) ([]string, error) {
		steps := []string{}
		follower := model.NewFollower()
		follower.Method = method

		err := removeFollower(&follower,
			func() error { steps = append(steps, "reject"); return rejectErr },
			func() error { steps = append(steps, "delete"); return nil },
		)
		return steps, err
	}

	t.Run("ActivityPub", func(t *testing.T) {
		steps, err := run(model.FollowerMethodActivityPub, nil)
		require.NoError(t, err)
		require.Equal(t, []string{"reject", "delete"}, steps)
	})

	t.Run("RejectFails", func(t *testing.T) {
		steps, err := run(model.FollowerMethodActivityPub, errors.New("outbox down"))
		require.Error(t, err)
		require.Equal(t, []string{"reject"}, steps, "the Follower is kept for a retry")
	})

	t.Run("NotActivityPub", func(t *testing.T) {
		steps, err := run(model.FollowerMethodEmail, nil)
		require.NoError(t, err)
		require.Equal(t, []string{"delete"}, steps)
	})
}

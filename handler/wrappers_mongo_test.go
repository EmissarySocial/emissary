package handler

import (
	"net/http"
	"testing"

	"github.com/EmissarySocial/emissary/build"
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
	"github.com/benpate/steranko"
	"github.com/stretchr/testify/require"
)

// TestRunInTransaction confirms that a handler's writes are kept only when it succeeds, and that a
// refused form is still answered with its message
func TestRunInTransaction(t *testing.T) {

	factory, session := newSetupUsersFactory(t)

	// run posts to a handler that saves one Group, and then returns the provided error
	run := func(t *testing.T, result error) (status int, body string, stored int64, err error) {
		t.Helper()

		group := model.NewGroup()
		group.Label = "Written first"
		ctx, recorder := hndContext(http.MethodPost, "/", "", "")

		err = runInTransaction(ctx, factory, func(_ *steranko.Context, _ *service.Factory, session data.Session) error {
			if err := session.Collection("Group").Save(&group, "test"); err != nil {
				return err
			}
			return result
		})

		stored, countErr := session.Collection("Group").Count(exp.Equal("_id", group.GroupID))
		require.NoError(t, countErr)
		return recorder.Code, recorder.Body.String(), stored, err
	}

	t.Run("success commits", func(t *testing.T) {
		_, body, stored, err := run(t, nil)
		require.NoError(t, err)
		require.Empty(t, body)
		require.EqualValues(t, 1, stored)
	})

	t.Run("a refused form rolls back, and shows its message", func(t *testing.T) {
		refusal := build.NewInlineError(derp.Validation("Label is too long"))
		status, body, stored, err := run(t, derp.Wrap(refusal, "test", "Building page"))
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, status)
		require.Contains(t, body, "Label is too long")
		require.Zero(t, stored)
	})

	t.Run("any other error rolls back, and is returned", func(t *testing.T) {
		_, body, stored, err := run(t, derp.Forbidden("test", "Not yours"))
		require.True(t, derp.IsForbidden(err))
		require.Empty(t, body)
		require.Zero(t, stored)
	})
}

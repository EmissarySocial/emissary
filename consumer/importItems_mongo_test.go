package consumer

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/require"
)

// TestImportItems_WithoutToken confirms that an Import with no token fails only while it is still
// importing, and that a stale task for a finished move leaves it DONE
func TestImportItems_WithoutToken(t *testing.T) {

	// Step 1: A throwaway domain, and a User who owns its Imports
	fixture := newDeleteFixture(t)
	user := model.NewUser()

	// Step 2: Run the task for an Import in the given state, with no token, and reload it
	run := func(stateID string) (queue.Result, model.Import) {

		record := model.NewImport()
		record.UserID = user.UserID
		record.StateID = stateID
		record.Message = "Unchanged"
		fixture.save(t, "Import", &record)

		result := ImportItems(fixture.factory, fixture.session, &user, &record, mapof.Any{})

		reloaded := model.NewImport()
		require.NoError(t, fixture.factory.Import().LoadByID(fixture.session, user.UserID, record.ImportID, &reloaded))

		return result, reloaded
	}

	// Step 3: A finished move stays finished, and the stale task ends quietly
	result, record := run(model.ImportStateDone)
	require.Equal(t, queue.ResultStatusSuccess, result.Status)
	require.Equal(t, model.ImportStateDone, record.StateID, "a finished move is not turned into an error")
	require.Equal(t, "Unchanged", record.Message)

	// Step 4: A running Import with no token is an error the User must see
	result, record = run(model.ImportStateImporting)
	require.Equal(t, queue.ResultStatusFailure, result.Status)
	require.Equal(t, model.ImportStateImportError, record.StateID)

	// Done means done
}

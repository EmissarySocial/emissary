package consumer

import (
	"testing"

	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/require"
)

// TestPreProcessor_ImportItems gives the import task its stored, low priority, so it is written to the
// database rather than run from memory
func TestPreProcessor_ImportItems(t *testing.T) {

	task := queue.Task{Name: TaskImportItems, Priority: -1}

	require.NoError(t, PreProcessor(&task))
	require.Equal(t, 64, task.Priority)
}

// TestPreProcessor_KeepsAChosenPriority leaves a priority the publisher already chose
func TestPreProcessor_KeepsAChosenPriority(t *testing.T) {

	task := queue.Task{Name: TaskImportItems, Priority: 8}

	require.NoError(t, PreProcessor(&task))
	require.Equal(t, 8, task.Priority)
}

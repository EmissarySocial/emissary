package consumer

import (
	"testing"

	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/require"
)

// TestStarterPackTasks_MalformedArguments confirms that an unusable argument is a permanent failure.
// The empty factory is the proof that the guard runs before anything is loaded.
func TestStarterPackTasks_MalformedArguments(t *testing.T) {

	result := SyncStarterPack(&service.Factory{}, mapof.Any{"starterPackId": "not-an-id"})
	require.Equal(t, queue.ResultStatusFailure, result.Status)

	_, _, err := followStarterPackAccountArgs(mapof.Any{"userId": "not-an-id", "actorId": "https://djs.social/users/a"})
	require.Error(t, err)

	_, _, err = followStarterPackAccountArgs(mapof.Any{"userId": "62f8f1d4d7f1c8e6b4a1c2d3"})
	require.Error(t, err)

	userID, actorID, err := followStarterPackAccountArgs(mapof.Any{"userId": "62f8f1d4d7f1c8e6b4a1c2d3", "actorId": "https://djs.social/users/a"})
	require.NoError(t, err)
	require.Equal(t, "62f8f1d4d7f1c8e6b4a1c2d3", userID.Hex())
	require.Equal(t, "https://djs.social/users/a", actorID)
}

// TestStarterPackTasks_AreRegistered confirms that each task reaches a handler.  A name that falls
// through the switch returns Ignored, and nothing is synced or followed.
func TestStarterPackTasks_AreRegistered(t *testing.T) {

	for _, name := range []string{service.TaskSyncStarterPack, service.TaskFollowStarterPackAccount, "SyncStarterPacks"} {
		task := queue.Task{Name: name, Arguments: mapof.Any{"hostname": "example.com"}}
		result := New(unresolvableFactory{}).Run(task)
		require.NotEqual(t, queue.ResultStatusIgnored, result.Status, "task %q reaches no handler", name)
	}
}

// TestStarterPackTasks_Priority confirms that the tasks a person is waiting on run promptly
func TestStarterPackTasks_Priority(t *testing.T) {

	for _, name := range []string{service.TaskSyncStarterPack, service.TaskFollowStarterPackAccount} {
		task := queue.Task{Name: name, Priority: -1}
		require.NoError(t, PreProcessor(&task))
		require.Equal(t, 16, task.Priority, "task %q", name)
	}
}

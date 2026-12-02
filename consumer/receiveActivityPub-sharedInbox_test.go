package consumer

import (
	"testing"

	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/require"
)

// TestReceiveActivityPubSharedInbox_Priority confirms that a relayed activity runs behind
// deliveries, at a priority that keeps it in the database
func TestReceiveActivityPubSharedInbox_Priority(t *testing.T) {

	task := queue.NewTask(service.TaskReceiveSharedInbox, mapof.NewAny())
	require.Equal(t, "ReceiveActivityPub-SharedInbox", task.Name)
	require.Equal(t, -1, task.Priority)

	require.NoError(t, PreProcessor(&task))

	// RULE: Assert the EXACT value.  A name that matches no case leaves Priority at the -1 sentinel.
	require.Equal(t, 512, task.Priority)
}

// TestReceiveActivityPubSharedInbox_Stub confirms that the stub finishes every task, so nothing
// a relay sends is retried or left in the queue
func TestReceiveActivityPubSharedInbox_Stub(t *testing.T) {

	args := mapof.Any{
		"hostname": "example.com",
		"sender":   "https://relay.example/actor",
		"activity": map[string]any{"type": "Create"},
	}

	require.Equal(t, queue.Success(), ReceiveActivityPubSharedInbox(nil, nil, args))
	require.Equal(t, queue.Success(), ReceiveActivityPubSharedInbox(nil, nil, nil))
}

package consumer

import (
	"testing"

	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// searchIndexTaskNames lists every search index task, with the argument that names its object
var searchIndexTaskNames = map[string]string{
	service.TaskSearchIndexUser:        "userId",
	service.TaskSearchIndexStream:      "streamId",
	service.TaskSearchIndexRemove:      "objectId",
	service.TaskSearchIndexUserStreams: "userId",
	service.TaskSearchIndexRebuild:     "",
}

// TestSearchIndex_Priority confirms that every search index task waits in storage, where a
// restart cannot lose it
func TestSearchIndex_Priority(t *testing.T) {

	for name := range searchIndexTaskNames {

		task := queue.NewTask(name, mapof.NewAny())
		require.NoError(t, PreProcessor(&task))

		// RULE: Assert the EXACT value.  A name that matches no case leaves Priority at the -1 sentinel.
		require.Equal(t, 64, task.Priority, name)
	}
}

// TestSearchIndex_Dispatched confirms that the consumer claims every search index task.  The
// hostname is unknown, so a claimed task stops in WithFactory with a retryable error.
func TestSearchIndex_Dispatched(t *testing.T) {

	for name, argument := range searchIndexTaskNames {

		arguments := mapof.Any{"hostname": "example.com"}

		if argument != "" {
			arguments[argument] = "62f8f1d4d7f1c8e6b4a1c2d4"
		}

		result := New(unresolvableFactory{}).Run(queue.Task{Name: name, Arguments: arguments})
		require.Equal(t, queue.ResultStatusError, result.Status, name)
	}
}

// TestSearchIndex_MalformedID confirms that an unparseable identifier is a permanent failure
func TestSearchIndex_MalformedID(t *testing.T) {

	result := searchIndexObject(mapof.Any{"userId": "not-an-id"}, "userId", "test", func(_ primitive.ObjectID) error {
		t.Fatal("the index function must not run")
		return nil
	})

	require.Equal(t, queue.ResultStatusFailure, result.Status)
}

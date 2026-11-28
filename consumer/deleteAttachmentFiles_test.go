package consumer

import (
	"testing"

	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/require"
)

// deleteAttachmentFilesTask returns a well-formed DeleteAttachmentFiles task
func deleteAttachmentFilesTask() queue.Task {
	return queue.Task{
		Name: service.TaskDeleteAttachmentFiles,
		Arguments: mapof.Any{
			"hostname":     "example.com",
			"attachmentId": "62f8f1d4d7f1c8e6b4a1c2d4",
		},
	}
}

// TestDeleteAttachmentFiles_MalformedID confirms that an unparseable identifier is a permanent
// failure.  The nil factory is the proof that the guard runs before anything is loaded.
func TestDeleteAttachmentFiles_MalformedID(t *testing.T) {

	for _, token := range []string{"", "not-an-id", "62f8f1d4d7f1c8e6b4a1c2d", "../../etc/passwd"} {

		args := deleteAttachmentFilesTask().Arguments
		args["attachmentId"] = token

		result := DeleteAttachmentFiles(nil, args)
		require.Equal(t, queue.ResultStatusFailure, result.Status, "attachmentId %q", token)
	}
}

// TestDeleteAttachmentFiles_IsRegistered confirms that the task reaches a handler.  A name that
// falls through the switch returns Ignored, and the files are never removed.
func TestDeleteAttachmentFiles_IsRegistered(t *testing.T) {

	result := New(unresolvableFactory{}).Run(deleteAttachmentFilesTask())

	require.NotEqual(t, queue.ResultStatusIgnored, result.Status, "the task reaches no handler")
	require.Equal(t, queue.ResultStatusError, result.Status, "an unknown hostname may become known later")
}

// TestDeleteAttachmentFiles_Priority confirms that the task is given a priority that keeps it in
// the database
func TestDeleteAttachmentFiles_Priority(t *testing.T) {

	task := deleteAttachmentFilesTask()
	task.Priority = -1

	require.NoError(t, PreProcessor(&task))

	// RULE: Assert the EXACT value.  A name that matches no case leaves Priority at the -1 sentinel.
	require.Equal(t, 512, task.Priority)
}

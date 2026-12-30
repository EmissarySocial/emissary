package consumer

import (
	"testing"
	"time"

	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/require"
)

// TestCrawlDownReplyTree_DepthCap confirms that a task stored by an older version, at or past
// maxCrawlDepth, ends before it touches the factory (nil here proves it)
func TestCrawlDownReplyTree_DepthCap(t *testing.T) {

	// A task exactly at the cap stops without any I/O.
	result := CrawlDownReplyTree(nil, mapof.Any{
		"url":   "https://example.com/note/1",
		"depth": maxCrawlDepth,
	})

	require.Equal(t, queue.ResultStatusSuccess, result.Status)
	require.NoError(t, result.Error)

	// A task past the cap (defensive: should never be produced) also stops.
	result = CrawlDownReplyTree(nil, mapof.Any{
		"url":   "https://example.com/note/1",
		"depth": maxCrawlDepth + 1,
	})

	require.Equal(t, queue.ResultStatusSuccess, result.Status)
	require.NoError(t, result.Error)
}

// argumentConsumer is a queue.Consumer that changes its task's arguments, and asks to run again
type argumentConsumer struct {
	hndRecorder
	received chan int
}

// Run counts down from the task's "pauses", and ends the task at zero. Implements the queue.Consumer interface.
func (consumer *argumentConsumer) Run(task queue.Task) queue.Result {

	pauses := task.Arguments.GetInt("pauses")
	consumer.received <- pauses

	if pauses == 0 {
		return queue.Success()
	}

	task.Arguments["pauses"] = pauses - 1
	return queue.Requeue(0)
}

// TestCrawlDownReplyTree_RequeueKeepsArguments pins the queue behavior that a crawl rests on: a task
// that changes its arguments and asks to run again is given the changed arguments
func TestCrawlDownReplyTree_RequeueKeepsArguments(t *testing.T) {

	consumer := &argumentConsumer{received: make(chan int, 8)}
	taskQueue := queue.New(queue.WithConsumers(consumer), queue.WithWorkerCount(1))
	taskQueue.Start()
	t.Cleanup(taskQueue.Stop)

	require.NoError(t, taskQueue.Publish(queue.NewTask("CrawlDownReplyTree", mapof.Any{"pauses": 2})))

	for _, expected := range []int{2, 1, 0} {
		select {
		case pauses := <-consumer.received:
			require.Equal(t, expected, pauses)
		case <-time.After(5 * time.Second):
			t.Fatal("the task did not run again")
		}
	}
}

package service

import (
	"context"
	"testing"

	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// svcaPlainSession is a svcaSession outside a transaction, so its context carries no post-commit spool
type svcaPlainSession struct {
	svcaSession
}

// Context returns the context of the real session, without the spool
func (session svcaPlainSession) Context() context.Context {
	return session.Session.Context()
}

// TestUser_QueueRecount_InTransaction confirms that every recount of one User merges into one task,
// which waits for the commit and touches no record
func TestUser_QueueRecount_InTransaction(t *testing.T) {

	test := newSvcaUserTest(t)
	test.service.hostname = "example.com"
	sarah := primitive.NewObjectID()
	kyle := primitive.NewObjectID()

	// Nothing may be read or written before the commit
	test.session.failAll("Follower").failAll("Following").failAll("Rule").failAll("User")

	for range 3 {
		test.service.QueueRecount(test.session, sarah)
		test.service.QueueRecount(test.session, kyle)
	}

	tasks := test.session.drainTasks()
	require.Len(t, tasks, 2)

	for index, userID := range []primitive.ObjectID{sarah, kyle} {
		require.Equal(t, TaskRecountUser, tasks[index].Name)
		require.Equal(t, mapof.Any{"hostname": "example.com", "userId": userID.Hex()}, tasks[index].Arguments)
		require.Equal(t, RecountUserSignature(userID), tasks[index].Signature)
	}
}

// TestUser_QueueRecount_OutsideTransaction confirms that a recount reaches the queue right away when
// there is no transaction to wait for
func TestUser_QueueRecount_OutsideTransaction(t *testing.T) {

	userID := primitive.NewObjectID()
	storage := &recordingStorage{}
	service := User{hostname: "example.com", queue: queue.New(queue.WithStorage(storage))}
	session := svcaPlainSession{svcaMemory(t)}

	service.QueueRecount(session, userID)

	require.Len(t, storage.tasks, 1)
	require.Equal(t, TaskRecountUser, storage.tasks[0].Name)
	require.Equal(t, RecountUserSignature(userID), storage.tasks[0].Signature)
	require.Empty(t, session.taskNames())
}

// TestUser_QueueRecount_ZeroID confirms that the zero UserID, which names the domain, queues nothing,
// even for a service that is not wired
func TestUser_QueueRecount_ZeroID(t *testing.T) {
	(&User{}).QueueRecount(unreadableSession{}, primitive.NilObjectID)
}

// recordingStorage is a queue.Storage that remembers the tasks it is given
type recordingStorage struct {
	tasks []queue.Task
}

// GetTasks implements the queue.Storage interface, and returns no work
func (storage *recordingStorage) GetTasks() ([]queue.Task, error) { return nil, nil }

// SaveTask implements the queue.Storage interface
func (storage *recordingStorage) SaveTask(task queue.Task) error {
	storage.tasks = append(storage.tasks, task)
	return nil
}

// DeleteTask implements the queue.Storage interface
func (storage *recordingStorage) DeleteTask(string) error { return nil }

// DeleteTaskBySignature implements the queue.Storage interface
func (storage *recordingStorage) DeleteTaskBySignature(string) error { return nil }

// LogFailure implements the queue.Storage interface
func (storage *recordingStorage) LogFailure(queue.Task) error { return nil }

// TestUser_Recount_DatabaseErrors verifies that each failure inside Recount is wrapped and returned
func TestUser_Recount_DatabaseErrors(t *testing.T) {

	test := newSvcaUserTest(t)
	user := test.save(t, "sarah", nil)

	for _, collection := range []string{"Follower", "Following", "Rule"} {
		t.Run(collection, func(t *testing.T) {
			test.session.fail(collection + ".Count")
			defer test.session.heal()
			err := test.service.Recount(test.session, user.UserID)
			svcaRequireFault(t, err)
			require.Equal(t, "service.User.Recount", derp.Location(err))
		})
	}

	t.Run("a database that is not MongoDB", func(t *testing.T) {
		require.Error(t, test.service.Recount(svcaMemory(t), user.UserID))
	})
}

package consumer

import (
	"context"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/secretcheck"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
	"github.com/stretchr/testify/require"
)

// fakeTransaction returns a transaction function that runs the callback once, and then
// reports commitErr if the callback itself succeeded
func fakeTransaction(commitErr error) func(context.Context, data.TransactionCallbackFunc) (any, error) {

	return func(_ context.Context, callback data.TransactionCallbackFunc) (any, error) {

		result, err := callback(emptySession{})

		if err != nil {
			return result, err
		}

		return result, commitErr
	}
}

// TestImportLoadResult_MissingImportEndsQuietly confirms a task whose Import was undone succeeds, and is not retried
func TestImportLoadResult_MissingImportEndsQuietly(t *testing.T) {

	missing := derp.Wrap(derp.NotFound("test", "No Import"), "service.Import.Load", "Loading Import")

	result := importLoadResult(missing, "5e5e5e5e5e5e5e5e5e5e5e5e")

	require.Equal(t, queue.ResultStatusSuccess, result.Status)
	require.Nil(t, result.Error)
}

// TestImportLoadResult_OtherFailuresAreRetried confirms a database failure is still retried and reported
func TestImportLoadResult_OtherFailuresAreRetried(t *testing.T) {

	for _, failure := range []error{
		derp.Internal("test", "Database is unreachable"),
		derp.BadRequest("test", "Import token must be a valid ObjectID"),
	} {
		result := importLoadResult(failure, "5e5e5e5e5e5e5e5e5e5e5e5e")

		require.Equal(t, queue.ResultStatusError, result.Status)
		require.Error(t, result.Error)
		require.Equal(t, "consumer.importLoadResult", derp.Location(result.Error))
	}
}

// TestWithTransactionResult_FailureStaysAFailure confirms a permanent failure is not retried
func TestWithTransactionResult_FailureStaysAFailure(t *testing.T) {

	failure := derp.BadRequest("test", "Mailchimp refused this member")

	result := withTransactionResult(fakeTransaction(nil), func(data.Session) queue.Result {
		return queue.Failure(failure)
	})

	require.Equal(t, queue.ResultStatusFailure, result.Status)
	require.Equal(t, failure, result.Error)
}

// TestWithTransactionResult_ErrorStaysAnError confirms a retryable error is still retried
func TestWithTransactionResult_ErrorStaysAnError(t *testing.T) {

	transient := derp.BadGateway("test", "Mailchimp is unreachable")

	result := withTransactionResult(fakeTransaction(nil), func(data.Session) queue.Result {
		return queue.Error(transient)
	})

	require.Equal(t, queue.ResultStatusError, result.Status)
	require.Equal(t, transient, result.Error)
}

// TestWithTransactionResult_SuccessAndRequeuePassThrough confirms results without an error are untouched
func TestWithTransactionResult_SuccessAndRequeuePassThrough(t *testing.T) {

	success := withTransactionResult(fakeTransaction(nil), func(data.Session) queue.Result {
		return queue.Success()
	})

	require.Equal(t, queue.ResultStatusSuccess, success.Status)
	require.Nil(t, success.Error)

	requeue := withTransactionResult(fakeTransaction(nil), func(data.Session) queue.Result {
		return queue.Requeue(time.Minute)
	})

	require.Equal(t, queue.ResultStatusRequeue, requeue.Status)
	require.Equal(t, time.Minute, requeue.Delay)
}

// TestWithTransactionResult_FailedCommitIsRetried confirms a success the database did not keep is retried
func TestWithTransactionResult_FailedCommitIsRetried(t *testing.T) {

	result := withTransactionResult(fakeTransaction(derp.Internal("test", "Commit failed")), func(data.Session) queue.Result {
		return queue.Success()
	})

	require.Equal(t, queue.ResultStatusError, result.Status)
	require.Error(t, result.Error)
}

// TestWithTransactionResult_UnstartedTransactionIsRetried confirms a transaction that never ran the handler is retried
func TestWithTransactionResult_UnstartedTransactionIsRetried(t *testing.T) {

	unstarted := func(context.Context, data.TransactionCallbackFunc) (any, error) {
		return nil, derp.Internal("test", "Starting database session")
	}

	called := false

	result := withTransactionResult(unstarted, func(data.Session) queue.Result {
		called = true
		return queue.Success()
	})

	require.False(t, called)
	require.Equal(t, queue.ResultStatusError, result.Status)
	require.Error(t, result.Error)
}

// TestWithTransactionResult_SilentUnstartedTransactionStillNamesItself confirms the retry carries a real error
func TestWithTransactionResult_SilentUnstartedTransactionStillNamesItself(t *testing.T) {

	silent := func(context.Context, data.TransactionCallbackFunc) (any, error) {
		return nil, nil
	}

	result := withTransactionResult(silent, func(data.Session) queue.Result {
		return queue.Success()
	})

	require.Equal(t, queue.ResultStatusError, result.Status)
	require.NotZero(t, derp.ErrorCode(result.Error), "a code-0 error is the derp.Wrap(nil) signature")
}

// TestWithTransactionResult_LastAttemptWins confirms a callback the driver retries reports its final attempt
func TestWithTransactionResult_LastAttemptWins(t *testing.T) {

	// The mongo driver re-runs the callback on a transient transaction error
	retrying := func(_ context.Context, callback data.TransactionCallbackFunc) (any, error) {
		_, _ = callback(emptySession{})
		return callback(emptySession{})
	}

	attempt := 0

	result := withTransactionResult(retrying, func(data.Session) queue.Result {
		attempt++

		if attempt == 1 {
			return queue.Error(derp.Internal("test", "Transient"))
		}

		return queue.Success()
	})

	require.Equal(t, 2, attempt)
	require.Equal(t, queue.ResultStatusSuccess, result.Status)
	require.Nil(t, result.Error)
}

// failingServerFactory is a ServerFactory whose every hostname lookup fails
type failingServerFactory struct {
	ServerFactory
}

// ByHostname reports that no Domain answers to the hostname
func (failingServerFactory) ByHostname(_ string) (*service.Factory, error) {
	return nil, derp.NotFound("test", "Unknown hostname")
}

// TestWithFactory_MissingHostnameOmitsArguments confirms a task with no hostname does not copy
// its arguments, which can hold a whole activity, into the stored error
func TestWithFactory_MissingHostnameOmitsArguments(t *testing.T) {

	const secret = "https://blind.example.com/users/hidden"

	args := mapof.Any{
		"body": mapof.Any{"bto": secret},
	}

	result := WithFactory(failingServerFactory{}, args, func(*service.Factory, mapof.Any) queue.Result {
		t.Fatal("handler must not run without a hostname")
		return queue.Success()
	})

	require.Equal(t, queue.ResultStatusFailure, result.Status)
	secretcheck.RequireAbsent(t, result.Error, secret)
}

// TestWithFactory_UnknownHostnameOmitsArguments confirms a failed Domain lookup names only the
// hostname, and not the task's other arguments
func TestWithFactory_UnknownHostnameOmitsArguments(t *testing.T) {

	const secret = "https://blind.example.com/users/hidden"

	args := mapof.Any{
		"hostname": "emissary.social",
		"body":     mapof.Any{"bcc": secret},
	}

	result := WithFactory(failingServerFactory{}, args, func(*service.Factory, mapof.Any) queue.Result {
		t.Fatal("handler must not run without a Factory")
		return queue.Success()
	})

	require.Equal(t, queue.ResultStatusError, result.Status)
	secretcheck.RequireAbsent(t, result.Error, secret)
}

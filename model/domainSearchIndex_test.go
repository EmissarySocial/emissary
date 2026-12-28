package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestDomainSearchIndex_PercentComplete confirms the progress shown to the admin, including the
// guarded division and a count that outgrows its total
func TestDomainSearchIndex_PercentComplete(t *testing.T) {

	require.Equal(t, 0, DomainSearchIndex{}.PercentComplete(), "no total is no progress")
	require.Equal(t, 25, DomainSearchIndex{StateID: DomainSearchIndexStateRunning, TotalItems: 40, CompleteItems: 10}.PercentComplete())
	require.Equal(t, 100, DomainSearchIndex{StateID: DomainSearchIndexStateRunning, TotalItems: 10, CompleteItems: 15}.PercentComplete(), "records added during the run")
	require.Equal(t, 100, DomainSearchIndex{StateID: DomainSearchIndexStateDone}.PercentComplete(), "a finished rebuild is whole")
}

// TestDomainSearchIndex_IsRunning confirms that only a RUNNING rebuild that is still reporting counts
func TestDomainSearchIndex_IsRunning(t *testing.T) {

	require.False(t, DomainSearchIndex{}.IsRunning(0))
	require.True(t, DomainSearchIndex{StateID: DomainSearchIndexStateRunning, HeartbeatDate: 500}.IsRunning(400))
	require.False(t, DomainSearchIndex{StateID: DomainSearchIndexStateRunning, HeartbeatDate: 300}.IsRunning(400), "a quiet rebuild has stopped")
	require.False(t, DomainSearchIndex{StateID: DomainSearchIndexStateDone, HeartbeatDate: 500}.IsRunning(400))
	require.False(t, DomainSearchIndex{StateID: DomainSearchIndexStateError, HeartbeatDate: 500}.IsRunning(400))
}

// TestUser_IsSearchable confirms that a User is searchable only while public, not deleted, and opted in
func TestUser_IsSearchable(t *testing.T) {

	user := NewUser()
	user.IsPublic = true
	user.IsIndexable.Set(true)
	require.True(t, user.IsSearchable())

	hidden := user
	hidden.IsPublic = false
	require.False(t, hidden.IsSearchable(), "a hidden profile is never searchable")

	optedOut := user
	optedOut.IsIndexable.Set(false)
	require.False(t, optedOut.IsSearchable())

	deleted := user
	deleted.DeleteDate = 100
	require.False(t, deleted.IsSearchable())
}

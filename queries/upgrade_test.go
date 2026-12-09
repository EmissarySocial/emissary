package queries

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestUpgradeMongoDB_UpToDateNeedsNoDatabase pins the ordering that makes every routine domain
// start cheap: the version check runs BEFORE the database is touched, so an already-upgraded
// domain costs nothing -- proven here by passing no database at all.
func TestUpgradeMongoDB_UpToDateNeedsNoDatabase(t *testing.T) {

	// A version far past the current target
	require.NoError(t, UpgradeMongoDB(context.Background(), nil, 999))
}

// TestUpgradeMongoDB_PendingUpgradeRequiresDatabase pins the guard on the other side: a domain
// that DOES need upgrades cannot proceed without a connection, and says so instead of panicking.
func TestUpgradeMongoDB_PendingUpgradeRequiresDatabase(t *testing.T) {
	require.Error(t, UpgradeMongoDB(context.Background(), nil, 0))
}

// TestCurrentDatabaseVersion verifies that the current version is the last upgrade slot, so a
// database stamped with it runs nothing and one stamped a version earlier still has work to do
func TestCurrentDatabaseVersion(t *testing.T) {

	current := CurrentDatabaseVersion()

	require.Equal(t, uint(len(upgradeFns)-1), current)
	require.NotNil(t, upgradeFns[current])
	require.NoError(t, UpgradeMongoDB(context.Background(), nil, current))
	require.Error(t, UpgradeMongoDB(context.Background(), nil, current-1))
}

package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/config"
	"github.com/stretchr/testify/require"
)

// TestFactory_Refresh_FailedConnectKeepsConfig leaves the old configuration in place when a new database cannot be reached
func TestFactory_Refresh_FailedConnectKeepsConfig(t *testing.T) {

	factory := Factory{}
	factory.config = config.Domain{Hostname: "old.example", ConnectString: "mongodb://old.example", DatabaseName: "old"}

	newConfig := config.Domain{Hostname: "new.example", ConnectString: "not-a-connect-string", DatabaseName: "new"}

	require.Error(t, factory.Refresh(newConfig, nil, nil))
	require.Equal(t, "old.example", factory.config.Hostname, "the failed configuration is not applied")
	require.Equal(t, "mongodb://old.example", factory.config.ConnectString)

	// The same configuration is still seen as a change, so the next Refresh tries again
	require.True(t, factory.dbConfigChanged(newConfig))
}

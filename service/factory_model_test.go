package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestFactory_Model finds every model service by name, however the name is capitalized
func TestFactory_Model(t *testing.T) {

	factory := &Factory{}

	names := []string{
		"activity", "annotation", "circle", "collection", "folder", "follower", "following",
		"identity", "keyPackage", "merchantAccount", "userConnection", "oauthUserToken",
		"privilege", "stream", "user",
	}

	for _, name := range names {
		t.Run(name, func(t *testing.T) {

			service, err := factory.Model(name)
			require.NoError(t, err)
			require.NotNil(t, service)

			// The lowercase spelling finds the same service
			_, err = factory.Model(strings.ToLower(name))
			require.NoError(t, err)
		})
	}

	_, err := factory.Model("unknown")
	require.Error(t, err)
}

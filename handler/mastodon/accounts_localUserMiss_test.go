package mastodon

import (
	"testing"

	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
)

// TestLocalUserMiss treats only "not found" as a miss, and returns a real failure as itself
func TestLocalUserMiss(t *testing.T) {

	require.NoError(t, localUserMiss(nil))
	require.NoError(t, localUserMiss(derp.NotFound("test", "No such User")))

	failure := derp.Internal("test", "Database unreachable")
	require.Equal(t, failure, localUserMiss(failure), "a database failure is not 'not a local account'")
}

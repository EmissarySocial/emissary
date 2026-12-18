package mastodon

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestAtoiOrZero reads a count, and reads anything that is not a sensible count as 0
func TestAtoiOrZero(t *testing.T) {

	require.Equal(t, 42, atoiOrZero("42"))
	require.Equal(t, 0, atoiOrZero("0"))
	require.Equal(t, 0, atoiOrZero(""))
	require.Equal(t, 0, atoiOrZero("lots"))
	require.Equal(t, 0, atoiOrZero("99999999999999999999"), "an out-of-range count must not become MaxInt")
	require.Equal(t, 0, atoiOrZero("-5"), "a count is never negative")
}

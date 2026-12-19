package ascache

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestNewLoadConfig_NilOption skips a nil LoadOption, instead of calling it and panicking
func TestNewLoadConfig_NilOption(t *testing.T) {

	var missing LoadOption

	var config LoadConfig
	require.NotPanics(t, func() {
		config = NewLoadConfig(missing, WithFetchTimeout(time.Second), nil, "not an option")
	})

	// The real option around it still applies
	require.Equal(t, time.Second, config.fetchTimeout)
	require.Equal(t, CacheModeReadWrite, config.mode)
}

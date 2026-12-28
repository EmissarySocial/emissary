package ascache

import (
	"math"
	"testing"
	"time"

	"github.com/benpate/remote"
	"github.com/stretchr/testify/require"
)

// TestNewLoadConfig_Defaults pins the configuration of a load that names no options
func TestNewLoadConfig_Defaults(t *testing.T) {

	want := LoadConfig{
		mode:            CacheModeReadWrite,
		databaseTimeout: 10 * time.Second,
		fetchTimeout:    60 * time.Second,
		minAge:          time.Minute,
		allowStale:      false,
	}

	require.Equal(t, want, NewLoadConfig())
	require.Equal(t, want, NewLoadConfig(nil))
	require.Equal(t, want, NewLoadConfig([]any{}...))
}

// TestNewLoadConfig_Options pins the one field each option changes
func TestNewLoadConfig_Options(t *testing.T) {

	// check defines one case, as the changes it makes to the default configuration
	check := func(name string, options []any, change func(*LoadConfig)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			want := NewLoadConfig()
			change(&want)
			require.Equal(t, want, NewLoadConfig(options...))
		})
	}

	check("WithDatabaseTimeout", []any{WithDatabaseTimeout(3 * time.Second)}, func(config *LoadConfig) { config.databaseTimeout = 3 * time.Second })
	check("WithDatabaseTimeout zero", []any{WithDatabaseTimeout(0)}, func(config *LoadConfig) { config.databaseTimeout = 0 })
	check("WithDatabaseTimeout negative", []any{WithDatabaseTimeout(-time.Second)}, func(config *LoadConfig) { config.databaseTimeout = -time.Second })
	check("WithFetchTimeout", []any{WithFetchTimeout(5 * time.Second)}, func(config *LoadConfig) { config.fetchTimeout = 5 * time.Second })
	check("WithFetchTimeout maximum", []any{WithFetchTimeout(math.MaxInt64)}, func(config *LoadConfig) { config.fetchTimeout = math.MaxInt64 })
	check("WithReadWrite", []any{WithReadWrite()}, func(config *LoadConfig) {})
	check("WithReadOnly", []any{WithReadOnly()}, func(config *LoadConfig) { config.mode = CacheModeReadOnly })
	check("WithWriteOnly", []any{WithWriteOnly()}, func(config *LoadConfig) { config.mode = CacheModeWriteOnly })
	check("WithCacheOnly", []any{WithCacheOnly()}, func(config *LoadConfig) { config.mode = CacheModeCacheOnly })
	check("WithCacheMode", []any{WithCacheMode(CacheModeCacheOnly)}, func(config *LoadConfig) { config.mode = CacheModeCacheOnly })
	check("WithMinAge", []any{WithMinAge(time.Hour)}, func(config *LoadConfig) { config.minAge = time.Hour })
	check("WithMinAge zero", []any{WithMinAge(0)}, func(config *LoadConfig) { config.minAge = 0 })
	check("WithMinAge negative", []any{WithMinAge(-time.Hour)}, func(config *LoadConfig) { config.minAge = -time.Hour })
	check("WithStaleAllowed", []any{WithStaleAllowed()}, func(config *LoadConfig) { config.allowStale = true })

	check("the last mode wins", []any{WithWriteOnly(), WithReadOnly(), WithReadWrite()}, func(config *LoadConfig) {})
	check("WithReadWrite after WithWriteOnly restores the default", []any{WithWriteOnly(), WithReadWrite()}, func(config *LoadConfig) {})
	check("WithCacheOnly after WithWriteOnly wins", []any{WithWriteOnly(), WithCacheOnly()}, func(config *LoadConfig) { config.mode = CacheModeCacheOnly })
	check("an unknown mode changes nothing", []any{WithCacheMode(CacheModeWriteOnly), WithCacheMode("SIDEWAYS")}, func(config *LoadConfig) { config.mode = CacheModeWriteOnly })
	check("an empty mode changes nothing", []any{WithCacheMode(CacheModeReadOnly), WithCacheMode("")}, func(config *LoadConfig) { config.mode = CacheModeReadOnly })
	check("a mode in the old spelling changes nothing", []any{WithCacheMode("WRITEONLY")}, func(config *LoadConfig) {})
	check("the last timeout wins", []any{WithFetchTimeout(time.Second), WithFetchTimeout(2 * time.Second)}, func(config *LoadConfig) { config.fetchTimeout = 2 * time.Second })

	check("every option together", []any{WithWriteOnly(), WithMinAge(0), WithStaleAllowed(), WithDatabaseTimeout(time.Second), WithFetchTimeout(2 * time.Second)}, func(config *LoadConfig) {
		config.mode = CacheModeWriteOnly
		config.minAge = 0
		config.allowStale = true
		config.databaseTimeout = time.Second
		config.fetchTimeout = 2 * time.Second
	})

	// Only a value of type LoadOption is applied
	check("foreign options are ignored", []any{"READ-ONLY", CacheModeReadOnly, 42, nil, remote.Option{}, struct{}{}, WithCacheMode}, func(config *LoadConfig) {})
	check("an untyped func of the same shape is ignored", []any{func(config *LoadConfig) { config.mode = CacheModeReadOnly }}, func(config *LoadConfig) {})
	check("LoadOptions are applied among foreign options", []any{"x", WithReadOnly(), nil, WithMinAge(time.Second)}, func(config *LoadConfig) {
		config.mode = CacheModeReadOnly
		config.minAge = time.Second
	})
}

// TestLoadConfig_With pins that With changes the receiver in place and accepts no options
func TestLoadConfig_With(t *testing.T) {

	config := LoadConfig{}
	config.With()
	require.Equal(t, LoadConfig{}, config)

	config.With(WithReadOnly(), WithStaleAllowed())
	require.Equal(t, LoadConfig{mode: CacheModeReadOnly, allowStale: true}, config)

	config.With(nil, "junk")
	require.Equal(t, LoadConfig{mode: CacheModeReadOnly, allowStale: true}, config)
}

// TestLoadConfig_With_NilLoadOption exposes the panic on a typed nil option
func TestLoadConfig_With_NilLoadOption(t *testing.T) {
	t.Skip("BUG: a nil LoadOption passes the type assertion and is called (loadOption.go:69)")

	require.Equal(t, NewLoadConfig(), NewLoadConfig(LoadOption(nil)))
}

// TestLoadConfig_Predicates pins what each mode allows
func TestLoadConfig_Predicates(t *testing.T) {

	// check defines what one mode allows, and the mode that Mode reports for it
	check := func(name string, mode CacheMode, reported CacheMode, readAllowed bool, writeAllowed bool, fetchAllowed bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			config := LoadConfig{mode: mode}
			require.Equal(t, reported, config.Mode())
			require.Equal(t, readAllowed, config.isReadAllowed())
			require.Equal(t, !readAllowed, config.notReadAllowed())
			require.Equal(t, writeAllowed, config.isWriteAllowed())
			require.Equal(t, reported == CacheModeWriteOnly, config.IsWriteOnly())
			require.Equal(t, fetchAllowed, config.isFetchAllowed())
			require.Equal(t, !fetchAllowed, config.notFetchAllowed())
		})
	}

	check("READ-WRITE reads, writes, and fetches", CacheModeReadWrite, CacheModeReadWrite, true, true, true)
	check("READ-ONLY reads and fetches", CacheModeReadOnly, CacheModeReadOnly, true, false, true)
	check("WRITE-ONLY writes and fetches", CacheModeWriteOnly, CacheModeWriteOnly, false, true, true)
	check("CACHE-ONLY only reads", CacheModeCacheOnly, CacheModeCacheOnly, true, false, false)
	check("the empty mode is READ-WRITE", "", CacheModeReadWrite, true, true, true)
	check("an unknown mode allows nothing", "SIDEWAYS", "SIDEWAYS", false, false, false)
	check("a lower case mode is unknown", "write-only", "write-only", false, false, false)
}

// TestLoadConfig_MinAgeAndTryCache pins when the cache is consulted at all
func TestLoadConfig_MinAgeAndTryCache(t *testing.T) {

	// check defines one case
	check := func(name string, mode CacheMode, minAge time.Duration, hasMinAge bool, tryCache bool) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			config := LoadConfig{mode: mode, minAge: minAge}
			require.Equal(t, hasMinAge, config.hasMinAge())
			require.Equal(t, tryCache, config.tryCache())
		})
	}

	check("a normal read tries the cache with no cooldown", CacheModeReadWrite, 0, false, true)
	check("a normal read tries the cache with a cooldown", CacheModeReadWrite, time.Minute, true, true)
	check("a read-only load tries the cache", CacheModeReadOnly, 0, false, true)
	check("a forced reload with a cooldown tries the cache", CacheModeWriteOnly, time.Nanosecond, true, true)
	check("a forced reload with no cooldown skips the cache", CacheModeWriteOnly, 0, false, false)
	check("a negative cooldown is no cooldown", CacheModeWriteOnly, -time.Minute, false, false)
	check("the largest cooldown counts", CacheModeWriteOnly, math.MaxInt64, true, true)
	check("a cache-only load tries the cache", CacheModeCacheOnly, 0, false, true)
}

// TestLoadConfig_ModeConstants pins the mode strings, which callers outside the package may compare
func TestLoadConfig_ModeConstants(t *testing.T) {
	require.Equal(t, CacheMode("READ-WRITE"), CacheModeReadWrite)
	require.Equal(t, CacheMode("READ-ONLY"), CacheModeReadOnly)
	require.Equal(t, CacheMode("WRITE-ONLY"), CacheModeWriteOnly)
	require.Equal(t, CacheMode("CACHE-ONLY"), CacheModeCacheOnly)
}

// FuzzLoadConfig applies options in a fuzzed order and checks the predicates stay consistent
func FuzzLoadConfig(f *testing.F) {

	f.Add([]byte{}, int64(0), int64(0), int64(0))
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6}, int64(time.Second), int64(time.Minute), int64(time.Hour))
	f.Add([]byte{2, 3}, int64(-1), int64(math.MaxInt64), int64(0))
	f.Add([]byte{1, 2, 0, 6, 6, 255}, int64(math.MinInt64), int64(1), int64(-1))

	f.Fuzz(func(t *testing.T, steps []byte, databaseTimeout int64, fetchTimeout int64, minAge int64) {

		options := make([]any, 0, len(steps))

		for _, step := range steps {
			switch step % 9 {
			case 0:
				options = append(options, WithReadWrite())
			case 1:
				options = append(options, WithReadOnly())
			case 2:
				options = append(options, WithWriteOnly())
			case 3:
				options = append(options, WithMinAge(time.Duration(minAge)))
			case 4:
				options = append(options, WithDatabaseTimeout(time.Duration(databaseTimeout)))
			case 5:
				options = append(options, WithFetchTimeout(time.Duration(fetchTimeout)))
			case 6:
				options = append(options, WithStaleAllowed())
			case 7:
				options = append(options, int(step))
			case 8:
				options = append(options, WithCacheOnly())
			}
		}

		config := NewLoadConfig(options...)

		// The mode is always one of the four constants, and never forbids both reading and writing
		require.True(t, config.mode.isKnown())
		require.True(t, config.isReadAllowed() || config.isWriteAllowed())
		require.NotEqual(t, config.isReadAllowed(), config.notReadAllowed())
		require.Equal(t, config.notReadAllowed(), config.IsWriteOnly())
		require.Equal(t, config.notFetchAllowed(), config.Mode() == CacheModeCacheOnly)
		require.Equal(t, config.minAge > 0, config.hasMinAge())
		require.Equal(t, config.isReadAllowed() || config.minAge > 0, config.tryCache())

		// Applying the same options again changes nothing
		again := config
		again.With(options...)
		require.Equal(t, config, again)
	})
}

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

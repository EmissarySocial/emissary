package mastodon

import (
	"strings"
	"testing"

	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
)

// TestStatusLength counts web addresses and mentions the way Mastodon does
func TestStatusLength(t *testing.T) {

	require.Equal(t, 5, statusLength("hello", ""))
	require.Equal(t, 5+23, statusLength("see: https://example.com/a/very/long/path/that/goes/on/and/on", ""), "a web address counts as 23")
	require.Equal(t, 7, statusLength("hi @ann@remote.example", ""), "a mention counts only its @user part")
	require.Equal(t, 5+4, statusLength("hello", "spoi"), "the content warning counts too")
	require.Equal(t, 3, statusLength("héé", ""), "characters, not bytes")
}

// TestCheckStatusLength refuses a post over the advertised limit with a 422
func TestCheckStatusLength(t *testing.T) {

	require.NoError(t, checkStatusLength(strings.Repeat("a", instanceMaxCharacters), "", "test"))

	err := checkStatusLength(strings.Repeat("a", instanceMaxCharacters+1), "", "test")
	require.Error(t, err)
	require.Equal(t, 422, derp.ErrorCode(err))

	// A long web address still fits, because it counts as 23
	require.NoError(t, checkStatusLength(strings.Repeat("a", 400)+" https://example.com/"+strings.Repeat("x", 300), "", "test"))
}

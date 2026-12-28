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

// TestStatusLength_Graphemes counts what the reader sees as one character as one, as Mastodon does
func TestStatusLength_Graphemes(t *testing.T) {

	// Step 1: Each of these shows as one character on screen
	family := "\U0001F468\u200D\U0001F469\u200D\U0001F467\u200D\U0001F466" // 👨‍👩‍👧‍👦, seven code points

	require.Equal(t, 1, statusLength(family, ""), "a family emoji")
	require.Equal(t, 1, statusLength("\U0001F1F3\U0001F1EC", ""), "a flag")
	require.Equal(t, 1, statusLength("\U0001F44D\U0001F3FD", ""), "a skin-tone emoji")
	require.Equal(t, 1, statusLength("e\u0301", ""), "a letter with a combining accent")
	require.Equal(t, 1, statusLength("", family), "the content warning is counted the same way")

	// Step 2: A post the app's own counter allows is accepted, and one more is still refused
	require.NoError(t, checkStatusLength(strings.Repeat(family, instanceMaxCharacters), "", "test"))
	require.Error(t, checkStatusLength(strings.Repeat(family, instanceMaxCharacters+1), "", "test"))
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

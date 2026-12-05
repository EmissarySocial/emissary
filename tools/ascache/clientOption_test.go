package ascache

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestWithObeyHeaders pins that the option turns header obedience on, whatever it was before
func TestWithObeyHeaders(t *testing.T) {

	client := &Client{obeyHeaders: false}
	WithObeyHeaders()(client)
	require.True(t, client.obeyHeaders)

	WithObeyHeaders()(client)
	require.True(t, client.obeyHeaders, "applying it twice changes nothing")
}

// TestWithIgnoreHeaders pins that the option turns header obedience off, whatever it was before
func TestWithIgnoreHeaders(t *testing.T) {

	client := &Client{obeyHeaders: true}
	WithIgnoreHeaders()(client)
	require.False(t, client.obeyHeaders)

	WithIgnoreHeaders()(client)
	require.False(t, client.obeyHeaders, "applying it twice changes nothing")
}

// TestWithFailureMemo pins that the option stores the memo it is given, a nil one included
func TestWithFailureMemo(t *testing.T) {

	memo := NewFailureMemo(time.Minute)
	client := &Client{}

	WithFailureMemo(memo)(client)
	require.Same(t, memo, client.failures)

	WithFailureMemo(nil)(client)
	require.Nil(t, client.failures)
}

// TestClientOptions_LastOneWins pins that options apply in order
func TestClientOptions_LastOneWins(t *testing.T) {

	client, _, _ := toolsNewClient(WithIgnoreHeaders(), WithObeyHeaders())
	require.True(t, client.obeyHeaders)

	client, _, _ = toolsNewClient(WithObeyHeaders(), WithIgnoreHeaders())
	require.False(t, client.obeyHeaders)

	first := NewFailureMemo(time.Minute)
	second := NewFailureMemo(time.Hour)

	client, _, _ = toolsNewClient(WithFailureMemo(first), WithFailureMemo(second))
	require.Same(t, second, client.failures)
}

// TestClientOptions_NothingElseChanges pins that the options touch only their own field
func TestClientOptions_NothingElseChanges(t *testing.T) {

	memo := NewFailureMemo(time.Minute)

	client := &Client{hostname: "test.example", actorType: "User", obeyHeaders: true}
	WithIgnoreHeaders()(client)
	WithFailureMemo(memo)(client)

	require.Equal(t, &Client{hostname: "test.example", actorType: "User", obeyHeaders: false, failures: memo}, client)
}

package mastodon

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestAnswerWithin confirms that an answer in time is returned, and that a miss and a panic find nothing
func TestAnswerWithin(t *testing.T) {

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	answer, found := answerWithin(ctx, func() (string, bool) { return "hello", true })
	require.True(t, found)
	require.Equal(t, "hello", answer)

	_, found = answerWithin(ctx, func() (string, bool) { return "ignored", false })
	require.False(t, found)

	_, found = answerWithin(ctx, func() (string, bool) { panic("hostile document") })
	require.False(t, found)
	require.NoError(t, ctx.Err(), "a panic is answered at once, not after the time limit")
}

// TestAnswerWithin_Late confirms that slow work does not hold up the caller, and still finishes
func TestAnswerWithin_Late(t *testing.T) {

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()

	start := time.Now()
	release := make(chan struct{})
	finished := make(chan struct{})

	_, found := answerWithin(ctx, func() (string, bool) {
		defer close(finished)
		<-release
		return "too late", true
	})

	// The caller has its answer while the work is still waiting
	require.False(t, found)
	require.Less(t, time.Since(start), 5*time.Second)
	close(release)

	// Better late than never
	select {
	case <-finished:
	case <-time.After(10 * time.Second):
		t.Fatal("the work never finished")
	}
}

// TestIsWholeHandle confirms that a half-typed handle is not looked up
func TestIsWholeHandle(t *testing.T) {

	tests := []struct {
		query      string
		allowLocal bool
		expected   bool
	}{
		{"ann@remote.example", false, true},
		{"ann@a.remote.example", false, true},
		{"ann", false, false},
		{"ann@", false, false},
		{"@remote.example", false, false},
		{"ann@masto", false, false},
		{"ann@mastodon.", false, false},
		{"ann@.social", false, false},
		{"ann@remote.example@again", false, false},
		{"ann lee@remote.example", false, false},
		{"ann@remote.example/path", false, false},
		{"ann@localhost", true, true},
		{"ann@", true, false},
	}

	for _, test := range tests {
		t.Run(test.query, func(t *testing.T) {
			require.Equal(t, test.expected, isWholeHandle(test.query, test.allowLocal))
		})
	}
}

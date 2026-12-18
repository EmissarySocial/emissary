package mastodon

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestSearchWindow confirms client paging values are clamped to Mastodon's documented range
func TestSearchWindow(t *testing.T) {

	tests := []struct {
		name           string
		limit          int64
		offset         int
		expectedLimit  int64
		expectedOffset int
		expectedOK     bool
	}{
		{"defaults when unset", 0, 0, searchDefaultLimit, 0, true},
		{"negative limit uses the default", -5, 0, searchDefaultLimit, 0, true},
		{"limit within range is kept", 10, 0, 10, 0, true},
		{"limit above the maximum is capped", 500, 0, searchMaxLimit, 0, true},
		{"negative offset becomes zero", 10, -3, 10, 0, true},
		{"offset is kept", 10, 20, 10, 20, true},
		{"deepest offset is kept", 10, searchMaxOffset, 10, searchMaxOffset, true},
		{"offset past the maximum is an empty page", 10, searchMaxOffset + 1, 0, 0, false},
		{"huge offset is an empty page", 10, 1 << 30, 0, 0, false},
		{"largest int offset is an empty page", 10, math.MaxInt, 0, 0, false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			limit, offset, ok := searchWindow(test.limit, test.offset)
			require.Equal(t, test.expectedLimit, limit)
			require.Equal(t, test.expectedOffset, offset)
			require.Equal(t, test.expectedOK, ok)
		})
	}
}

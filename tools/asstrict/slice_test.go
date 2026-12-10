package asstrict

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestSlice_Tail confirms that Tail drops the first value and keeps the rest
func TestSlice_Tail(t *testing.T) {

	slice := Slice[Tag]{{Name: "one"}, {Name: "two"}, {Name: "three"}}

	tail, isSlice := slice.Tail().(Slice[Tag])
	require.True(t, isSlice)
	require.Equal(t, Slice[Tag]{{Name: "two"}, {Name: "three"}}, tail)

	single := Slice[Tag]{{Name: "one"}}
	require.True(t, single.Tail().IsNil())

	empty := Slice[Tag]{}
	require.True(t, empty.Tail().IsNil())
}

// TestSlice_HeadTailWalk confirms that walking a Slice with Head and Tail visits each value once, then stops
func TestSlice_HeadTailWalk(t *testing.T) {

	slice := Slice[Tag]{{Name: "one"}, {Name: "two"}, {Name: "three"}}

	visited := make([]string, 0, len(slice))

	for value := slice.Head(); !value.IsNil(); {
		tag, isTag := value.(Tag)
		require.True(t, isTag)
		visited = append(visited, tag.Name)
		slice, _ = slice.Tail().(Slice[Tag])
		value = slice.Head()

		// RULE: Guard the test itself against the infinite walk it is checking for
		require.LessOrEqual(t, len(visited), 3)
	}

	require.Equal(t, []string{"one", "two", "three"}, visited)
}

package asstrict

import (
	"testing"

	"github.com/benpate/rosetta/deep"
	"github.com/benpate/rosetta/mapof"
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

// TestSlice_Clone confirms a cloned Slice keeps its type and shares no backing array with the original
func TestSlice_Clone(t *testing.T) {

	original := Slice[Tag]{{Name: "one"}, {Name: "two"}}

	cloned, err := original.Clone()
	require.NoError(t, err)

	clone, isSlice := cloned.(Slice[Tag])
	require.True(t, isSlice, "a Slice clones to a Slice, not %T", cloned)
	require.Equal(t, original, clone)

	clone[0].Name = "MUTATED"
	require.Equal(t, "one", original[0].Name)
}

// TestSlice_DeepClone confirms deep.Clone calls Slice.DeepClone wherever a Slice is held, and keeps its type
func TestSlice_DeepClone(t *testing.T) {

	t.Run("InAnySlice", func(t *testing.T) {
		original := Slice[Tag]{{Name: "one"}}

		clone, err := deep.Clone([]any{original})
		require.NoError(t, err)

		copied, isSlice := clone[0].(Slice[Tag])
		require.True(t, isSlice, "a Slice in a []any clones to a Slice, not %T", clone[0])

		copied[0].Name = "MUTATED"
		require.Equal(t, "one", original[0].Name)
	})

	t.Run("InAnyMap", func(t *testing.T) {
		original := Slice[Attachment]{{URL: "https://example.com/one"}}

		clone, err := deep.Clone(map[string]any{"attachment": original})
		require.NoError(t, err)

		copied, isSlice := clone["attachment"].(Slice[Attachment])
		require.True(t, isSlice, "a Slice in a map clones to a Slice, not %T", clone["attachment"])

		copied[0].URL = "MUTATED"
		require.Equal(t, "https://example.com/one", original[0].URL)
	})

	t.Run("Nil", func(t *testing.T) {
		clone, err := deep.Clone(Slice[Tag](nil))
		require.NoError(t, err)
		require.Nil(t, clone)
	})
}

// TestNewSlice_LoneObject keeps a single object sent where a list is expected
func TestNewSlice_LoneObject(t *testing.T) {

	hashtag := map[string]any{"type": "Hashtag", "name": "#go", "href": "https://example.com/tags/go"}

	t.Run("Map", func(t *testing.T) {
		tags := NewSlice(NewTag, hashtag)
		require.Equal(t, 1, tags.Len())
		require.Equal(t, "#go", tags[0].Name)
	})

	t.Run("MapOfAny", func(t *testing.T) {
		tags := NewSlice(NewTag, mapof.Any(hashtag))
		require.Equal(t, 1, tags.Len())
		require.Equal(t, "Hashtag", tags[0].Type)
	})

	t.Run("List", func(t *testing.T) {
		tags := NewSlice(NewTag, []any{hashtag, hashtag})
		require.Equal(t, 2, tags.Len())
	})

	t.Run("Nil", func(t *testing.T) {
		require.True(t, NewSlice(NewTag, nil).IsNil())
	})
}

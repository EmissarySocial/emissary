package asstrict

import (
	"testing"
	"time"

	"github.com/benpate/rosetta/deep"
	"github.com/stretchr/testify/require"
)

// newTestObject returns an Object with every slice field populated, including those of its actors
func newTestObject() Object {
	return Object{
		ID:           "https://example.com/notes/1",
		Actor:        ActorSummary{Tag: Slice[Tag]{{Name: "#actor"}}},
		AttributedTo: ActorSummary{Tag: Slice[Tag]{{Name: "#author"}}},
		Published:    time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC),
		Tag:          Slice[Tag]{{Name: "#original"}},
		Attachment:   Slice[Attachment]{{URL: "https://example.com/original"}},
		Image:        Image{Href: "https://example.com/image.png"},
	}
}

// TestObject_Clone confirms a cloned Object is equal to the original and shares no slice with it, at any depth
func TestObject_Clone(t *testing.T) {

	original := newTestObject()

	cloned, err := original.Clone()
	require.NoError(t, err)

	clone, isObject := cloned.(Object)
	require.True(t, isObject, "an Object clones to an Object, not %T", cloned)
	require.Equal(t, original, clone)

	// Changing the clone's slices, and those of its actors, must not reach the original
	clone.Actor.Tag[0].Name = "MUTATED"
	clone.AttributedTo.Tag[0].Name = "MUTATED"
	clone.Tag[0].Name = "MUTATED"
	clone.Attachment[0].URL = "MUTATED"

	require.Equal(t, newTestObject(), original)
}

// TestObject_DeepClone confirms deep.Clone calls Object.DeepClone wherever an Object is held, and keeps its type
func TestObject_DeepClone(t *testing.T) {

	original := newTestObject()

	clone, err := deep.Clone([]any{original})
	require.NoError(t, err)

	copied, isObject := clone[0].(Object)
	require.True(t, isObject, "an Object in a []any clones to an Object, not %T", clone[0])
	require.Equal(t, original, copied)

	copied.AttributedTo.Tag[0].Name = "MUTATED"
	require.Equal(t, "#author", original.AttributedTo.Tag[0].Name)
}

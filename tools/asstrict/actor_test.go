package asstrict

import (
	"testing"

	"github.com/benpate/rosetta/deep"
	"github.com/stretchr/testify/require"
)

// newTestActor returns an Actor with every slice field populated
func newTestActor() Actor {
	return Actor{
		ID:         "https://example.com/@alice",
		Name:       "Alice",
		Image:      Slice[Image]{{Href: "https://example.com/banner.png"}},
		Icon:       Image{Href: "https://example.com/icon.png"},
		Tag:        Slice[Tag]{{Name: "#original"}},
		Attachment: Slice[Attachment]{{URL: "https://example.com/original"}},
		PublicKey:  PublicKey{ID: "https://example.com/@alice#main-key"},
	}
}

// TestActor_Clone confirms a cloned Actor is equal to the original and shares no slice with it
func TestActor_Clone(t *testing.T) {

	original := newTestActor()

	cloned, err := original.Clone()
	require.NoError(t, err)

	clone, isActor := cloned.(Actor)
	require.True(t, isActor, "an Actor clones to an Actor, not %T", cloned)
	require.Equal(t, original, clone)

	// Changing the clone's slices must not reach the original
	clone.Image[0].Href = "MUTATED"
	clone.Tag[0].Name = "MUTATED"
	clone.Attachment[0].URL = "MUTATED"

	require.Equal(t, newTestActor(), original)
}

// TestActor_DeepClone confirms deep.Clone calls Actor.DeepClone wherever an Actor is held, and keeps its type
func TestActor_DeepClone(t *testing.T) {

	t.Run("InAnySlice", func(t *testing.T) {
		original := newTestActor()

		clone, err := deep.Clone([]any{original})
		require.NoError(t, err)

		copied, isActor := clone[0].(Actor)
		require.True(t, isActor, "an Actor in a []any clones to an Actor, not %T", clone[0])

		copied.Tag[0].Name = "MUTATED"
		require.Equal(t, "#original", original.Tag[0].Name)
	})

	t.Run("InTypedSlice", func(t *testing.T) {
		original := Slice[Actor]{newTestActor()}

		clone, err := deep.Clone(original)
		require.NoError(t, err)
		require.Equal(t, original, clone)

		clone[0].Image[0].Href = "MUTATED"
		require.Equal(t, "https://example.com/banner.png", original[0].Image[0].Href)
	})

	t.Run("Empty", func(t *testing.T) {
		clone, err := deep.Clone(Actor{})
		require.NoError(t, err)
		require.Equal(t, Actor{}, clone)
	})
}

package asstrict

import (
	"testing"

	"github.com/benpate/rosetta/deep"
	"github.com/stretchr/testify/require"
)

// TestActorSummary_Clone confirms a cloned ActorSummary is equal to the original and shares no slice with it
func TestActorSummary_Clone(t *testing.T) {

	original := ActorSummary{ID: "https://example.com/@alice", Tag: Slice[Tag]{{Name: "#original"}}}

	cloned, err := original.Clone()
	require.NoError(t, err)

	clone, isActorSummary := cloned.(ActorSummary)
	require.True(t, isActorSummary, "an ActorSummary clones to an ActorSummary, not %T", cloned)
	require.Equal(t, original, clone)

	clone.Tag[0].Name = "MUTATED"
	require.Equal(t, "#original", original.Tag[0].Name)
}

// TestActorSummary_DeepClone confirms deep.Clone calls ActorSummary.DeepClone wherever one is held, and keeps its type
func TestActorSummary_DeepClone(t *testing.T) {

	original := ActorSummary{Tag: Slice[Tag]{{Name: "#original"}}}

	clone, err := deep.Clone(map[string]any{"actor": original})
	require.NoError(t, err)

	copied, isActorSummary := clone["actor"].(ActorSummary)
	require.True(t, isActorSummary, "an ActorSummary in a map clones to an ActorSummary, not %T", clone["actor"])

	copied.Tag[0].Name = "MUTATED"
	require.Equal(t, "#original", original.Tag[0].Name)
}

package asnormalizer

import (
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/stretchr/testify/require"
)

// TestTags_SelfReferencingRelLoadsNothing confirms that a rel naming a document whose "next" is
// itself is read as a value, and never fetched.
func TestTags_SelfReferencingRelLoadsNothing(t *testing.T) {

	const actorURL = "https://example.com/alice"
	const loopURL = "https://example.com/loop"

	actor := testActor(actorURL)
	actor[vocab.PropertyTag] = []any{
		map[string]any{
			vocab.PropertyType: emojiTagType,
			vocab.PropertyName: ":blob:",
			vocab.PropertyRel:  loopURL,
		},
	}

	inner, root, _ := newTestStack(map[string]map[string]any{
		actorURL: actor,
		loopURL:  {vocab.PropertyID: loopURL, vocab.PropertyNext: loopURL},
	})

	result, err := root.Load(actorURL)
	require.NoError(t, err)

	require.Zero(t, inner.loads(loopURL), "the rel was fetched")
	require.Equal(t, 1, result.Tag().Len())
	require.Equal(t, ":blob:", result.Tag().Head().Name())
}

// TestTags_RefusesAnInternalRelInAnyPosition confirms that a "--emissary-" rel refuses its tag
// wherever it sits in the rel list, and that every other rel keeps it.
func TestTags_RefusesAnInternalRelInAnyPosition(t *testing.T) {

	// test normalizes one Hashtag with the given rel, and checks whether it was kept
	test := func(rel any, kept bool) {
		t.Helper()

		tag := map[string]any{
			vocab.PropertyType: vocab.LinkTypeHashtag,
			vocab.PropertyName: "#uspol",
		}

		if rel != nil {
			tag[vocab.PropertyRel] = rel
		}

		result := Tags(streams.NewDocument([]any{tag}))

		if kept {
			require.Len(t, result, 1, "rel %#v", rel)
			require.Equal(t, "#uspol", result[0][vocab.PropertyName], "rel %#v", rel)
			return
		}

		require.Empty(t, result, "rel %#v", rel)
	}

	// Tags with no internal rel are kept
	test(nil, true)
	test("alternate", true)
	test([]any{}, true)
	test([]any{"alternate", "me"}, true)
	test("emissary-internal", true)
	test("x--emissary-internal", true)

	// Tags with an internal rel are refused, in any position
	test("--emissary-internal", false)
	test([]any{"--emissary-internal"}, false)
	test([]any{"--emissary-internal", "alternate"}, false)
	test([]any{"alternate", "--emissary-internal"}, false)
	test([]any{"alternate", "", "--emissary-internal"}, false)
}

package mastodon

import (
	"encoding/json"
	"testing"

	"github.com/EmissarySocial/hannibal/metadata"
	"github.com/stretchr/testify/require"
)

// TestLabelFilterResults confirms annotating labels become "warn" filter results and hiding ones are left out
func TestLabelFilterResults(t *testing.T) {

	require.Empty(t, labelFilterResults(nil))

	labels := metadata.LabelSet{
		{Value: "Politics", Href: "https://my.example/@me/rules/1"},
		{Value: "Muted by your rules", IsHidden: true},
		{Value: "Spoilers"},
		{Value: ""},
	}

	results := labelFilterResults(labels)
	require.Len(t, results, 2, "the hiding label and the empty one are left out")

	require.Equal(t, "Politics", results[0].Filter.Title)
	require.Equal(t, "https://my.example/@me/rules/1", results[0].Filter.ID)
	require.Equal(t, "warn", results[0].Filter.FilterAction)
	require.Contains(t, results[0].Filter.Context, "home")

	require.Equal(t, "label:Spoilers", results[1].Filter.ID, "a label with no link still gets a stable ID")
}

// TestLabelFilterResults_JSON confirms the encoded result decodes in the official app, which reads
// keywords as a list and expires_at as an optional date
func TestLabelFilterResults_JSON(t *testing.T) {

	encoded, err := json.Marshal(labelFilterResults(metadata.LabelSet{{Value: "Politics"}})[0])
	require.NoError(t, err)

	var decoded map[string]map[string]any
	require.NoError(t, json.Unmarshal(encoded, &decoded))

	filter := decoded["filter"]
	require.Equal(t, []any{}, filter["keywords"])
	require.Nil(t, filter["expires_at"])
	require.Equal(t, "warn", filter["filter_action"])
}

// TestLabelFilterResults_EdgeCases covers lists that yield nothing, and labels that share a name
func TestLabelFilterResults_EdgeCases(t *testing.T) {

	// An empty answer is always a list, which apps require in place of null
	for name, labels := range map[string]metadata.LabelSet{
		"no labels":            nil,
		"an empty list":        {},
		"only hiding labels":   {{Value: "Blocked", IsHidden: true}},
		"only nameless labels": {{Href: "https://my.example/rules/1"}},
	} {
		results := labelFilterResults(labels)
		require.NotNil(t, results, name)
		require.Empty(t, results, name)
	}

	// Two labels with one name are both listed, under the same ID
	results := labelFilterResults(metadata.LabelSet{{Value: "Same"}, {Value: "Same"}})
	require.Len(t, results, 2)
	require.Equal(t, results[0].Filter.ID, results[1].Filter.ID)

	// Every result shares one list of contexts
	require.Equal(t, []string{"home", "notifications", "public", "thread", "account"}, []string(results[0].Filter.Context))
}

// FuzzLabelFilterResults asserts every result is a warning named after a label that is shown
func FuzzLabelFilterResults(f *testing.F) {

	f.Add("Politics", "https://my.example/@me/rules/1", false)
	f.Add("Muted by your rules", "", true)
	f.Add("", "https://my.example/@me/rules/2", false)
	f.Add("\xff", "\x00", false)

	f.Fuzz(func(t *testing.T, value string, href string, isHidden bool) {

		results := labelFilterResults(metadata.LabelSet{{Value: value, Href: href, IsHidden: isHidden}})

		require.NotNil(t, results)
		require.LessOrEqual(t, len(results), 1)

		for _, result := range results {
			require.False(t, isHidden)
			require.NotEmpty(t, value)
			require.Equal(t, value, result.Filter.Title)
			require.Equal(t, "warn", result.Filter.FilterAction)
			require.NotEmpty(t, result.Filter.ID)
			require.Contains(t, []string{href, "label:" + value}, result.Filter.ID)
		}
	})
}

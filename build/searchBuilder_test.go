package build

import (
	"testing"

	"github.com/benpate/exp"
	"github.com/stretchr/testify/require"
)

// TestSearchBuilder_AssembleCriteria confirms that every word is looked up as the search index stores it
func TestSearchBuilder_AssembleCriteria(t *testing.T) {

	criteria := func(textQuery string) exp.Expression {
		return SearchBuilder{criteria: exp.Equal("type", "Note"), textQuery: textQuery}.assembleCriteria()
	}

	base := exp.Equal("type", "Note")

	require.Equal(t, base, criteria(""))
	require.Equal(t, base, criteria("&"))
	require.Equal(t, base.AndEqual("index", "RT").AndEqual("index", "APL"), criteria("red apple"))
	require.Equal(t, base.AndEqual("index", "PLNS").AndEqual("index", "=2026"), criteria("plans 2026"))
	require.Equal(t, base.AndEqual("tags", "fruit").AndEqual("index", "=привет"), criteria("Привет #fruit"))
}

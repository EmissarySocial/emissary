package convert

import (
	"testing"

	"github.com/benpate/hannibal/streams"
	"github.com/benpate/hannibal/vocab"
	"github.com/stretchr/testify/require"
)

// TestDocumentText confirms which parts of a post are searched
func TestDocumentText(t *testing.T) {

	text := DocumentText(streams.NewDocument(map[string]any{
		vocab.PropertyType:    vocab.ObjectTypeNote,
		vocab.PropertySummary: "Holiday",
		vocab.PropertyContent: `<p>José &amp; I love <a class="mention" href="https://secret.example/hidden">#<span>Photography</span></a></p><p>Always</p>`,
	}))

	require.Equal(t, "Holiday José & I love #Photography Always", text)
}

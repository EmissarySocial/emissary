package convert

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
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

// TestStreamText confirms which parts of a Stream are searched
func TestStreamText(t *testing.T) {

	stream := model.NewStream()
	stream.Label = "Soup"
	stream.Summary = "A recipe"
	stream.Content.HTML = "<p>Salt &amp; pepper</p><p>Stir</p>"

	require.Equal(t, "Soup A recipe Salt & pepper Stir", StreamText(&stream))
}

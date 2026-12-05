package mastodon

import (
	"net/http"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
)

// TestGetOEmbed confirms every request is answered with an empty document and a 404
func TestGetOEmbed(t *testing.T) {

	// The handler never reads the server factory, so nil is enough
	for _, address := range []string{"", "https://emissary.example/6a0000000000000000000001", "javascript:alert(1)", "\xff"} {

		result, err := GetOEmbed(nil)(model.Authorization{}, txn.GetOEmbed{URL: address})

		require.Equal(t, http.StatusNotFound, derp.ErrorCode(err), "%q", address)
		require.Equal(t, "handler.mastodon.GetOEmbed", derp.Location(err))
		require.Equal(t, "Embed not found", derp.Message(err))
		require.Equal(t, map[string]any{}, result, "the document is empty, never nil")
	}
}

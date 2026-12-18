package mastodon

import (
	"encoding/json"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
)

// TestDomainBlockToot_HexDigest sends the domain's SHA-256 digest as hex, as Mastodon does
func TestDomainBlockToot_HexDigest(t *testing.T) {

	rule := model.NewRule()
	rule.Trigger = "example.com"
	rule.Summary = "Spam"

	block := domainBlockToot(rule)

	require.Equal(t, "example.com", block.Domain)
	require.Equal(t, "a379a6f6eeafb9a55e378c118034e2751e682fab9f2d30ab13d2125586ce1947", block.Digest)
	require.Equal(t, "Spam", block.Comment)

	// The digest survives JSON exactly, where raw bytes would turn into replacement characters
	encoded, err := json.Marshal(block)
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"digest":"a379a6f6eeafb9a55e378c118034e2751e682fab9f2d30ab13d2125586ce1947"`)
}

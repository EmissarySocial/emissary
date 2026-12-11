package dataset

import (
	"net/url"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
)

// TestRelays_ReturnsACopy confirms that no caller can change the list every other caller reads
func TestRelays_ReturnsACopy(t *testing.T) {

	first := Relays()
	second := Relays()

	if (len(first) == 0) || (len(second) == 0) {
		t.Fatal("the shipped relay list is empty")
	}

	first[0].InboxURL = "https://changed.example/inbox"
	first[0].StateID.Set(model.RelayStateAccepted)
	require.NotEqual(t, "https://changed.example/inbox", second[0].InboxURL)
	require.Equal(t, model.RelayStateOff, second[0].StateID.Value())
}

// TestRelays_EveryEntryIsUsable confirms that each shipped relay is switched off, with no ID or label, an https inbox,
// a known policy, and a place in site order
func TestRelays_EveryEntryIsUsable(t *testing.T) {

	relays := Relays()
	require.NotEmpty(t, relays)

	seen := make(map[string]bool, len(relays))
	policies := []string{model.RelayPolicyOpen, model.RelayPolicyApproval, model.RelayPolicyAllowlist, model.RelayPolicyUnknown}

	for index, relay := range relays {

		require.Equal(t, model.RelayStateOff, relay.StateID.Value(), relay.InboxURL)
		require.False(t, relay.StateID.IsChanged(), relay.InboxURL)
		require.False(t, relay.IsActive(), relay.InboxURL)
		require.True(t, relay.RelayID.IsZero(), relay.InboxURL)
		require.Empty(t, relay.Label, relay.InboxURL)
		require.False(t, relay.IsCustom, relay.InboxURL)
		require.True(t, relay.IsNew(), relay.InboxURL)

		parsed, err := url.Parse(relay.InboxURL)
		require.NoError(t, err, relay.InboxURL)
		require.Equal(t, "https", parsed.Scheme, relay.InboxURL)
		require.Equal(t, "/inbox", parsed.Path, relay.InboxURL)
		require.NotEmpty(t, relay.Software, relay.InboxURL)
		require.Contains(t, policies, relay.Policy, relay.InboxURL)
		require.False(t, seen[relay.InboxURL], "listed twice: %s", relay.InboxURL)
		seen[relay.InboxURL] = true

		if index > 0 {
			require.LessOrEqual(t, relay.Sites, relays[index-1].Sites, "out of site order: %s", relay.InboxURL)
		}
	}
}

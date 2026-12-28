package service

import (
	"net/http"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/delta"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
)

// TestValidateBlueskyBridge refuses to switch the bridge on for a hidden profile, which Bridgy
// Fed cannot fetch, and allows every other change (BUG-159)
func TestValidateBlueskyBridge(t *testing.T) {

	joining := model.NewUser()
	joining.IsBridgeBluesky.Set(true)

	err := validateBlueskyBridge(&joining)
	require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err), "a hidden profile cannot join the bridge")

	joining.IsPublic = true
	require.NoError(t, validateBlueskyBridge(&joining), "a public profile can")

	bridged := model.NewUser()
	bridged.IsBridgeBluesky = delta.NewBool(true)
	require.NoError(t, validateBlueskyBridge(&bridged), "a bridge that is not changing is left alone")

	leaving := model.NewUser()
	leaving.IsBridgeBluesky = delta.NewBool(true)
	leaving.IsBridgeBluesky.Set(false)
	require.NoError(t, validateBlueskyBridge(&leaving), "a hidden profile can always leave the bridge")
}

package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// TestImportedMerchantAccountState confirms that an imported account keeps a PENDING state, and that
// every other export, an older one with no state included, arrives READY
func TestImportedMerchantAccountState(t *testing.T) {

	table := map[string]mapof.Any{
		model.MerchantAccountStatePending: {"StateID": model.MerchantAccountStatePending},
		model.MerchantAccountStateReady:   {"StateID": model.MerchantAccountStateReady},
	}

	for expected, remoteRecord := range table {
		require.Equal(t, expected, importedMerchantAccountState(remoteRecord))
	}

	require.Equal(t, model.MerchantAccountStateReady, importedMerchantAccountState(mapof.Any{}), "an export from before states")
	require.Equal(t, model.MerchantAccountStateReady, importedMerchantAccountState(mapof.Any{"StateID": "UNKNOWN"}), "a state this server does not know")
}

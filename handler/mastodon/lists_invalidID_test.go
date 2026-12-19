package mastodon

import (
	"net/http"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
)

// TestLists_InvalidID answers 404 for a list ID that cannot name a list, before any lookup
func TestLists_InvalidID(t *testing.T) {

	auth := model.NewAuthorization()
	const badID = "not-a-list-id"

	_, err := GetList(nil)(auth, txn.GetList{ID: badID})
	require.Equal(t, http.StatusNotFound, derp.ErrorCode(err), "GetList")

	_, err = PutList(nil)(auth, txn.PutList{ID: badID})
	require.Equal(t, http.StatusNotFound, derp.ErrorCode(err), "PutList")

	_, err = DeleteList(nil)(auth, txn.DeleteList{ID: badID})
	require.Equal(t, http.StatusNotFound, derp.ErrorCode(err), "DeleteList")

	_, _, err = GetList_Accounts(nil)(auth, txn.GetList_Accounts{ID: badID})
	require.Equal(t, http.StatusNotFound, derp.ErrorCode(err), "GetList_Accounts")
}

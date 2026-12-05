package mastodon

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/toot"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestGetAccount_Collections_IsAlwaysAnEmptyPage confirms every account has no collections and no paging
func TestGetAccount_Collections_IsAlwaysAnEmptyPage(t *testing.T) {

	// The handler never reads its factory, so a nil one is enough
	handler := GetAccount_Collections(nil)

	check := func(name string, auth model.Authorization, transaction txn.GetAccount_Collections) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			collections, pageInfo, err := handler(auth, transaction)
			require.NoError(t, err)
			require.NotNil(t, collections, "apps decode an array, not null")
			require.Empty(t, collections)
			require.Equal(t, toot.PageInfo{}, pageInfo)
		})
	}

	check("an anonymous caller with no account ID", model.Authorization{}, txn.GetAccount_Collections{})
	check("a signed-in caller asking for a local account", model.Authorization{UserID: primitive.NewObjectID()}, txn.GetAccount_Collections{AccountID: primitive.NewObjectID().Hex()})
	check("an account ID that is not an ID at all", model.Authorization{}, txn.GetAccount_Collections{AccountID: "../../etc/passwd"})
}

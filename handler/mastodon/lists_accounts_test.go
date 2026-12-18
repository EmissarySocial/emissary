package mastodon

import (
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/data/option"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestListAccountToot names a list member by its profile URL, as every other surface does
func TestListAccountToot(t *testing.T) {

	created := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)

	following := model.FollowingSummary{
		FollowingID: primitive.NewObjectID(),
		URL:         "https://remote.example/@ann",
		ProfileURL:  "https://remote.example/users/ann",
		Label:       "Ann",
		IconURL:     "https://remote.example/ann.png",
		CreateDate:  created.UnixMilli(),
	}

	account := listAccountToot(following, "https://emissary.example")

	// The ID decodes back to the profile URL, never the Following's own record ID
	require.NotEqual(t, following.FollowingID.Hex(), account.ID)
	profileURL, ok := model.DecodeRemoteAccountID(account.ID)
	require.True(t, ok)
	require.Equal(t, following.ProfileURL, profileURL)

	require.Equal(t, "Ann", account.DisplayName)
	require.Equal(t, model.MastodonDate(created), account.CreatedAt, "created_at is never empty")

	// A follow with no profile URL yet is named by its URL
	following.ProfileURL = ""
	profileURL, ok = model.DecodeRemoteAccountID(listAccountToot(following, "https://emissary.example").ID)
	require.True(t, ok)
	require.Equal(t, following.URL, profileURL)
}

// TestListAccountsOptions returns every account with no limit, and 80 at most
func TestListAccountsOptions(t *testing.T) {
	require.Empty(t, listAccountsOptions(0))
	require.Empty(t, listAccountsOptions(-5))
	require.Equal(t, []option.Option{option.MaxRows(20)}, listAccountsOptions(20))
	require.Equal(t, []option.Option{option.MaxRows(80)}, listAccountsOptions(500))
}

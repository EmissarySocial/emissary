package model

import (
	"testing"

	"github.com/benpate/rosetta/schema"
	"github.com/benpate/rosetta/sliceof"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestParseInterests splits on spaces and commas, drops the #, normalizes, and removes repeats
func TestParseInterests(t *testing.T) {
	require.Equal(t, sliceof.String{"tech", "music", "localnews"}, ParseInterests("#Tech, music\n#TECH  LocalNews,,"))
	require.Empty(t, ParseInterests(" , # ,"))
}

// TestStarterPack_SetInterests keeps the normalized values in step with what the admin typed
func TestStarterPack_SetInterests(t *testing.T) {

	starterPack := NewStarterPack()

	require.True(t, starterPack.SetString("interests", "#Film books"))
	require.Equal(t, "#Film books", starterPack.Interests)
	require.Equal(t, sliceof.String{"film", "books"}, starterPack.InterestValues)

	value, ok := starterPack.GetStringOK("interests")
	require.True(t, ok)
	require.Equal(t, "#Film books", value)
}

// TestStarterPack_Accounts previews, counts, and lists the accounts without running past the end
func TestStarterPack_Accounts(t *testing.T) {

	starterPack := NewStarterPack()
	starterPack.Accounts = sliceof.Object[StarterPackAccount]{
		{ActorID: "https://one.example/users/a"},
		{ActorID: "https://two.example/users/b"},
	}

	require.Equal(t, 2, starterPack.AccountCount())
	require.Len(t, starterPack.PreviewAccounts(4), 2)
	require.Len(t, starterPack.PreviewAccounts(1), 1)
	require.Equal(t, []string{"https://one.example/users/a", "https://two.example/users/b"}, starterPack.ActorIDs())
}

// TestStarterPack_Describe names the source, falls back to the URL before the first sync, and spots the local collection
func TestStarterPack_Describe(t *testing.T) {

	starterPack := NewStarterPack()
	starterPack.URL = "https://www.fedidevs.com/s/MTA0Mg/"

	require.Equal(t, "fedidevs.com", starterPack.SourceHostname())
	require.Equal(t, "https://www.fedidevs.com/s/MTA0Mg/", starterPack.Title())
	require.False(t, starterPack.IsSynced())
	require.False(t, starterPack.IsLocal())

	starterPack.Name = "Furry DJs"
	starterPack.SyncDate = 1
	require.Equal(t, "Furry DJs", starterPack.Title())
	require.True(t, starterPack.IsSynced())

	starterPack.StarterPackID = primitive.NilObjectID
	require.True(t, starterPack.IsLocal())
}

// TestStarterPackSchema requires a valid URL
func TestStarterPackSchema(t *testing.T) {

	validator := schema.New(StarterPackSchema())
	starterPack := NewStarterPack()

	starterPack.URL = "not a url"
	_, err := validator.Validate(&starterPack)
	require.Error(t, err)

	starterPack.URL = "https://fedidevs.com/s/MTA0Mg/"
	_, err = validator.Validate(&starterPack)
	require.NoError(t, err)
}

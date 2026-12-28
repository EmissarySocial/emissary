package service

import (
	"context"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	querysync "github.com/EmissarySocial/emissary/queries/sync"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/stretchr/testify/require"
)

// TestStarterPack_Sync copies a Collection, then keeps that good copy when the Collection breaks
func TestStarterPack_Sync(t *testing.T) {

	database := newDomainTestDatabase(t)
	require.NoError(t, querysync.StarterPack(context.Background(), database))
	session := newStreamTokenSession(t, database)

	client := starterPackClient{actors: map[string]map[string]any{
		"https://fedidevs.com/s/MTA0Mg/": {
			vocab.PropertyID:           "https://fedidevs.com/s/MTA0Mg/",
			vocab.PropertyType:         vocab.CoreTypeCollection,
			vocab.PropertyName:         "Furry DJs",
			vocab.PropertySummary:      "<p>Trance &amp; techno</p>",
			vocab.PropertyAttributedTo: "https://djs.social/users/baralheia",
			vocab.PropertyItems:        []any{"https://djs.social/users/baralheia"},
		},
		"https://djs.social/users/baralheia": {
			vocab.PropertyID:                "https://djs.social/users/baralheia",
			vocab.PropertyType:              vocab.ActorTypePerson,
			vocab.PropertyName:              "Bara",
			vocab.PropertyPreferredUsername: "baralheia",
		},
	}}

	service := NewStarterPack()
	service.appClient = func() streams.Client { return client }

	starterPack := model.NewStarterPack()
	starterPack.URL = "https://fedidevs.com/s/MTA0Mg/"

	// A good sync copies the name, author, plain-text summary, and accounts
	require.NoError(t, service.Sync(session, &starterPack))

	saved := model.NewStarterPack()
	require.NoError(t, service.LoadByID(session, starterPack.StarterPackID, &saved))
	require.Equal(t, "Furry DJs", saved.Name)
	require.Equal(t, "Trance & techno", saved.Summary)
	require.Equal(t, "Bara", saved.AuthorName)
	require.Equal(t, "@baralheia@djs.social", saved.AuthorUsername)
	require.Len(t, saved.Accounts, 1)
	require.True(t, saved.IsSynced())
	require.Empty(t, saved.SyncError)

	// When the Collection disappears, the last good accounts stay and the reason is recorded
	delete(client.actors, "https://fedidevs.com/s/MTA0Mg/")
	require.NoError(t, service.Sync(session, &saved))

	broken := model.NewStarterPack()
	require.NoError(t, service.LoadByID(session, starterPack.StarterPackID, &broken))
	require.Len(t, broken.Accounts, 1)
	require.Equal(t, "Furry DJs", broken.Name)
	require.NotEmpty(t, broken.SyncError)

	// A Collection with no accounts would empty the copy, so it counts as broken too
	client.actors["https://fedidevs.com/s/MTA0Mg/"] = map[string]any{
		vocab.PropertyID:    "https://fedidevs.com/s/MTA0Mg/",
		vocab.PropertyType:  vocab.CoreTypeCollection,
		vocab.PropertyItems: []any{},
	}
	require.NoError(t, service.Sync(session, &broken))

	empty := model.NewStarterPack()
	require.NoError(t, service.LoadByID(session, starterPack.StarterPackID, &empty))
	require.Len(t, empty.Accounts, 1)
	require.Equal(t, "This address has no accounts to follow", empty.SyncError)
}

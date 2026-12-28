package service

import (
	"strconv"
	"testing"

	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
)

// starterPackClient is a streams.Client that serves actors from a map, and fails for anything else
type starterPackClient struct {
	actors map[string]map[string]any
}

// SetRootClient is a NOOP for this stub
func (client starterPackClient) SetRootClient(streams.Client) {}

// Load returns the named actor, or a 404
func (client starterPackClient) Load(uri string, _ ...any) (streams.Document, error) {

	if actor, ok := client.actors[uri]; ok {
		return streams.NewDocument(actor, streams.WithClient(client)), nil
	}

	return streams.NilDocument(), derp.NotFound("starterPackClient.Load", "Not found", uri)
}

// Save is a NOOP for this stub
func (client starterPackClient) Save(streams.Document) error { return nil }

// Delete is a NOOP for this stub
func (client starterPackClient) Delete(string) error { return nil }

// TestStarterPackAccounts reads each actor once, keeps one that cannot be loaded, and skips blanks
func TestStarterPackAccounts(t *testing.T) {

	client := starterPackClient{actors: map[string]map[string]any{
		"https://djs.social/users/a": {
			vocab.PropertyID:                "https://djs.social/users/a",
			vocab.PropertyType:              vocab.ActorTypePerson,
			vocab.PropertyName:              "DJ A",
			vocab.PropertyPreferredUsername: "a",
			vocab.PropertyIcon:              "https://djs.social/a.png",
		},
	}}

	collection := streams.NewDocument(map[string]any{
		vocab.PropertyID:    "https://fedidevs.com/s/MTA0Mg/",
		vocab.PropertyType:  vocab.CoreTypeCollection,
		vocab.PropertyItems: []any{"https://djs.social/users/a", "https://gone.social/users/b", "https://djs.social/users/a", ""},
	}, streams.WithClient(client))

	accounts := starterPackAccounts(collection)

	require.Len(t, accounts, 2)
	require.Equal(t, "https://djs.social/users/a", accounts[0].ActorID)
	require.Equal(t, "DJ A", accounts[0].Name)
	require.Equal(t, "@a@djs.social", accounts[0].Username)
	require.Equal(t, "https://djs.social/a.png", accounts[0].IconURL)

	// An actor that cannot be loaded is still listed, because following it may work later
	require.Equal(t, "https://gone.social/users/b", accounts[1].ActorID)
	require.Equal(t, "https://gone.social/users/b", accounts[1].Username)
	require.Empty(t, accounts[1].Name)
}

// TestStarterPackAccounts_Cap stops at starterPackMaxAccounts, which bounds how many follows one click sends
func TestStarterPackAccounts_Cap(t *testing.T) {

	items := make([]any, 0, starterPackMaxAccounts+50)

	for index := range starterPackMaxAccounts + 50 {
		items = append(items, "https://many.social/users/"+strconv.Itoa(index))
	}

	collection := streams.NewDocument(map[string]any{
		vocab.PropertyID:    "https://fedidevs.com/s/big/",
		vocab.PropertyType:  vocab.CoreTypeCollection,
		vocab.PropertyItems: items,
	}, streams.WithClient(starterPackClient{}))

	require.Len(t, starterPackAccounts(collection), starterPackMaxAccounts)
}

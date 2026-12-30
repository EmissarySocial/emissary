package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/stretchr/testify/require"
)

// TestTagRelayName lowercases a tag and strips its #, keeping the characters tags.pub keeps
func TestTagRelayName(t *testing.T) {
	require.Equal(t, "cats", TagRelayName(" #Cats "))
	require.Equal(t, "game_dev", TagRelayName("Game_Dev"))
}

// TestRelayPost fetches an Announce's post from its origin, and a bare post by its own ID
func TestRelayPost(t *testing.T) {

	note := map[string]any{vocab.PropertyID: "https://remote.social/notes/1", vocab.PropertyType: vocab.ObjectTypeNote}
	client := annotationClient{document: note}

	announce := streams.NewDocument(map[string]any{
		vocab.PropertyID:     "https://tags.pub/announces/1",
		vocab.PropertyType:   vocab.ActivityTypeAnnounce,
		vocab.PropertyObject: "https://remote.social/notes/1",
	}, streams.WithClient(client))

	post, err := relayPost(announce)
	require.NoError(t, err)
	require.Equal(t, "https://remote.social/notes/1", post.ID())

	post, err = relayPost(streams.NewDocument(note, streams.WithClient(client)))
	require.NoError(t, err)
	require.Equal(t, "https://remote.social/notes/1", post.ID())
}

// TestTagRelay_Providers lists the relays the admin switched on, in a fixed order
func TestTagRelay_Providers(t *testing.T) {

	tests := []struct {
		name     string
		tagsPub  bool
		buzz     bool
		expected []string
	}{
		{name: "both", tagsPub: true, buzz: true, expected: []string{model.TagRelayProviderTagsPub, model.TagRelayProviderBuzz}},
		{name: "tags.pub only", tagsPub: true, expected: []string{model.TagRelayProviderTagsPub}},
		{name: "FediBuzz only", buzz: true, expected: []string{model.TagRelayProviderBuzz}},
		{name: "neither", expected: []string{}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			domainService := Domain{}
			domainService.publish(newTestTagRelayDomain(test.tagsPub, test.buzz))

			service := TagRelay{domainService: &domainService}
			require.Equal(t, test.expected, service.Providers())
		})
	}
}

// TestTagRelayBuzzURL names a tag's FediBuzz actor the way FediBuzz itself does
func TestTagRelayBuzzURL(t *testing.T) {
	require.Equal(t, "https://relay.fedi.buzz/tag/ai", TagRelayBuzzURL("ai"))
	require.Equal(t, "https://relay.fedi.buzz/tag/opensource", TagRelayBuzzURL("open-source"))
	require.Equal(t, "https://relay.fedi.buzz/tag/cafe", TagRelayBuzzURL("café"))
	require.Equal(t, "https://relay.fedi.buzz/tag/%E7%8C%AB", TagRelayBuzzURL("猫"))
}

// TestTagRelay_ProviderID reads a subscription with no provider as tags.pub's
func TestTagRelay_ProviderID(t *testing.T) {
	tagRelay := model.NewTagRelay()
	require.Equal(t, model.TagRelayProviderTagsPub, tagRelay.ProviderID())

	tagRelay.Provider = model.TagRelayProviderBuzz
	require.Equal(t, model.TagRelayProviderBuzz, tagRelay.ProviderID())
}

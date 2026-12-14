package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestTemplate_OEmbed_ZeroValue answers "no oEmbed" for a Template that was never compiled, instead of panicking
func TestTemplate_OEmbed_ZeroValue(t *testing.T) {

	template := Template{}

	require.NotPanics(t, func() {
		require.False(t, template.HasOEmbed())
		require.Nil(t, template.GetOEmbed())
	})
}

// TestTemplate_OEmbed finds the "oembed" template only when the Template defines one
func TestTemplate_OEmbed(t *testing.T) {

	template := NewTemplate("test", nil)
	require.False(t, template.HasOEmbed())
	require.Nil(t, template.GetOEmbed())

	_, err := template.HTMLTemplate.New("oembed").Parse(`{"type":"rich"}`)
	require.NoError(t, err)

	require.True(t, template.HasOEmbed())
	require.NotNil(t, template.GetOEmbed())
}

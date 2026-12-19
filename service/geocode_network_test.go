package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/service/geocoder"
	"github.com/EmissarySocial/emissary/service/providers"
	"github.com/benpate/form"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// TestNewNetworkGeocoder_EveryOfferedProvider confirms each provider the settings form
// offers builds its own geocoder, never the Kansas City fallback.
func TestNewNetworkGeocoder_EveryOfferedProvider(t *testing.T) {

	expected := map[string]geocoder.NetworkGeocoder{
		"GEOAPIFY":      geocoder.NewGeoapify("api-key"),
		"FREEIPAPI":     geocoder.NewFREEIPAPICOM("api-key"),
		"IPAPICOM":      geocoder.NewIPAPICOM("api-key"),
		"IP2LOCATIONIO": geocoder.NewIP2LOCATIONIO("api-key"),
		"STATIC":        geocoder.NewStatic(39.7392, -104.9903),
	}

	offered := offeredNetworkProviders(t)
	require.Len(t, offered, len(expected), "every offered provider needs a case here")

	for _, provider := range offered {

		t.Run(provider, func(t *testing.T) {

			want, ok := expected[provider]
			require.True(t, ok, "the form offers a provider this test does not know")

			actual := newNetworkGeocoder(mapof.Any{
				"provider":  provider,
				"apiKey":    "api-key",
				"latitude":  "39.7392",
				"longitude": "-104.9903",
			})

			require.Equal(t, want, actual)
		})
	}
}

// TestNewNetworkGeocoder_UnknownProviderFallsBack pins the Kansas City fallback for an
// empty or unrecognized provider.
func TestNewNetworkGeocoder_UnknownProviderFallsBack(t *testing.T) {

	fallback := geocoder.NewStatic(39.0997, -94.5786)

	require.Equal(t, fallback, newNetworkGeocoder(mapof.Any{}))
	require.Equal(t, fallback, newNetworkGeocoder(mapof.Any{"provider": "FREEIPAPICOM"}))
}

// offeredNetworkProviders returns the provider values in the IP geolocation settings form.
func offeredNetworkProviders(t *testing.T) []string {

	config := providers.NewGeocodeNetwork().ManualConfig()

	for _, element := range config.Element.AllElements() {

		if element.Path != "data.provider" {
			continue
		}

		codes, ok := element.Options["enum"].([]form.LookupCode)
		require.True(t, ok, "data.provider has no enum of lookup codes")

		result := make([]string, 0, len(codes))
		for _, code := range codes {
			result = append(result, code.Value)
		}

		return result
	}

	require.FailNow(t, "the form has no data.provider element")
	return nil
}

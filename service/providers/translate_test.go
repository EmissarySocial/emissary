package providers

import (
	"net/url"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// TestTranslate_OfferedProviders confirms the form offers exactly the DeepL and LibreTranslate vendors
func TestTranslate_OfferedProviders(t *testing.T) {

	// The saved value picks the vendor, so a renamed value would turn translation off
	config := NewTranslate().ManualConfig()
	require.Equal(t, []string{TranslateVendorDeepL, TranslateVendorLibreTranslate}, selectOptionValues(config, "data.provider"))
}

// TestTranslate_TypeMatchesTheConnectionLoader confirms the hidden type element writes the value LoadActiveByType queries for
func TestTranslate_TypeMatchesTheConnectionLoader(t *testing.T) {

	config := NewTranslate().ManualConfig()
	require.Equal(t, model.ConnectionTypeTranslate, hiddenTypeValue(config))
}

// TestTranslate_KeyIsKeptInTheVault confirms the API key is saved in the vault, never in plain data
func TestTranslate_KeyIsKeptInTheVault(t *testing.T) {

	config := NewTranslate().ManualConfig()
	value := newTestFormValue()

	require.NoError(t, config.SetURLValues(&value, url.Values{
		"data.provider": []string{TranslateVendorDeepL},
		"vault.apiKey":  []string{"secret-key:fx"},
		"active":        []string{"true"},
	}, testLookupProvider{}))

	require.Equal(t, "secret-key:fx", value.GetMapOfString("vault").GetString("apiKey"))
	require.NotContains(t, value.GetMap("data"), "apiKey")
}

// TestTranslate_ServerURL confirms a LibreTranslate address saves, and that DeepL may leave it blank
func TestTranslate_ServerURL(t *testing.T) {

	config := NewTranslate().ManualConfig()

	for _, serverURL := range []string{"https://translate.example.com", ""} {

		t.Run("serverURL="+serverURL, func(t *testing.T) {

			value := newTestFormValue()

			require.NoError(t, config.SetURLValues(&value, url.Values{
				"data.provider":  []string{TranslateVendorLibreTranslate},
				"data.serverURL": []string{serverURL},
			}, testLookupProvider{}))

			require.Equal(t, serverURL, value.GetMap("data").GetString("serverURL"))
		})
	}
}

// TestTranslate_BeforeSave confirms an active Connection must have what its vendor needs
func TestTranslate_BeforeSave(t *testing.T) {

	testCases := map[string]struct {
		active    bool
		provider  string
		serverURL string
		apiKey    string
		valid     bool
	}{
		"inactive and empty":            {active: false, valid: true},
		"no vendor":                     {active: true, valid: false},
		"DeepL with a key":              {active: true, provider: TranslateVendorDeepL, apiKey: "secret-key", valid: true},
		"DeepL without a key":           {active: true, provider: TranslateVendorDeepL, valid: false},
		"LibreTranslate with a server":  {active: true, provider: TranslateVendorLibreTranslate, serverURL: "https://translate.example.com", valid: true},
		"LibreTranslate with no server": {active: true, provider: TranslateVendorLibreTranslate, apiKey: "secret-key", valid: false},
	}

	for name, testCase := range testCases {

		t.Run(name, func(t *testing.T) {

			// Build the Connection the form would have saved
			connection := newTestConnection()
			connection.Active = testCase.active
			connection.Data.SetString("provider", testCase.provider)
			connection.Data.SetString("serverURL", testCase.serverURL)
			vault := mapof.String{"apiKey": testCase.apiKey}

			// Confirm it is accepted, or refused as a validation error the admin can fix
			err := NewTranslate().BeforeSave(&connection, vault)

			if testCase.valid {
				require.NoError(t, err)
				return
			}

			require.Error(t, err)
			require.True(t, derp.IsValidationError(err))
		})
	}
}

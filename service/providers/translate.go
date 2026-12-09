package providers

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/form"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/schema"
)

// TranslateVendorDeepL is the data.provider value that selects DeepL
const TranslateVendorDeepL = "DEEPL"

// TranslateVendorLibreTranslate is the data.provider value that selects a LibreTranslate server
const TranslateVendorLibreTranslate = "LIBRETRANSLATE"

// Translate connects a Domain to the machine-translation service that translates posts
type Translate struct{}

// NewTranslate returns a fully initialized Translate provider
func NewTranslate() Translate {
	return Translate{}
}

/******************************************
 * Setup / Configuration Methods
 ******************************************/

// ManualConfig returns the form used to configure this Connection by hand. Implements the ManualProvider interface.
func (adapter Translate) ManualConfig() form.Form {

	return form.Form{
		Schema: schema.Schema{
			Element: schema.Object{
				Properties: schema.ElementMap{
					"type":   schema.String{Enum: []string{model.ConnectionTypeTranslate}},
					"active": schema.Boolean{},
					"data": schema.Object{
						Properties: schema.ElementMap{
							"provider":  schema.String{Required: true, Enum: []string{TranslateVendorDeepL, TranslateVendorLibreTranslate}},
							"serverURL": schema.String{Format: "url"},
						},
					},
					"vault": schema.Object{
						Properties: schema.ElementMap{
							"apiKey": schema.String{},
						},
					},
				},
			},
		},
		Element: form.Element{
			Type:  "layout-vertical",
			Label: "<i class='bi bi-translate'></i> Translation",
			Children: []form.Element{
				{
					Type:        "html",
					Description: "Lets people translate posts written in other languages. DeepL needs an API key (the free plan works). LibreTranslate is open source, and you can run your own server.",
				},
				{
					Type:    "hidden",
					Path:    "type",
					Options: mapof.Template{"value": model.ConnectionTypeTranslate},
				},
				{
					Type:  "select",
					Path:  "data.provider",
					Label: "Service Provider",
					Options: mapof.Template{"enum": []form.LookupCode{
						{Value: TranslateVendorDeepL, Label: "DeepL"},
						{Value: TranslateVendorLibreTranslate, Label: "LibreTranslate"},
					}},
				},
				{
					Type:        "text",
					Path:        "data.serverURL",
					Label:       "Server URL",
					Description: "The address of your LibreTranslate server, like https://translate.example.com",
					Options: mapof.Template{
						"show-if":      "data.provider == " + TranslateVendorLibreTranslate,
						"autocomplete": "off",
						"spellcheck":   false,
					},
				},
				{
					Type:        "text",
					Path:        "vault.apiKey",
					Label:       "API Key",
					Description: "Required for DeepL. Optional for LibreTranslate servers that do not ask for one.",
					Options: mapof.Template{
						"show-if":      "data.provider != (null)",
						"autocomplete": "off",
						"spellcheck":   false,
					},
				},
				{
					Type:  "toggle",
					Path:  "active",
					Label: "Enable?",
				},
			},
		},
	}
}

/******************************************
 * Lifecycle Methods
 ******************************************/

// BeforeSave refuses an active Connection that is missing what its vendor needs to work
func (adapter Translate) BeforeSave(connection *model.Connection, vault mapof.String) error {

	const location = "providers.Translate.BeforeSave"

	// RULE: An inactive Connection may be saved half-finished
	if !connection.Active {
		return nil
	}

	// Check that the chosen vendor has what it needs
	switch connection.Data.GetString("provider") {

	// RULE: DeepL cannot be called without an API key
	case TranslateVendorDeepL:
		if vault.GetString("apiKey") == "" {
			return derp.Validation("DeepL requires an API key", location)
		}

	// RULE: LibreTranslate cannot be called without a server to call
	case TranslateVendorLibreTranslate:
		if connection.Data.GetString("serverURL") == "" {
			return derp.Validation("LibreTranslate requires a server URL", location)
		}

	// RULE: Nothing translates without a vendor
	default:
		return derp.Validation("Choose a translation service", location)
	}

	// All systems go
	return nil
}

// Connect applies any extra changes to the database after this Adapter is activated.
func (adapter Translate) Connect(connection *model.Connection, vault mapof.String, host string) error {
	return nil
}

// Refresh updates this connection if it has changed or is out of date
func (adapter Translate) Refresh(connection *model.Connection, vault mapof.String) error {
	return nil
}

// Disconnect applies any extra changes to the database when this Adapter is disconnected
func (adapter Translate) Disconnect(connection *model.Connection, vault mapof.String) error {
	return nil
}

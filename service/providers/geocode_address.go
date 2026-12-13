package providers

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/form"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/schema"
)

// GeocodeAddress connects a Domain to the service that resolves free-text addresses into coordinates
type GeocodeAddress struct{}

// NewGeocodeAddress returns a fully initialized GeocodeAddress provider
func NewGeocodeAddress() GeocodeAddress {
	return GeocodeAddress{}
}

/******************************************
 * Setup / Configuration Methods
 ******************************************/

// ManualConfig returns the form used to configure this Connection by hand. Implements the ManualProvider interface.
func (adapter GeocodeAddress) ManualConfig() form.Form {

	return form.Form{
		Schema: schema.Schema{
			Element: schema.Object{
				Properties: schema.ElementMap{
					"type":   schema.String{Enum: []string{model.ConnectionTypeGeocodeAddress}},
					"active": schema.Boolean{},
					"data": schema.Object{
						Properties: schema.ElementMap{
							"provider":  schema.String{Required: true},
							"apiID":     schema.String{Required: false},
							"apiKey":    schema.String{Required: false},
							"latitude":  schema.String{Required: false},
							"longitude": schema.String{Required: false},
						},
					},
				},
			},
		},
		Element: form.Element{
			Type:  "layout-vertical",
			Label: "<i class='bi bi-pin-map'></i> Address Geocoder",
			Children: []form.Element{
				{
					Type:        "html",
					Description: "Address Geocoders provide precise latitude/longitude coordinates for a specific address.  Required for all mapping applications. <a href='https://emissary.social/geocode-address' target='_blank' rel='noopener noreferrer'>Learn More &rarr;</a>",
				},
				{
					Type:    "hidden",
					Path:    "type",
					Options: mapof.Template{"value": model.ConnectionTypeGeocodeAddress},
				},
				{
					Type:  "select",
					Path:  "data.provider",
					Label: "Service Provider",
					Options: mapof.Template{"enum": []form.LookupCode{
						{Group: "Recommended", Value: "GEOAPIFY", Label: "Geoapify"},
						{Group: "Recommended", Value: "HERE", Label: "Here"},
						{Group: "Supported", Value: "GOOGLE-MAPS", Label: "Google Maps"},
						{Group: "Supported", Value: "MAPTILER", Label: "Maptiler"},
						{Group: "Supported", Value: "OPEN-STREET-MAP", Label: "Open Street Map"},
						{Group: "Supported", Value: "GEOCODIO", Label: "Geocodio (US/Canada)"},
					}},
				},
				{
					Type:  "text",
					Path:  "data.apiID",
					Label: "API ID",
					Options: mapof.Template{
						"show-if":      "data.provider == HERE",
						"autocomplete": "off",
					},
				},
				{
					Type:    "layout-vertical",
					Options: mapof.Template{"show-if": "data.provider != (null)"},
					Children: []form.Element{
						{
							Type:  "text",
							Path:  "data.apiKey",
							Label: "API Key",
							Options: mapof.Template{
								"show-if":      "data.provider != OPEN-STREET-MAP",
								"autocomplete": "off",
							},
						},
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

// BeforeSave applies any last-minute changes to this Connection before it is written to the database
func (adapter GeocodeAddress) BeforeSave(connection *model.Connection, vault mapof.String) error {
	return nil
}

// Connect applies any extra changes to the database after this Adapter is activated.
func (adapter GeocodeAddress) Connect(connection *model.Connection, vault mapof.String, host string) error {
	return nil
}

// Refresh updates this connection if it has changed or is out of date
func (adapter GeocodeAddress) Refresh(connection *model.Connection, vault mapof.String) error {
	return nil
}

// Disconnect applies any extra changes to the database when this Adapter is disconnected
func (adapter GeocodeAddress) Disconnect(connection *model.Connection, vault mapof.String) error {
	return nil
}

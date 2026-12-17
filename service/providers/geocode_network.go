package providers

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/form"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/schema"
)

// GeocodeNetwork connects a Domain to the service that resolves IP addresses into approximate coordinates
type GeocodeNetwork struct{}

// NewGeocodeNetwork returns a fully initialized GeocodeNetwork provider
func NewGeocodeNetwork() GeocodeNetwork {
	return GeocodeNetwork{}
}

/******************************************
 * Setup / Configuration Methods
 ******************************************/

// ManualConfig returns the form used to configure this Connection by hand. Implements the ManualProvider interface.
func (adapter GeocodeNetwork) ManualConfig() form.Form {

	return form.Form{
		Schema: schema.Schema{
			Element: schema.Object{
				Properties: schema.ElementMap{
					"type":   schema.String{Enum: []string{model.ConnectionTypeGeocodeNetwork}},
					"active": schema.Boolean{},
					"data": schema.Object{
						Properties: schema.ElementMap{
							"provider":  schema.String{Required: true},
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
			Label: "<i class='bi bi-diagram-2'></i> Network Geocoder",
			Children: []form.Element{
				{
					Type:        "html",
					Description: "Network geocoders look up approximate map coordinates for a clients' IP addresses, and are used to provide a local starting point for each visitor's maps. <a href='https://emissary.social/geocode-network' target='_blank' rel='noopener noreferrer'>Learn More &rarr;</a>",
				},
				{
					Type:    "hidden",
					Path:    "type",
					Options: mapof.Template{"value": model.ConnectionTypeGeocodeNetwork},
				},
				{
					Type:  "select",
					Path:  "data.provider",
					Label: "Service Provider",
					Options: mapof.Template{"enum": []form.LookupCode{
						{Group: "Recommended", Value: "GEOAPIFY", Label: "Geoapify"},
						{Group: "Supported", Value: "FREEIPAPI", Label: "FreeIPAPI.com"},
						{Group: "Supported", Value: "IPAPICOM", Label: "IP-API.COM"},
						{Group: "Supported", Value: "IP2LOCATIONIO", Label: "IP2Location.io"},
						{Group: "Supported", Value: "STATIC", Label: "Static Location"},
					}},
				},
				{
					Type: "layout-vertical",
					Options: mapof.Template{
						"show-if": "data.provider != (null)",
					},
					Children: []form.Element{
						{
							Type:  "text",
							Path:  "data.apiKey",
							Label: "API Key",
							Options: mapof.Template{
								"autocomplete": "off",
								"show-if":      "data.provider != STATIC",
							},
						},
						{
							Type:  "text",
							Path:  "data.latitude",
							Label: "Latitude",
							Options: mapof.Template{
								"autocomplete": "off",
								"show-if":      "data.provider == STATIC",
							},
						},
						{
							Type:  "text",
							Path:  "data.longitude",
							Label: "Longitude",
							Options: mapof.Template{
								"autocomplete": "off",
								"show-if":      "data.provider == STATIC",
							},
						},
						{
							Type:  "toggle",
							Path:  "active",
							Label: "Enable?",
						},
					},
				},
			},
		},
	}
}

/******************************************
 * Lifecycle Methods
 ******************************************/

// BeforeSave applies any last-minute changes to this Connection before it is written to the database
func (adapter GeocodeNetwork) BeforeSave(connection *model.Connection, vault mapof.String) error {
	return nil
}

// Connect applies any extra changes to the database after this Adapter is activated.
func (adapter GeocodeNetwork) Connect(connection *model.Connection, vault mapof.String, host string) error {
	return nil
}

// Refresh updates this connection if it has changed or is out of date
func (adapter GeocodeNetwork) Refresh(connection *model.Connection, vault mapof.String) error {
	return nil
}

// Disconnect applies any extra changes to the database when this Adapter is disconnected
func (adapter GeocodeNetwork) Disconnect(connection *model.Connection, vault mapof.String) error {
	return nil
}

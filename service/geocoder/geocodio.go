package geocoder

import (
	"github.com/benpate/derp"
	"github.com/benpate/geo"
	"github.com/benpate/remote"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/sliceof"
)

// Geocodio geocodes addresses and timezones using the Geocodio API
type Geocodio struct {
	apiKey string
}

// NewGeocodio returns a Geocodio geocoder
func NewGeocodio(apiKey string) Geocodio {
	return Geocodio{
		apiKey: apiKey,
	}
}

// GeocodeAddress resolves a free-text address into a geo.Address. Implements the AddressGeocoder interface.
func (service Geocodio) GeocodeAddress(address string) (geo.Address, error) {

	const location = "service.geocoder.Geocodio.GeocodeAddress"

	// Connect to the Geocodio API server
	response := mapof.NewAny()
	txn := remote.Get("https://api.geocod.io/v1.9/geocode").
		Query("q", address).
		Query("fields", "timezone").
		Query("api_key", service.apiKey).
		Result(&response)

	if err := txn.Send(); err != nil {
		return geo.Address{}, derp.Wrap(err, location, "Connecting to Geocodio API server")
	}

	// Parse API results
	var apiResults sliceof.MapOfAny = response.GetSliceOfMap("results")

	if apiResults.IsZero() {
		return geo.Address{}, derp.NotFound(location, "No results returned by Geocodio API server")
	}

	apiResult := apiResults.First()
	result := geo.Address{}

	// Populate address line 1, address line 2
	var addressLines sliceof.String = apiResult.GetSliceOfString("address_lines")
	result.Street1 = addressLines.At(0)
	result.Street2 = addressLines.At(1)

	// Populate city, state, country
	addressComponents := apiResult.GetMap("address_components")
	result.Locality = addressComponents.GetString("city")
	result.Region = addressComponents.GetString("state")
	result.PostalCode = addressComponents.GetString("zip")
	result.Country = addressComponents.GetString("country")

	addressLocation := apiResult.GetMap("location")
	result.Longitude = addressLocation.GetFloat("lng")
	result.Latitude = addressLocation.GetFloat("lat")

	fields := apiResult.GetMap("fields")
	timezone := fields.GetMap("timezone")
	result.Timezone = timezone.GetString("name")

	return result, nil
}

// GeocodeTimezone fills in the timezone of the provided address. Implements the TimezoneGeocoder interface.
func (service Geocodio) GeocodeTimezone(address *geo.Address) error {

	const location = "service.geocoder.Geocodio.GeocodeTimezone"

	// Connect to the Geocodio API server
	response := mapof.NewAny()
	txn := remote.Get("https://api.geocod.io/v1.9/geocode").
		Query("q", address.Formatted).
		Query("fields", "timezone").
		Query("api_key", service.apiKey).
		Result(&response)

	if err := txn.Send(); err != nil {
		return derp.Wrap(err, location, "Connecting to Geocodio API server")
	}

	// Parse results
	var apiResults sliceof.MapOfAny = response.GetSliceOfMap("results")

	if apiResults.IsZero() {
		return derp.NotFound(location, "No results returned by Geocodio API server")
	}

	// Extract the Timezone from the response
	apiResult := apiResults.First()
	fields := apiResult.GetMap("fields")
	timezone := fields.GetMap("timezone")
	address.Timezone = timezone.GetString("name")

	// Yup.
	return nil
}

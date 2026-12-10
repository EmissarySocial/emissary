package geocoder

import (
	"github.com/benpate/derp"
	"github.com/benpate/geo"
	geogolang "github.com/codingsince1985/geo-golang"
	"github.com/codingsince1985/geo-golang/openstreetmap"
)

// OpenStreetMap geocodes addresses using the public OpenStreetMap Nominatim service
type OpenStreetMap struct{}

// NewOpenStreetMap returns a OpenStreetMap geocoder
func NewOpenStreetMap() OpenStreetMap {
	return OpenStreetMap{}
}

// GeocodeAddress resolves a free-text address into a geo.Address. Implements the AddressGeocoder interface.
func (geocoder OpenStreetMap) GeocodeAddress(address string) (point geo.Address, err error) {

	const location = "service.geocoder.OpenStreetMap.GeocodeAddress"

	result, err := openstreetmap.Geocoder().Geocode(address)

	if err != nil {
		return geo.Address{}, derp.Wrap(err, location, "Geocoding address", address)
	}

	return mapOpenStreetMapLocation(address, result)
}

// mapOpenStreetMapLocation converts a geo-golang result into a geo.Address, or NotFound when there is no result
func mapOpenStreetMapLocation(address string, result *geogolang.Location) (geo.Address, error) {

	const location = "service.geocoder.mapOpenStreetMapLocation"

	// RULE: geo-golang returns a nil Location with no error when Nominatim finds nothing
	if result == nil {
		return geo.Address{}, derp.NotFound(location, "Address not found", address)
	}

	return geo.Address{
		Formatted: address,
		Longitude: result.Lng,
		Latitude:  result.Lat,
	}, nil
}

package geocoder

import (
	"github.com/benpate/derp"
	"github.com/benpate/geo"
	"github.com/benpate/remote"
	"github.com/benpate/rosetta/mapof"
)

// IP2LOCATIONIO geocodes IP addresses using the IP2Location.io service
type IP2LOCATIONIO struct {
	apiKey string
}

// NewIP2LOCATIONIO returns a IP2LOCATIONIO geocoder
func NewIP2LOCATIONIO(apiKey string) IP2LOCATIONIO {
	return IP2LOCATIONIO{
		apiKey: apiKey,
	}
}

// GeocodeNetwork resolves an IP address into approximate coordinates. Implements the NetworkGeocoder interface.
func (geocoder IP2LOCATIONIO) GeocodeNetwork(ipAddress string) (point geo.Point, err error) {

	const location = "geocode.IP2LOCATIONIO.GeocodeNetwork"

	result := mapof.NewAny()

	if err := geocoder.request(ipAddress, &result).Send(); err != nil {
		return geo.NewPoint(0, 0), derp.Wrap(err, location, "Calling IP2LOCATIONIO")
	}

	// Errors (an invalid address, an invalid key, a used-up quota) come back as an "error" object
	if errorInfo := result.GetMap("error"); len(errorInfo) > 0 {
		return geo.NewPoint(0, 0), derp.Internal(location, "IP2Location.io returned an error", errorInfo.GetString("error_message"))
	}

	longitude := result.GetFloat("longitude")
	latitude := result.GetFloat("latitude")

	if (longitude == 0) || (latitude == 0) {
		return geo.NewPoint(0, 0), derp.Internal(location, "No results found for this IP address", ipAddress)
	}

	return geo.NewPoint(longitude, latitude), nil
}

// request builds the lookup for one IP address. The key is optional: without one, the service
// answers up to 1,000 lookups a day; with a key (the free plan included), the plan's limits apply.
func (geocoder IP2LOCATIONIO) request(ipAddress string, result *mapof.Any) *remote.Transaction {

	transaction := remote.Get("https://api.ip2location.io/").
		Query("ip", ipAddress).
		Result(result)

	if geocoder.apiKey != "" {
		transaction.Query("key", geocoder.apiKey)
	}

	return transaction
}

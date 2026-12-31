package geocoder

import (
	"github.com/benpate/derp"
	"github.com/benpate/geo"
	"github.com/benpate/remote"
	"github.com/benpate/rosetta/mapof"
)

// IPAPICOM geocodes IP addresses using the ip-api.com service
type IPAPICOM struct {
	apiKey string
}

// NewIPAPICOM returns a IPAPICOM geocoder
func NewIPAPICOM(apiKey string) IPAPICOM {
	return IPAPICOM{
		apiKey: apiKey,
	}
}

// GeocodeNetwork resolves an IP address into approximate coordinates. Implements the NetworkGeocoder interface.
func (geocoder IPAPICOM) GeocodeNetwork(ipAddress string) (point geo.Point, err error) {

	const location = "geocode.IPAPICOM.GeocodeNetwork"

	result := mapof.NewAny()

	if err := geocoder.request(ipAddress, &result).Send(); err != nil {
		return geo.Point{}, derp.Wrap(err, location, "Calling IPAPICOM")
	}

	latitude := result.GetFloat("lat")
	longitude := result.GetFloat("lon")

	return geo.NewPoint(longitude, latitude), nil
}

// request builds the lookup for one IP address: the Pro endpoint with the key when one is set,
// and otherwise the free endpoint, which is plain HTTP only.
func (geocoder IPAPICOM) request(ipAddress string, result *mapof.Any) *remote.Transaction {

	if geocoder.apiKey == "" {
		return remote.Get("http://ip-api.com/json/" + ipAddress).Result(result) // NOSONAR:S5332 This is required for the non-members API
	}

	return remote.Get("https://pro.ip-api.com/json/"+ipAddress).
		Query("key", geocoder.apiKey).
		Result(result)
}

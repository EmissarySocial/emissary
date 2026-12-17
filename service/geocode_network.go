package service

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service/geocoder"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/geo"
	"github.com/benpate/rosetta/convert"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/turbine/queue"
)

// GeocodeNetwork resolves IP addresses into approximate coordinates, using this Domain's configured provider
type GeocodeNetwork struct {
	connectionService *Connection
	queue             *queue.Queue
	hostname          string
}

// NewGeocodeNetwork returns a fully initialized GeocodeNetwork service
func NewGeocodeNetwork(connectionService *Connection, queue *queue.Queue, hostname string) GeocodeNetwork {
	return GeocodeNetwork{
		connectionService: connectionService,
		queue:             queue,
		hostname:          hostname,
	}
}

// Geocode returns the approximate coordinates of the provided IP address
func (service GeocodeNetwork) Geocode(session data.Session, ipAddress string) (geo.Point, error) {

	const location = "service.GeocodeNetwork.Geocode"

	// Get IP geocoder
	geocoder := service.getGeocoder(session)

	// Get coordinates for this IP address
	point, err := geocoder.GeocodeNetwork(ipAddress)

	if err != nil {
		return geo.Point{}, derp.Wrap(err, location, "Geocoding IP address", ipAddress)
	}

	// Success
	return point, nil
}

// getGeocoder returns the geocoder configured for this domain.
// If none is configured, then a static geocoder for Kansas City, MO is used.
func (service GeocodeNetwork) getGeocoder(session data.Session) geocoder.NetworkGeocoder {

	const location = "service.GeocodeNetwork.getGeocoder"

	// Get the geocoder connction config
	connection := model.NewConnection()

	if err := service.connectionService.LoadActiveByType(session, model.ConnectionTypeGeocodeNetwork, &connection); err != nil {
		derp.Report(derp.Wrap(err, location, "Loading geocoder"))
	}

	return newNetworkGeocoder(connection.Data)
}

// newNetworkGeocoder returns the geocoder that a Connection's data names, or a static
// geocoder for Kansas City, MO when it names no provider this service recognizes.
func newNetworkGeocoder(config mapof.Any) geocoder.NetworkGeocoder {

	switch config.GetString("provider") {

	case "FREEIPAPI":
		return geocoder.NewFREEIPAPICOM(config.GetString("apiKey"))

	case "IPAPICOM":
		return geocoder.NewIPAPICOM(config.GetString("apiKey"))

	case "IP2LOCATIONIO":
		return geocoder.NewIP2LOCATIONIO(config.GetString("apiKey"))

	case "GEOAPIFY":
		return geocoder.NewGeoapify(config.GetString("apiKey"))

	case "STATIC":
		return geocoder.NewStatic(convert.Float(config.GetString("latitude")), convert.Float(config.GetString("longitude")))
	}

	// Default to static geocoder for Kansas City, MO
	return geocoder.NewStatic(
		39.0997,
		-94.5786,
	)
}

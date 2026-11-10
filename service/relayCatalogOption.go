package service

// RelayCatalogOption modifies a RelayCatalog when it is created
type RelayCatalogOption func(*RelayCatalog)

// WithRelayCatalogPrivateIPs lets the catalog load from a private address, which only a test server uses
func WithRelayCatalogPrivateIPs() RelayCatalogOption {
	return func(catalog *RelayCatalog) {
		catalog.allowPrivateIPs = true
	}
}

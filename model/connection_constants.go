package model

/******************************************
 * Connection Types
 * defines that specific roles that a
 * provider fulfills.
 ******************************************/

// ConnectionTypeGeocodeAddress represents a connection that geocodes individual physical addresses (and often place names)
const ConnectionTypeGeocodeAddress = "GEOCODE-ADDRESS"

// ConnectionTypeGeocodeAutocomplete represents a connection that searches addresses / place names
const ConnectionTypeGeocodeAutocomplete = "GEOCODE-AUTOCOMPLETE"

// ConnectionTypeGeocodeNetwork represents a connection that geocodes individual IP addresses
const ConnectionTypeGeocodeNetwork = "GEOCODER-NETWORK"

// ConnectionTypeGeocodeTiles represents an API connection to a map tile provider
const ConnectionTypeGeocodeTiles = "GEOCODE-TILES"

// ConnectionTypeGeocodeTimezone represents an API connection to a timezone provider
const ConnectionTypeGeocodeTimezone = "GEOCODE-TIMEZONE"

// ConnectionTypeNetwork represents a connection that can be used to bridge to other networks
const ConnectionTypeNetwork = "NETWORK"

// ConnectionTypeImage represents a connection that can be used to generate images
const ConnectionTypeImage = "IMAGE"

// ConnectionTypeTranslate represents a connection that machine-translates posts into other languages
const ConnectionTypeTranslate = "TRANSLATE"

// ConnectionTypeUserPayment represents a connection that can take payments for users
const ConnectionTypeUserPayment = "USER-PAYMENT"

/******************************************
 * Provider Definitions
 * definitions of the services that have
 * been implemented in the system.
 ******************************************/

// ConnectionProviderBluesky represents a bridge to the Bluesky service (https://blueskyweb.xyz)
// via Bridgy Fed (https://fed.brid.gy/)
const ConnectionProviderBluesky = "BLUE-SKY"

// ConnectionProviderGeocodeAddress represents an API connection to a physical address geocoder
const ConnectionProviderGeocodeAddress = "GEOCODE-ADDRESS"

// ConnectionProviderGeocodeAutocomplete represents and API connection to a geocode autocomplete provider
const ConnectionProviderGeocodeAutocomplete = "GEOCODE-AUTOCOMPLETE"

// ConnectionProviderGeocodeNetwork represents a connection to an IP address geocoder.
const ConnectionProviderGeocodeNetwork = "GEOCODE-NETWORK"

// ConnectionProviderGeocodeTimezone represents a connection to a timezone geocoder.
const ConnectionProviderGeocodeTimezone = "GEOCODE-TIMEZONE"

// ConnectionProviderGeocodeTiles represents a connection to a map tile provider.
const ConnectionProviderGeocodeTiles = "GEOCODE-TILES"

// ConnectionProviderGiphy represents an API connection to the https://giphy.com service
// for generating animated GIFs.
const ConnectionProviderGiphy = "GIPHY"

// ConnectionProviderStripe represents an API connection to the https://stripe.com service
// for processing payments, using direct API keys.
// const ConnectionProviderStripe = "STRIPE"

// ConnectionProviderStripeConnect represents an API connection to the https://stripe.com service
// for processing payments, using the Stripe Connect / OAuth authentication.
const ConnectionProviderStripeConnect = "STRIPE-CONNECT"

// ConnectionProviderTranslate represents an API connection to a machine-translation service,
// such as DeepL or LibreTranslate.
const ConnectionProviderTranslate = "TRANSLATE"

// ConnectionProviderUnsplash represents an API connection to the https://unsplash.com service
// for generating photographs.
const ConnectionProviderUnsplash = "UNSPLASH"

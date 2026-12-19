//go:build localonly

package geocoder

import (
	"testing"
)

// TestIP2LOCATIONIO exercises the IP2Location.io geocoder against the shared network suite
func TestIP2LOCATIONIO(t *testing.T) {
	encoder := NewIP2LOCATIONIO("")
	testGeocodeNetwork(t, encoder)
}

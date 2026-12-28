package tests

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
)

// TestPlacemark_SaveRequiresCoordinates verifies that a Qwertylicious Place is saved only
// with the coordinates the map needs, whichever way they were chosen (BUG-006130).
func TestPlacemark_SaveRequiresCoordinates(t *testing.T) {

	loaded := loadGroup(t, templateGroup{Name: "qwertylicious", Locations: []string{emissaryTemplates, "../../qwertylicious"}})
	template, err := loaded.Templates.Load("qwerty-placemark")
	require.NoError(t, err)

	// normalize runs the same schema check that Stream.save runs before it stores a Place
	normalize := func(latitude float64, longitude float64, formatted string) error {
		stream := model.NewStream()
		stream.TemplateID = template.TemplateID
		stream.Label = "QA-TC-311"
		stream.Location.Latitude = latitude
		stream.Location.Longitude = longitude
		stream.Location.Formatted = formatted
		_, err := template.Schema.Normalize(&stream)
		return err
	}

	// RULE: A Place with no location at all is refused
	require.Error(t, normalize(0, 0, ""), "a Place with no location must not save")

	// RULE: An address that was typed but never chosen leaves no coordinates, and is refused
	require.Error(t, normalize(0, 0, "Tyrolean Tank Hollywood Sign Viewpoint"))

	// RULE: One coordinate is not a place on the map
	require.Error(t, normalize(34.1341, 0, "Hollywood Sign"))
	require.Error(t, normalize(0, -118.3215, "Hollywood Sign"))

	// A place chosen from the list saves with its address and coordinates
	require.NoError(t, normalize(34.1341, -118.3215, "Hollywood Sign, Los Angeles, CA"))

	// "My Current Location" saves coordinates with no address text
	require.NoError(t, normalize(34.1341, -118.3215, ""))
}

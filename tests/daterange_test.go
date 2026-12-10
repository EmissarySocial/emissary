package tests

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/schema"
	"github.com/stretchr/testify/require"
)

// TestDateRange_TemplatesRefuseAnEndBeforeTheStart verifies that qwertylicious' dated
// Templates refuse, at save, an end before its start and a start before the year 0002.
func TestDateRange_TemplatesRefuseAnEndBeforeTheStart(t *testing.T) {

	loaded := loadGroup(t, templateGroup{
		Name:      "qwertylicious",
		Locations: []string{emissaryTemplates, "../../qwertylicious"},
	})

	tests := []struct {
		name      string
		startDate string
		endDate   string
		refusedBy string // The field whose valid-if refuses the save, or "" for none
	}{
		{name: "no end date", startDate: "2026-10-15T19:00", endDate: ""},
		{name: "end after start", startDate: "2026-10-15T19:00", endDate: "2026-10-17T19:00"},
		{name: "end equals start", startDate: "2026-10-15T19:00", endDate: "2026-10-15T19:00"},
		{name: "end before start", startDate: "2026-10-15T19:00", endDate: "2026-10-14T19:00", refusedBy: "endDate"},
		{name: "start in the year 0002", startDate: "0002-01-01T00:00", endDate: ""},
		{name: "start in the year 0001", startDate: "0001-06-01T00:00", endDate: "", refusedBy: "startDate"},
	}

	for _, templateID := range []string{"qwerty-timeline-entry", "qwerty-event"} {

		template, err := loaded.Templates.Load(templateID)
		require.NoError(t, err)

		for _, test := range tests {
			t.Run(templateID+"/"+test.name, func(t *testing.T) {

				// Build the Stream as a form would leave it
				stream := model.NewStream()
				stream.TemplateID = templateID
				stream.Label = "An Entry"
				require.True(t, stream.SetString("startDate", test.startDate))

				if test.endDate != "" {
					require.True(t, stream.SetString("endDate", test.endDate))
				}

				// Normalize it, as Stream.save does
				_, err := template.Schema.Normalize(&stream)

				if test.refusedBy == "" {
					require.NoError(t, err)
					return
				}

				// A refusal is a validation error whose root is the Template's own message,
				// which is what the form shows inline
				require.Error(t, err)
				require.True(t, derp.IsValidation(err), "expected a validation error, got %v", err)

				element, exists := template.Schema.GetElement(test.refusedBy)
				require.True(t, exists)

				stringElement, isString := element.(schema.String)
				require.True(t, isString)
				require.NotEmpty(t, stringElement.ValidIfMessage)
				require.Equal(t, stringElement.ValidIfMessage, derp.RootMessage(err))
			})
		}
	}
}

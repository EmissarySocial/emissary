package mastodon

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/stretchr/testify/require"
)

// TestApplyContentWarning pins how a client's spoiler text and sensitive flag land on a Stream
func TestApplyContentWarning(t *testing.T) {

	type expected struct {
		summary   string
		sensitive bool
	}

	tests := []struct {
		name        string
		summary     string
		sensitive   bool
		spoilerText string
		flag        bool
		want        expected
	}{
		{"new warning", "", false, "Spoilers", false, expected{"Spoilers", true}},
		{"sensitive without warning", "", false, "", true, expected{"", true}},
		{"plain post", "", false, "", false, expected{"", false}},
		{"changed warning", "Old", true, "New", false, expected{"New", true}},
		{"warning removed", "Spoilers", true, "", false, expected{"", false}},
		{"warning removed, still sensitive", "Spoilers", true, "", true, expected{"", true}},
		{"own summary kept", "Shows on the calendar", false, "", false, expected{"Shows on the calendar", false}},
		{"own summary kept when flagged", "Shows on the calendar", false, "", true, expected{"Shows on the calendar", true}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			stream := model.NewStream()
			stream.Summary = test.summary
			stream.Sensitive = test.sensitive

			applyContentWarning(&stream, test.spoilerText, test.flag)

			require.Equal(t, test.want.summary, stream.Summary)
			require.Equal(t, test.want.sensitive, stream.Sensitive)
		})
	}
}

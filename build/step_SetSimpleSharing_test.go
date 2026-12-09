package build

import (
	"io"
	"net/url"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/id"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestStepSetSimpleSharing_Post verifies what each choice writes, and that the query string on the
// form's address changes nothing.  Nothing checked shares with the domain's owners alone.
func TestStepSetSimpleSharing_Post(t *testing.T) {

	staff := primitive.NewObjectID()
	sales := primitive.NewObjectID()
	other := primitive.NewObjectID()
	everyone := model.MagicGroupIDAnonymous.Hex()
	signedIn := model.MagicGroupIDAuthenticated.Hex()
	owners := model.MagicGroupIDOwners.Hex()
	step := StepSetSimpleSharing{Role: "viewer"}

	testCases := []struct {
		name     string
		query    string
		posted   []string
		expected id.Slice
	}{
		{"everyone", "", []string{everyone}, id.Slice{model.MagicGroupIDAnonymous}},
		{"signed-in users", "", []string{signedIn}, id.Slice{model.MagicGroupIDAuthenticated}},
		{"domain owners", "", []string{owners}, id.Slice{model.MagicGroupIDOwners}},
		{"chosen groups", "", []string{staff.Hex(), sales.Hex()}, id.Slice{staff, sales}},
		{"nothing checked", "", nil, id.Slice{model.MagicGroupIDOwners}},
		{"a group, with everyone in the query", "groupIds=" + everyone, []string{staff.Hex()}, id.Slice{staff}},
		{"a group, with signed-in users in the query", "groupIds=" + signedIn, []string{staff.Hex()}, id.Slice{staff}},
		{"a group, with another group in the query", "groupIds=" + other.Hex(), []string{staff.Hex()}, id.Slice{staff}},
		{"a group, with a malformed ID in the query", "groupIds=not-an-id", []string{staff.Hex()}, id.Slice{staff}},
		{"nothing checked, with everyone in the query", "groupIds=" + everyone, nil, id.Slice{model.MagicGroupIDOwners}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {

			// Existing settings prove the step replaces this role's Groups and leaves other roles alone
			editors := id.Slice{primitive.NewObjectID()}
			stream := model.NewStream()
			stream.Groups["viewer"] = id.Slice{primitive.NewObjectID()}
			stream.Groups["editor"] = editors

			request := sharingRequest(testCase.query, url.Values{"groupIds": testCase.posted})

			require.Nil(t, step.Post(sharingBuilder(&stream, request), io.Discard))
			require.Equal(t, testCase.expected, stream.Groups["viewer"])
			require.Equal(t, editors, stream.Groups["editor"])
		})
	}
}

// TestStepSetSimpleSharing_Post_Refuses verifies that a malformed body, an unknown encoding, and a
// builder that is not a Stream all halt the pipeline
func TestStepSetSimpleSharing_Post_Refuses(t *testing.T) {

	step := StepSetSimpleSharing{Role: "viewer"}

	t.Run("a malformed ID in the body", func(t *testing.T) {
		stream := model.NewStream()
		request := sharingRequest("", url.Values{"groupIds": {"not-an-id"}})
		requireHalts(t, step.Post(sharingBuilder(&stream, request), io.Discard))
	})

	t.Run("a body that is not a form", func(t *testing.T) {
		stream := model.NewStream()
		request := sharingRequest("", url.Values{"groupIds": {model.MagicGroupIDAnonymous.Hex()}})
		request.Header.Set("Content-Type", "text/plain")
		requireHalts(t, step.Post(sharingBuilder(&stream, request), io.Discard))
	})

	t.Run("a builder that is not a Stream", func(t *testing.T) {
		requireHalts(t, step.Post(setSharingNonStreamBuilder{}, io.Discard))
	})
}

// TestStepSetSimpleSharing_CalculateValue verifies that the form shows the Stream's Groups, and
// "Domain Owners" for a Stream shared with no one
func TestStepSetSimpleSharing_CalculateValue(t *testing.T) {

	staff := primitive.NewObjectID()
	step := StepSetSimpleSharing{Role: "viewer"}

	shared := model.NewStream()
	shared.Groups["viewer"] = id.Slice{staff}
	require.Equal(t, id.Slice{staff}, step.calculateValue(&shared)["groupIds"])

	unshared := model.NewStream()
	require.Equal(t, id.Slice{model.MagicGroupIDOwners}, step.calculateValue(&unshared)["groupIds"])
}

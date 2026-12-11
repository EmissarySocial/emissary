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

// TestStepSetPrivileges_Post verifies that the posted Circles and Products replace the Stream's
// own, and that the query string on the form's address adds nothing
func TestStepSetPrivileges_Post(t *testing.T) {

	circleID := primitive.NewObjectID()
	productID := primitive.NewObjectID()
	injected := primitive.NewObjectID().Hex()

	stream := model.NewStream()
	stream.Circles["editor"] = id.Slice{primitive.NewObjectID()}
	stream.Products["editor"] = id.Slice{primitive.NewObjectID()}

	query := url.Values{
		"circles.viewer":  {injected},
		"products.buyer":  {injected},
		"not-a-privilege": {"anything"},
	}

	body := url.Values{
		"circles.viewer":  {circleID.Hex()},
		"products.viewer": {productID.Hex()},
	}

	request := sharingRequest(query.Encode(), body)

	require.Nil(t, StepSetPrivileges{}.Post(sharingBuilder(&stream, request), io.Discard))
	require.Equal(t, map[string]id.Slice{"viewer": {circleID}}, map[string]id.Slice(stream.Circles))
	require.Equal(t, map[string]id.Slice{"viewer": {productID}}, map[string]id.Slice(stream.Products))
}

// TestStepSetPrivileges_Post_Refuses verifies that a malformed field, a malformed ID, an unknown
// encoding, and a builder that is not a Stream all halt the pipeline
func TestStepSetPrivileges_Post_Refuses(t *testing.T) {

	testCases := []struct {
		name string
		body url.Values
	}{
		{"a field with no role", url.Values{"circles": {primitive.NewObjectID().Hex()}}},
		{"a field that is not a privilege", url.Values{"groups.viewer": {primitive.NewObjectID().Hex()}}},
		{"a malformed ID", url.Values{"circles.viewer": {"not-an-id"}}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			stream := model.NewStream()
			request := sharingRequest("", testCase.body)
			requireHalts(t, StepSetPrivileges{}.Post(sharingBuilder(&stream, request), io.Discard))
		})
	}

	t.Run("a body that is not a form", func(t *testing.T) {
		stream := model.NewStream()
		request := sharingRequest("", url.Values{"circles.viewer": {primitive.NewObjectID().Hex()}})
		request.Header.Set("Content-Type", "text/plain")
		requireHalts(t, StepSetPrivileges{}.Post(sharingBuilder(&stream, request), io.Discard))
	})

	t.Run("a builder that is not a Stream", func(t *testing.T) {
		requireHalts(t, StepSetPrivileges{}.Post(setSharingNonStreamBuilder{}, io.Discard))
	})
}

package build

import (
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/formdata"
	"github.com/EmissarySocial/emissary/tools/id"
	"github.com/benpate/form"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// StepSetCircleSharing's form must show what a Stream is actually shared with.  A Stream that grants
// the role to no Group is private, so its form checks "Not Shared", never "Everyone".

// TestStepSetCircleSharing_CalculateValue verifies the choice the form shows for each kind of sharing
func TestStepSetCircleSharing_CalculateValue(t *testing.T) {

	circleID := primitive.NewObjectID()
	step := StepSetCircleSharing{Role: "viewer"}

	testCases := []struct {
		name     string
		groups   id.Slice
		circles  id.Slice
		expected id.Slice
	}{
		{"public", id.Slice{model.MagicGroupIDAnonymous}, nil, id.Slice{model.MagicGroupIDAnonymous}},
		{"circles", nil, id.Slice{circleID}, id.Slice{circleID}},
		{"shared with no one", nil, nil, id.Slice{model.MagicGroupIDOwners}},
		{"owners only", id.Slice{model.MagicGroupIDOwners}, nil, id.Slice{model.MagicGroupIDOwners}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {

			stream := model.NewStream()
			stream.Groups["viewer"] = testCase.groups
			stream.Circles["viewer"] = testCase.circles

			value := step.calculateValue(&stream)
			require.Equal(t, testCase.expected, value["circles"])
		})
	}
}

// TestCircleSharingStatus verifies the menu label for a Stream shared with Circles: the Circle's name
// and icon when there is one, and a count otherwise
func TestCircleSharingStatus(t *testing.T) {

	family := primitive.NewObjectID()
	friends := primitive.NewObjectID()
	missing := primitive.NewObjectID()

	circles := []form.LookupCode{
		{Value: family.Hex(), Label: "Family", Icon: "house"},
		{Value: friends.Hex(), Label: "Friends"},
	}

	testCases := []struct {
		name      string
		circleIDs id.Slice
		label     string
		icon      string
	}{
		{"one named circle with an icon", id.Slice{family}, "Sharing: Family", "house"},
		{"one named circle without an icon", id.Slice{friends}, "Sharing: Friends", "people"},
		{"one circle not among the user's", id.Slice{missing}, "Sharing: 1 Circle", "people"},
		{"two circles", id.Slice{family, friends}, "Sharing: 2 Circles", "people"},
		{"a named group but no circles", nil, "Sharing: Groups", "people"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			result := circleSharingStatus(testCase.circleIDs, circles)
			require.Equal(t, model.SharingStatusCircles, result.Value)
			require.Equal(t, testCase.label, result.Label)
			require.Equal(t, testCase.icon, result.Icon)
		})
	}
}

// sharingRequest returns a form POST to a sharing dialog, with the given query string on its address
func sharingRequest(query string, body url.Values) *http.Request {
	request := httptest.NewRequest(http.MethodPost, "/stream/sharing?"+query, strings.NewReader(body.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return request
}

// sharingBuilder returns a Stream builder that edits the given Stream through the given request
func sharingBuilder(stream *model.Stream, request *http.Request) Stream {
	return Stream{
		_stream:            stream,
		CommonWithTemplate: CommonWithTemplate{Common: Common{_request: request}},
	}
}

// requireHalts verifies that a step halted the pipeline and reported why
func requireHalts(t *testing.T, behavior PipelineBehavior) {
	t.Helper()
	result := applyBehavior(behavior)
	require.True(t, result.Halt, "the step must halt the pipeline")
	require.Error(t, result.Error, "the step must report why it halted")
}

// TestStepSetCircleSharing_Post verifies what each choice writes, and that the query string on the
// form's address changes nothing.  "Not Shared" grants the role to no Group, and nothing checked is public.
func TestStepSetCircleSharing_Post(t *testing.T) {

	circleID := primitive.NewObjectID()
	otherID := primitive.NewObjectID()
	everyone := model.MagicGroupIDAnonymous.Hex()
	notShared := model.MagicGroupIDOwners.Hex()
	step := StepSetCircleSharing{Role: "viewer"}

	testCases := []struct {
		name    string
		query   string
		posted  []string
		groups  id.Slice
		circles id.Slice
	}{
		{"everyone", "", []string{everyone}, id.Slice{model.MagicGroupIDAnonymous}, id.NewSlice()},
		{"not shared", "", []string{notShared}, id.NewSlice(), id.NewSlice()},
		{"a circle", "", []string{circleID.Hex()}, id.NewSlice(), id.Slice{circleID}},
		{"nothing checked", "", nil, id.Slice{model.MagicGroupIDAnonymous}, id.NewSlice()},
		{"a circle, with everyone in the query", "circles=" + everyone, []string{circleID.Hex()}, id.NewSlice(), id.Slice{circleID}},
		{"a circle, with another circle in the query", "circles=" + otherID.Hex(), []string{circleID.Hex()}, id.NewSlice(), id.Slice{circleID}},
		{"a circle, with a malformed ID in the query", "circles=not-an-id", []string{circleID.Hex()}, id.NewSlice(), id.Slice{circleID}},
		{"not shared, with a circle in the query", "circles=" + otherID.Hex(), []string{notShared}, id.NewSlice(), id.NewSlice()},
		{"nothing checked, with a circle in the query", "circles=" + otherID.Hex(), nil, id.Slice{model.MagicGroupIDAnonymous}, id.NewSlice()},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {

			stream := model.NewStream()
			stream.Groups["viewer"] = id.Slice{model.MagicGroupIDAnonymous}
			stream.Circles["viewer"] = id.Slice{primitive.NewObjectID()}

			request := sharingRequest(testCase.query, url.Values{"circles": testCase.posted})

			require.Nil(t, step.Post(sharingBuilder(&stream, request), io.Discard))
			require.Equal(t, testCase.groups, stream.Groups["viewer"])
			require.Equal(t, testCase.circles, stream.Circles["viewer"])
		})
	}
}

// TestStepSetCircleSharing_Post_Multipart verifies that a multipart body is read, whether or not an
// earlier step parsed it first, as atlas-post's "edit" step does before this one runs
func TestStepSetCircleSharing_Post_Multipart(t *testing.T) {

	circleID := primitive.NewObjectID()
	step := StepSetCircleSharing{Role: "viewer"}

	for _, parsedFirst := range []bool{false, true} {

		var body strings.Builder
		writer := multipart.NewWriter(&body)
		require.NoError(t, writer.WriteField("circles", circleID.Hex()))
		require.NoError(t, writer.Close())

		request := httptest.NewRequest(http.MethodPost, "/stream/edit?circles="+model.MagicGroupIDAnonymous.Hex(), strings.NewReader(body.String()))
		request.Header.Set("Content-Type", writer.FormDataContentType())

		if parsedFirst {
			_, err := formdata.Parse(request)
			require.NoError(t, err)
		}

		stream := model.NewStream()
		require.Nil(t, step.Post(sharingBuilder(&stream, request), io.Discard), "parsed first: %v", parsedFirst)
		require.Equal(t, id.Slice{circleID}, stream.Circles["viewer"], "parsed first: %v", parsedFirst)
		require.Empty(t, stream.Groups["viewer"], "parsed first: %v", parsedFirst)
	}
}

// TestStepSetCircleSharing_Post_Refuses verifies that a malformed body, an unknown encoding, and a
// builder that is not a Stream all halt the pipeline
func TestStepSetCircleSharing_Post_Refuses(t *testing.T) {

	step := StepSetCircleSharing{Role: "viewer"}

	t.Run("a malformed ID in the body", func(t *testing.T) {
		stream := model.NewStream()
		request := sharingRequest("", url.Values{"circles": {"not-an-id"}})
		requireHalts(t, step.Post(sharingBuilder(&stream, request), io.Discard))
	})

	t.Run("a body that is not a form", func(t *testing.T) {
		stream := model.NewStream()
		request := sharingRequest("", url.Values{"circles": {model.MagicGroupIDAnonymous.Hex()}})
		request.Header.Set("Content-Type", "text/plain")
		requireHalts(t, step.Post(sharingBuilder(&stream, request), io.Discard))
	})

	t.Run("a builder that is not a Stream", func(t *testing.T) {
		requireHalts(t, step.Post(setSharingNonStreamBuilder{}, io.Discard))
	})
}

// TestStepSetCircleSharing_Post_GetOnly verifies that a step limited to GET writes nothing on POST
func TestStepSetCircleSharing_Post_GetOnly(t *testing.T) {

	stream := model.NewStream()
	stream.Circles["viewer"] = id.Slice{primitive.NewObjectID()}
	before := stream.Circles["viewer"]

	request := sharingRequest("", url.Values{"circles": {model.MagicGroupIDAnonymous.Hex()}})
	step := StepSetCircleSharing{Role: "viewer", Method: "get"}

	require.Nil(t, applyBehavior(step.Post(sharingBuilder(&stream, request), io.Discard)).Error)
	require.Equal(t, before, stream.Circles["viewer"])
	require.Empty(t, stream.Groups["viewer"])
}

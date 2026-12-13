package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/realtime"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/derp"
	"github.com/benpate/steranko"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestServerSentEvent_HeadReturnsHeadersWithoutStreaming verifies that HEAD answers with the
// event-stream headers and returns, instead of registering a broker client and holding the connection.
func TestServerSentEvent_HeadReturnsHeadersWithoutStreaming(t *testing.T) {

	request := httptest.NewRequest(http.MethodHead, "https://example.com/albums/sse", nil)
	recorder := httptest.NewRecorder()
	ctx := &steranko.Context{Context: echo.New().NewContext(request, recorder)}

	// A zero Factory has no broker, so reaching it would panic: a clean return proves it never is
	err := serverSentEvent(ctx, &service.Factory{}, primitive.NewObjectID(), realtime.TopicUpdated)

	require.NoError(t, err)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, model.MimeTypeEventStream, recorder.Header().Get("Content-Type"))
	require.Equal(t, "no-store", recorder.Header().Get("Cache-Control"))
	require.Empty(t, recorder.Body.String())
}

// TestServerSentEvent_MLS_RefusesAUserTheDomainBars verifies that the MLS stream answers 403, before
// any header is written, when the Domain's MLS mode does not allow the User.
func TestServerSentEvent_MLS_RefusesAUserTheDomainBars(t *testing.T) {

	request := httptest.NewRequest(http.MethodGet, "https://example.com/@me/sse/inbox/direct-messages/mls", nil)
	recorder := httptest.NewRecorder()
	ctx := &steranko.Context{Context: echo.New().NewContext(request, recorder)}

	// A zero Factory caches a new Domain, whose MLS mode is NONE
	user := model.NewUser()
	err := ServerSentEvent_Me_Inbox_DirectMessage_MLS(ctx, &service.Factory{}, nil, &user)

	require.Error(t, err)
	require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))
	require.Empty(t, recorder.Header().Get("Content-Type"))
	require.Empty(t, recorder.Body.String())
}

// TestServerSentEvent_MLS_AllowsTheOwner verifies that the domain owner passes the MLS check even
// when the mode is NONE. HEAD answers without opening the stream, so no broker is needed.
func TestServerSentEvent_MLS_AllowsTheOwner(t *testing.T) {

	request := httptest.NewRequest(http.MethodHead, "https://example.com/@me/sse/inbox/direct-messages/mls", nil)
	recorder := httptest.NewRecorder()
	ctx := &steranko.Context{Context: echo.New().NewContext(request, recorder)}

	user := model.NewUser()
	user.IsOwner = true
	err := ServerSentEvent_Me_Inbox_DirectMessage_MLS(ctx, &service.Factory{}, nil, &user)

	require.NoError(t, err)
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, model.MimeTypeEventStream, recorder.Header().Get("Content-Type"))
}

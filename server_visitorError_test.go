package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/benpate/derp"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
)

// TestErrorHandler_HidesServerFailuresFromVisitors shows a public visitor, or a remote server, only the
// status text for a 5xx, while a 4xx keeps its message
func TestErrorHandler_HidesServerFailuresFromVisitors(t *testing.T) {

	// send runs one error through the handler, as a page or ActivityPub request to a public host
	send := func(err error, accept string) *httptest.ResponseRecorder {
		e := echo.New()
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, "https://social.example/@alice", nil)
		if accept != "" {
			request.Header.Set("Accept", accept)
		}
		errorHandler(err, e.NewContext(request, recorder))
		return recorder
	}

	failure := derp.Wrap(derp.Internal("database", "server selection timeout at mongo.internal:27017"), "service.Stream", "Loading stream 6ab03bc05a17f37157bf5d2f")
	refusal := derp.NotFound("handler", "Page not found")

	// A web page
	recorder := send(failure, "")
	require.Equal(t, http.StatusInternalServerError, recorder.Code)
	require.Equal(t, "Internal Server Error", recorder.Body.String())

	recorder = send(refusal, "")
	require.Equal(t, http.StatusNotFound, recorder.Code)
	require.Equal(t, "Page not found", recorder.Body.String())

	// An ActivityPub request
	recorder = send(failure, "application/activity+json")
	require.Equal(t, http.StatusInternalServerError, recorder.Code)
	require.JSONEq(t, `{"statusCode":500,"message":"Internal Server Error"}`, recorder.Body.String())
	require.NotContains(t, recorder.Body.String(), "mongo")

	recorder = send(refusal, "application/activity+json")
	require.JSONEq(t, `{"statusCode":404,"message":"Page not found"}`, recorder.Body.String())
}

// TestVisitorErrorMessage keeps the real status text for each server failure
func TestVisitorErrorMessage(t *testing.T) {
	require.Equal(t, "Bad Gateway", visitorErrorMessage(derp.BadGateway("x", "upstream at 10.0.0.5 refused")))
	require.Equal(t, "Not Implemented", visitorErrorMessage(derp.NotImplemented("x", "missing step")))
	require.Equal(t, "Forbidden thing", visitorErrorMessage(derp.Forbidden("x", "Forbidden thing")))
}

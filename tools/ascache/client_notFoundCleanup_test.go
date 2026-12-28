package ascache

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// failingAfterServer is a cache database that opens a few sessions, then fails every later one
type failingAfterServer struct {
	*fakeServer
	remaining int // Sessions still allowed to open
}

// Session opens while any remain, then fails, as a database lost mid-request would
func (server *failingAfterServer) Session(ctx context.Context) (data.Session, error) {

	if server.remaining <= 0 {
		return nil, derp.Internal("ascache.failingAfterServer", "Synthetic failure")
	}

	server.remaining--
	return server.fakeServer.Session(ctx)
}

// TestClient_Load_NotFoundSurvivesFailedCleanup keeps the origin's 404 when removing the cached copy fails
func TestClient_Load_NotFoundSurvivesFailedCleanup(t *testing.T) {

	origin := &failingClient{countingClient: countingClient{maxAge: 3600}, code: http.StatusNotFound}
	server := &failingAfterServer{fakeServer: newFakeServer(), remaining: 1}
	client := New(origin, nil, server, "Application", primitive.NilObjectID, "test.example", WithFailureMemo(NewFailureMemo(time.Minute)))

	_, err := client.Load("https://gone.example/post", WithWriteOnly(), WithMinAge(0))
	require.Error(t, err)
	require.Zero(t, server.remaining, "the cleanup must have tried, and failed, to connect")
	require.True(t, derp.IsNotFound(err), "a gone document must still read as gone, not %d", derp.ErrorCode(err))
}

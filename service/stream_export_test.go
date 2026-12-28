package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/tools/id"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestStream_ExportDocument_ErrorNamesOnlyTheStreamID confirms that a Stream that cannot be encoded is
// named by its ID. A channel is the one value json.Marshal always refuses.
func TestStream_ExportDocument_ErrorNamesOnlyTheStreamID(t *testing.T) {

	userID := primitive.NewObjectID()

	stream := newPrivateStream()
	stream.ParentIDs = id.Slice{userID}
	stream.Data["unencodable"] = make(chan int)

	service, session := newStreamWebFingerService(nil, stream)

	_, err := service.ExportDocument(session, userID, stream.StreamID)
	requireStreamNamedByID(t, err, stream.StreamID)
	require.Equal(t, "Marshaling Stream", derp.Message(err))
}

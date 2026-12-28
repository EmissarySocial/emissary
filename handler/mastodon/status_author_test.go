package mastodon

import (
	"net/http"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestRequireStatusAuthor refuses a Stream with no author with a 422, and passes one that has an author
func TestRequireStatusAuthor(t *testing.T) {

	sitePage := model.NewStream()
	err := requireStatusAuthor(&sitePage, "test")
	require.Equal(t, http.StatusUnprocessableEntity, derp.ErrorCode(err), "a site page is not a status")

	post := model.NewStream()
	post.AttributedTo.UserID = primitive.NewObjectID()
	require.NoError(t, requireStatusAuthor(&post, "test"))
}

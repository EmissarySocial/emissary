package mastodon

import (
	"net/http"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
)

// TestLoadCallerMedia_InvalidID answers 404 for an ID that cannot name media, before touching the database
func TestLoadCallerMedia_InvalidID(t *testing.T) {

	_, err := loadCallerMedia(nil, nil, model.NewAuthorization(), "not-a-media-id")
	require.Error(t, err)
	require.Equal(t, http.StatusNotFound, derp.ErrorCode(err))
}

// TestMediaLookupError keeps 404 for missing media, and a database failure as a server error
func TestMediaLookupError(t *testing.T) {

	missing := mediaLookupError(derp.NotFound("test", "No such record"), "test", "abc")
	require.Equal(t, http.StatusNotFound, derp.ErrorCode(missing))

	failure := mediaLookupError(derp.Internal("test", "Database unreachable"), "test", "abc")
	require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(failure), "a lost database is not 'media not found'")
}

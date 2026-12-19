package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
)

// TestImport_ImportAttachments_NoToken refuses an Import with no OAuth token instead of panicking
func TestImport_ImportAttachments_NoToken(t *testing.T) {

	record := model.NewImport()
	item := model.NewImportItem()
	stream := model.NewStream()

	var err error
	require.NotPanics(t, func() {
		err = (&Import{}).ImportAttachments(nil, &record, &item, &stream)
	})
	require.True(t, derp.IsBadRequest(err))
}

// TestAttachment_Import_NoToken refuses an Import with no OAuth token instead of panicking
func TestAttachment_Import_NoToken(t *testing.T) {

	record := model.NewImport()
	item := model.NewImportItem()

	var err error
	require.NotPanics(t, func() {
		_, _, _, _, err = (&Attachment{}).Import(nil, &record, &item, record.ImportID, []byte(`{}`))
	})
	require.True(t, derp.IsBadRequest(err))
}

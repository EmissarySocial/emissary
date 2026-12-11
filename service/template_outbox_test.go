package service

import (
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/rosetta/mapof"
	"github.com/stretchr/testify/require"
)

// TestOutboxTemplateID confirms that mapped types use the map, and everything else falls back to outbox-message
func TestOutboxTemplateID(t *testing.T) {

	outbox := model.NewTemplate("test-outbox", nil)
	outbox.OutboxMap = mapof.String{"Article": "article-markdown"}

	service := Template{templates: map[string]model.Template{"test-outbox": outbox}}

	require.Equal(t, "article-markdown", service.OutboxTemplateID("test-outbox", "Article"))
	require.Equal(t, DefaultOutboxTemplateID, service.OutboxTemplateID("test-outbox", "Audio"))
	require.Equal(t, DefaultOutboxTemplateID, service.OutboxTemplateID("missing-outbox", "Note"))
}

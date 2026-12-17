package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	emissarytemplates "github.com/EmissarySocial/emissary/tools/templates"
	"github.com/stretchr/testify/require"
)

// TestTemplateLoad_MissingParentPublishesNothing keeps every Template out of a reload when one
// cannot inherit its parent, as a failed validation does, instead of publishing it half-built
func TestTemplateLoad_MissingParentPublishesNothing(t *testing.T) {

	// A shipped Template that extends nothing, and a copy of it that extends a Template nobody defined
	source := "../_embed/templates/stream-waitlist-entry"
	embedded := fstest.MapFS{}

	entries, err := os.ReadDir(source)
	require.NoError(t, err)

	for _, entry := range entries {

		data, err := os.ReadFile(filepath.Join(source, entry.Name()))
		require.NoError(t, err)

		embedded["_embed/test/healthy/"+entry.Name()] = &fstest.MapFile{Data: data}

		if entry.Name() == "template.hjson" {
			data = []byte(strings.Replace(string(data), "templateId: waitlist-entry", "templateId: orphaned-entry\n\textends: [\"no-such-parent\"]", 1))
		}

		embedded["_embed/test/orphaned/"+entry.Name()] = &fstest.MapFile{Data: data}
	}

	funcMap := emissarytemplates.FuncMap(nullIconProvider{})
	filesystemService := NewFilesystem(embedded)
	emailService := NewServerEmail(filesystemService, funcMap, nil)
	theme := NewTheme(nil, nil, nil)

	// Start empty, since a first load halts the process on any failure
	embedded["_embed/empty/.keep"] = &fstest.MapFile{}
	service := NewTemplate(filesystemService, &Registration{}, &emailService, &theme, &Widget{}, funcMap, refreshTestLocation("empty"))

	// Reload as a running server does, where a failure is reported and never halts the process
	service.reloadLock.Lock()
	service.locations = refreshTestLocation("test")
	service.loadTemplates(false)
	service.reloadLock.Unlock()

	_, orphanedPublished := service.templates["orphaned-entry"]
	require.False(t, orphanedPublished, "a Template whose parent is missing must never go live")

	_, healthyPublished := service.templates["waitlist-entry"]
	require.False(t, healthyPublished, "a failed inheritance publishes no Templates, as a failed validation does")
}

// TestTemplateLoad_HealthyTemplatePublishes confirms the Template copied above loads on its own,
// so the test above fails for the missing parent and nothing else
func TestTemplateLoad_HealthyTemplatePublishes(t *testing.T) {

	source := "../_embed/templates/stream-waitlist-entry"
	embedded := fstest.MapFS{"_embed/empty/.keep": &fstest.MapFile{}}

	entries, err := os.ReadDir(source)
	require.NoError(t, err)

	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(source, entry.Name()))
		require.NoError(t, err)
		embedded["_embed/test/healthy/"+entry.Name()] = &fstest.MapFile{Data: data}
	}

	funcMap := emissarytemplates.FuncMap(nullIconProvider{})
	filesystemService := NewFilesystem(embedded)
	emailService := NewServerEmail(filesystemService, funcMap, nil)
	theme := NewTheme(nil, nil, nil)
	service := NewTemplate(filesystemService, &Registration{}, &emailService, &theme, &Widget{}, funcMap, refreshTestLocation("empty"))

	service.reloadLock.Lock()
	service.locations = refreshTestLocation("test")
	service.loadTemplates(false)
	service.reloadLock.Unlock()

	_, published := service.templates["waitlist-entry"]
	require.True(t, published)
}

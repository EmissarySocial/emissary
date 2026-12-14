package service

import (
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"
)

// TestTemplate_Add_ZeroService adds a Template to a service that was never initialized, instead of panicking
func TestTemplate_Add_ZeroService(t *testing.T) {

	service := Template{}
	filesystem := fstest.MapFS{"view.html": {Data: []byte(`<main>{{.}}</main>`)}}

	require.NotPanics(t, func() {
		require.NoError(t, service.Add("article", filesystem, []byte(`{templateId:"article"}`)))
	})

	require.Contains(t, service.templatePrep, "article")
	require.Equal(t, "article", service.templateFolders["article"])
}

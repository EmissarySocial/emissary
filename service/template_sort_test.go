package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestTemplateSort_FolderUsesRank confirms that the shipped folder declares the rank order its views display (BUG-233)
func TestTemplateSort_FolderUsesRank(t *testing.T) {

	templateService := loadEmbeddedTemplates(t)

	folder, err := templateService.Load("folder")
	require.NoError(t, err)

	require.Equal(t, "rank", folder.ChildSortType)
	require.False(t, folder.IsChildSortDescending())
}

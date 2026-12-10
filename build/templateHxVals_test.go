package build

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

// hxValsWithAction matches an `hx-vals` attribute that holds a template action
var hxValsWithAction = regexp.MustCompile(`hx-vals=('[^']*\{\{[^']*'|"[^"]*\{\{[^"]*")`)

// TestTemplates_NoFederatedValueInHxVals confirms the folders that draw federated content write no
// template value into `hx-vals`, where HTML escaping does not protect the JSON (see _embed/templates/AGENTS.md)
func TestTemplates_NoFederatedValueInHxVals(t *testing.T) {

	for _, folder := range []string{"base-social", "user-inbox", "user-notifications", "stream-outbox-message"} {

		paths, err := filepath.Glob(filepath.Join("..", "_embed", "templates", folder, "*.html"))
		require.NoError(t, err)
		require.NotEmpty(t, paths, folder)

		for _, path := range paths {
			content, err := os.ReadFile(path) // #nosec G304 -- a path globbed from this repository's own templates
			require.NoError(t, err)
			require.Empty(t, hxValsWithAction.FindAllString(string(content), -1), path)
		}
	}
}

// scriptWithAction matches a `script` attribute that holds a template action
var scriptWithAction = regexp.MustCompile(`script=('[^']*\{\{[^']*'|"[^"]*\{\{[^"]*")`)

// inlineHyperscript matches an inline hyperscript block, capturing its source
var inlineHyperscript = regexp.MustCompile(`(?s)<script[^>]*type="text/hyperscript"[^>]*>(.*?)</script>`)

// templateAction matches one template action, capturing its expression
var templateAction = regexp.MustCompile(`\{\{-?\s*(.*?)\s*-?\}\}`)

// localHyperscriptValues are the expressions allowed in hyperscript source: local IDs, indexes,
// booleans, control actions that print nothing, and the token-format Token
var localHyperscriptValues = []string{
	"$builder.IsAuthenticated",
	"$document.Metadata.HashedID",
	"$id",
	"$index",
	"$message.ID",
	"$streamID",
	".MessageID.Hex",
	".StreamID",
	".Token",
	"end",
	"if .UserCan `sort`",
}

// embeddedFiles returns every file under _embed with one of the extensions, except the vendored resources
func embeddedFiles(t *testing.T, extensions ...string) []string {
	t.Helper()

	result := make([]string, 0)

	err := filepath.WalkDir(filepath.Join("..", "_embed"), func(path string, entry fs.DirEntry, err error) error {

		if err != nil {
			return err
		}

		if entry.IsDir() && (entry.Name() == "resources") {
			return filepath.SkipDir
		}

		if slices.Contains(extensions, filepath.Ext(path)) {
			result = append(result, path)
		}

		return nil
	})

	require.NoError(t, err)
	require.NotEmpty(t, result)
	return result
}

// TestTemplates_OnlyLocalValuesInHyperscript confirms every template writes only local values into
// hyperscript source, where HTML escaping does not protect it (see _embed/templates/AGENTS.md)
func TestTemplates_OnlyLocalValuesInHyperscript(t *testing.T) {

	for _, path := range embeddedFiles(t, ".html") {

		content, err := os.ReadFile(path) // #nosec G304 -- a path walked from this repository's own templates
		require.NoError(t, err)

		sources := scriptWithAction.FindAllString(string(content), -1)

		for _, block := range inlineHyperscript.FindAllStringSubmatch(string(content), -1) {
			sources = append(sources, block[1])
		}

		for _, source := range sources {
			for _, action := range templateAction.FindAllStringSubmatch(source, -1) {
				require.Contains(t, localHyperscriptValues, action[1], "%s: %s", path, action[0])
			}
		}
	}
}

// TestTemplates_NoGoToURL confirms no template or behavior uses `go to url`, whose naked URL ends at a space
func TestTemplates_NoGoToURL(t *testing.T) {

	for _, path := range embeddedFiles(t, ".html", "._hs") {
		content, err := os.ReadFile(path) // #nosec G304 -- a path walked from this repository's own templates
		require.NoError(t, err)
		require.NotContains(t, string(content), "go to url", path)
	}
}

// TestHyperscriptPatterns pins what the patterns find
func TestHyperscriptPatterns(t *testing.T) {
	require.True(t, scriptWithAction.MatchString(`script="on click go to url '{{.Object}}'"`))
	require.False(t, scriptWithAction.MatchString(`data-href="{{.Object}}" script="on click set window.location to my @data-href"`))
	require.Equal(t, ".Object", templateAction.FindStringSubmatch(`'{{- .Object -}}'`)[1])
	require.Equal(t, "\n\tset x to 1\n", inlineHyperscript.FindStringSubmatch("<script type=\"text/hyperscript\">\n\tset x to 1\n</script>")[1])
}

// TestHxValsWithAction pins what the pattern finds
func TestHxValsWithAction(t *testing.T) {
	require.True(t, hxValsWithAction.MatchString(`hx-vals='{"type":"Like", "url":"{{$url}}"}'`))
	require.True(t, hxValsWithAction.MatchString(`hx-vals="{'stateId':{{$stateID}}}"`))
	require.False(t, hxValsWithAction.MatchString(`hx-vals='{"type":"Like", "exists":true}'`))
	require.False(t, hxValsWithAction.MatchString(`hx-post="/x?url={{$url | urlquery}}" hx-vals='{"a":1}'`))
}

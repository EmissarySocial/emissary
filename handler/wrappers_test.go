package handler

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestCanonicalProfileURL_KeepsQuery pins that forwarding a profile request from its UserID to
// its username keeps the query string.  A collection's link redirects to its owner's
// /@{userId}?tab={collectionId}, and without the query the profile opened on its first tab.
func TestCanonicalProfileURL_KeepsQuery(t *testing.T) {

	require.Equal(t, "/@ada?tab=6ad1337b549f00286c6bb5e0", canonicalProfileURL("ada", "", "tab=6ad1337b549f00286c6bb5e0"))
	require.Equal(t, "/@ada/about?tab=about&x=1", canonicalProfileURL("ada", "about", "tab=about&x=1"))
}

// TestCanonicalProfileURL_NoQuery pins the forward of a request that has no query string, which
// must not gain a stray "?"
func TestCanonicalProfileURL_NoQuery(t *testing.T) {

	require.Equal(t, "/@ada", canonicalProfileURL("ada", "", ""))
	require.Equal(t, "/@ada/about", canonicalProfileURL("ada", "about", ""))
}

// TestHXReplaceURL_OnlyWithUserForwarding pins WithUserForwarding as the one writer of HX-Replace-Url
// in this package, because a second writer dropped the profile's ?tab= (BUG-006133)
func TestHXReplaceURL_OnlyWithUserForwarding(t *testing.T) {

	// List every source file in this package
	entries, err := os.ReadDir(".")
	require.NoError(t, err)

	// Collect the writers in each file, leaving out the tests
	fileSet := token.NewFileSet()
	writers := []string{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fileSet, entry.Name(), nil, 0)
		require.NoError(t, err, "parsing %s", entry.Name())
		writers = append(writers, replaceURLWriters(file)...)
	}

	require.Equal(t, []string{"WithUserForwarding"}, writers)
}

// replaceURLWriters names each function in the file that holds a string literal spelling HX-Replace-Url
func replaceURLWriters(file *ast.File) []string {

	result := []string{}
	for _, declaration := range file.Decls {
		function, isFunction := declaration.(*ast.FuncDecl)
		if !isFunction {
			continue
		}
		ast.Inspect(function, func(node ast.Node) bool {
			if isReplaceURLLiteral(node) {
				result = append(result, function.Name.Name)
			}
			return true
		})
	}

	return result
}

// isReplaceURLLiteral returns TRUE if the node is a string literal that spells HX-Replace-Url, in any case
func isReplaceURLLiteral(node ast.Node) bool {

	literal, isLiteral := node.(*ast.BasicLit)
	if !isLiteral || literal.Kind != token.STRING {
		return false
	}

	value, err := strconv.Unquote(literal.Value)
	return err == nil && strings.EqualFold(value, "HX-Replace-Url")
}

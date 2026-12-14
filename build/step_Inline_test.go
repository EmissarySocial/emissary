package build

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestWriteInlineSuccess covers the two forms inline-success writes: green text, or a link.
func TestWriteInlineSuccess(t *testing.T) {

	var text bytes.Buffer
	require.NoError(t, writeInlineSuccess(&text, "Saved", ""))
	require.Equal(t, `<span class="text-green margin-left-sm">Saved</span>`, text.String())

	var link bytes.Buffer
	require.NoError(t, writeInlineSuccess(&link, "Continue", "/startup"))
	require.Equal(t, `<a href="/startup" class="margin-left-sm">Continue</a>`, link.String())
}

// TestWriteInlineError covers the red text that inline-error writes.
func TestWriteInlineError(t *testing.T) {

	var buffer bytes.Buffer
	require.NoError(t, writeInlineError(&buffer, "Nope"))
	require.Equal(t, `<span class="text-red">Nope</span>`, buffer.String())
}

// TestWriteInline_WriteFails proves that both helpers return a failed write.
func TestWriteInline_WriteFails(t *testing.T) {
	require.Error(t, writeInlineSuccess(failingWriter{}, "Saved", ""))
	require.Error(t, writeInlineError(failingWriter{}, "Nope"))
}

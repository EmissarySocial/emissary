package build

import (
	"bytes"
	"io"
	"testing"

	"github.com/benpate/derp"
	"github.com/stretchr/testify/require"
)

// wrongBuilder is a Builder that is neither a Stream nor a Domain, and answers only IsAuthenticated
type wrongBuilder struct {
	Builder
}

// IsAuthenticated returns TRUE so that authenticated steps reach their builder type check
func (wrongBuilder) IsAuthenticated() bool {
	return true
}

// TestStep_WrongBuilderType confirms that each step refuses a builder of the wrong type
// with an error, instead of panicking on the type assertion
func TestStep_WrongBuilderType(t *testing.T) {

	type stepMethod func(Builder, io.Writer) PipelineBehavior

	cases := map[string]stepMethod{
		"edit-connection GET":    StepEditConnection{}.Get,
		"edit-connection POST":   StepEditConnection{}.Post,
		"promote-draft POST":     StepStreamPromoteDraft{}.Post,
		"un-publish POST":        StepUnPublish{}.Post,
		"with-next-sibling GET":  StepWithNextSibling{}.Get,
		"with-next-sibling POST": StepWithNextSibling{}.Post,
		"with-parent POST":       StepWithParent{}.Post,
		"with-prev-sibling GET":  StepWithPrevSibling{}.Get,
		"with-prev-sibling POST": StepWithPrevSibling{}.Post,
	}

	for name, method := range cases {
		t.Run(name, func(t *testing.T) {

			var result PipelineResult

			require.NotPanics(t, func() {
				behavior := method(wrongBuilder{}, &bytes.Buffer{})
				require.NotNil(t, behavior)
				behavior(&result)
			})

			require.True(t, result.Halt)
			require.Error(t, result.Error)
			require.Equal(t, 500, derp.ErrorCode(result.Error))
		})
	}
}

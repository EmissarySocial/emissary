package build

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/model/step"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/mapof"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
)

// inlineErrorBuilder is a Builder whose action runs one step that fails
type inlineErrorBuilder struct {
	stubPasswordBuilder
	steps     []step.Step
	isPartial bool
}

// action implements the Builder interface
func (builder inlineErrorBuilder) action() model.Action {
	return model.Action{Steps: builder.steps}
}

// IsPartialRequest implements the Builder interface
func (builder inlineErrorBuilder) IsPartialRequest() bool { return builder.isPartial }

// TestAsHTML_RefusedForm confirms that a refused form returns an error, which rolls back its transaction,
// and writes nothing until then
func TestAsHTML_RefusedForm(t *testing.T) {

	// run posts a form whose only step saves a record that the service refuses
	run := func(t *testing.T, saveErr error, isPartial bool) error {
		t.Helper()

		save, err := step.NewSave(mapof.Any{}, nil)
		require.NoError(t, err)

		saves := &recordingModelService{saveErr: saveErr}
		builder := inlineErrorBuilder{
			stubPasswordBuilder: stubPasswordBuilder{serviceValue: saves, objectValue: new(model.NewStream())},
			steps:               []step.Step{save},
			isPartial:           isPartial,
		}

		recorder := httptest.NewRecorder()
		ctx := echo.New().NewContext(httptest.NewRequest(http.MethodPost, "/", nil), recorder)

		err = AsHTML(ctx, nil, builder, ActionMethodPost)

		require.Len(t, saves.saved, 1)
		require.Error(t, err, "without an error, the transaction commits what the earlier steps wrote")
		require.Empty(t, recorder.Body.String())
		require.False(t, ctx.Response().Committed)
		return err
	}

	t.Run("a validation error in an htmx form is shown inline", func(t *testing.T) {
		err := run(t, derp.Validation("Label is too long"), true)

		var inline InlineError
		require.ErrorAs(t, err, &inline)

		recorder := httptest.NewRecorder()
		require.NoError(t, inline.Write(recorder))
		require.Equal(t, `<span class="text-red">Label is too long</span>`, recorder.Body.String())
	})

	t.Run("a validation error outside htmx is an ordinary error", func(t *testing.T) {
		err := run(t, derp.Validation("Label is too long"), false)
		require.NotErrorAs(t, err, new(InlineError))
		require.True(t, derp.IsValidation(err))
	})

	t.Run("any other error is an ordinary error", func(t *testing.T) {
		err := run(t, derp.Internal("test", "database unavailable"), true)
		require.NotErrorAs(t, err, new(InlineError))
	})
}

// TestInlineError_Unwrap confirms that an InlineError keeps the status code and identity of its cause
func TestInlineError_Unwrap(t *testing.T) {

	cause := derp.Forbidden("test", "Not yours")
	inline := NewInlineError(cause)

	require.Equal(t, http.StatusForbidden, derp.ErrorCode(inline))
	require.Equal(t, cause.Error(), inline.Error())
	require.Equal(t, cause, errors.Unwrap(inline))
}

// TestInlineError_Write_Fails confirms that a response that cannot be written is an error
func TestInlineError_Write_Fails(t *testing.T) {
	writer := &hndFailingWriter{header: http.Header{}}
	require.Error(t, newFormMistake("#somewhere", "Try again").Write(writer))
	require.Equal(t, "#somewhere", writer.header.Get("HX-Retarget"))
}

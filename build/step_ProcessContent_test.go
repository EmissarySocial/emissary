package build

import (
	"io"
	"testing"
	"text/template"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/stretchr/testify/require"
)

// TestStepProcessContent_useHardWraps verifies that only MARKDOWN content whose template executes to "true" is hard-wrapped
func TestStepProcessContent_useHardWraps(t *testing.T) {

	data := map[string]any{"yes": true, "no": false, "text": "sometimes"}

	tests := []struct {
		name      string
		format    string
		hardWraps string
		expected  bool
	}{
		{name: "literal true", format: model.ContentFormatMarkdown, hardWraps: "true", expected: true},
		{name: "literal false", format: model.ContentFormatMarkdown, hardWraps: "false", expected: false},
		{name: "template true", format: model.ContentFormatMarkdown, hardWraps: "{{.yes}}", expected: true},
		{name: "template false", format: model.ContentFormatMarkdown, hardWraps: "{{.no}}", expected: false},
		{name: "padded true", format: model.ContentFormatMarkdown, hardWraps: " {{.yes}}\n", expected: true},
		{name: "missing value", format: model.ContentFormatMarkdown, hardWraps: "{{.absent}}", expected: false},
		{name: "any other text", format: model.ContentFormatMarkdown, hardWraps: "{{.text}}", expected: false},
		{name: "empty", format: model.ContentFormatMarkdown, hardWraps: "", expected: false},
		{name: "not markdown", format: model.ContentFormatHTML, hardWraps: "true", expected: false},
		{name: "no format", format: "", hardWraps: "true", expected: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			step := StepProcessContent{
				Format:    test.format,
				HardWraps: template.Must(template.New("hard-wraps").Parse(test.hardWraps)),
			}

			require.Equal(t, test.expected, step.useHardWraps(data))
		})
	}
}

// stubContentFactory satisfies the Factory interface by embedding it (nil) and overriding only Content()
type stubContentFactory struct {
	Factory
	content *service.Content
}

// Content returns the Content service under test. Implements the Factory interface.
func (factory stubContentFactory) Content() *service.Content {
	return factory.content
}

// TestStepProcessContent_Post_ReplyLinks runs the reply Template's process-content step on a body that
// edit-content stored, and confirms that a URL in an image's address adds no attribute (BUG-006022)
func TestStepProcessContent_Post_ReplyLinks(t *testing.T) {

	contentService := &service.Content{}

	stream := model.NewStream()
	stream.Content = contentService.New(model.ContentFormatHTML, `<p><a href="/x">old link</a> <img src="https://a.example/x/onerror=alert(1)//" alt="cat"> and https://example.com/page.</p>`)

	builder := Stream{_stream: &stream}
	builder._factory = stubContentFactory{content: contentService}

	step := StepProcessContent{RemoveHTML: true, AddLinks: true}
	result := NewPipelineResult()
	step.Post(builder, io.Discard)(&result)

	require.False(t, result.Halt)
	require.Nil(t, result.Error)

	require.Equal(t, `<p>old link <img src="https://a.example/x/onerror=alert(1)//" alt="cat"> and <a href="https://example.com/page" rel="nofollow">https://example.com/page</a>.</p>`, stream.Content.HTML)
}

// TestStepProcessContent_useHardWraps_NoTemplate verifies that a step built without a template keeps standard Markdown
func TestStepProcessContent_useHardWraps_NoTemplate(t *testing.T) {
	step := StepProcessContent{Format: model.ContentFormatMarkdown}
	require.False(t, step.useHardWraps(nil))
}

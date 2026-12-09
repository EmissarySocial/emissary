package service

import (
	"github.com/EmissarySocial/emissary/model"
	blocks "github.com/EmissarySocial/emissary/tools/editorjs-blocks"
	"github.com/EmissarySocial/emissary/tools/markdown"
	"github.com/EmissarySocial/emissary/tools/replace"
	"github.com/benpate/derp"
	"github.com/davidscottmills/goeditorjs"
)

// Content converts Stream content between its source format and sanitized HTML
type Content struct {
	editorJS *goeditorjs.HTMLEngine
}

// NewContent returns a fully initialized Content service, with every EditorJS block handler registered
func NewContent(editorJS *goeditorjs.HTMLEngine) Content {

	editorJS.RegisterBlockHandlers(
		blocks.Code{},
		blocks.List{},
		blocks.Quote{},
		blocks.Table{},
	)

	return Content{
		editorJS: editorJS,
	}
}

// New builds a Content record from a raw value in the provided format, and renders it to HTML
func (service *Content) New(format string, raw string) model.Content {

	result := model.NewContent()
	result.Format = format
	result.Raw = raw

	service.Format(&result)
	return result
}

// NewHardWraps builds a Markdown Content record whose HTML renders every line break as a <br>.
// The record's Format is still MARKDOWN: the choice is the calling Template's, and is not stored.
func (service *Content) NewHardWraps(raw string) model.Content {

	result := model.NewContent()
	result.Format = model.ContentFormatMarkdown
	result.Raw = raw
	result.HTML = markdown.ToHTMLHardWraps(raw)

	return result
}

// Format renders a Content record's raw value into sanitized HTML, based on its source format
func (service *Content) Format(content *model.Content) {

	const location = "service.Content.Format"

	// Convert raw formats into HTML
	switch content.Format {

	case model.ContentFormatHTML:
		content.HTML = content.Raw

	case model.ContentFormatEditorJS:
		resultHTML, err := service.editorJS.GenerateHTML(content.Raw)

		if err != nil {
			derp.Report(derp.Wrap(err, location, "Converting EditorJS to HTML"))
		}
		content.HTML = resultHTML

	case model.ContentFormatMarkdown:

		// ToHTML sanitizes its own output, but the shared Sanitize below is
		// harmless (and required for the other formats), so it runs regardless.
		content.HTML = markdown.ToHTML(content.Raw)

	case model.ContentFormatText:
		content.HTML = textToHTML(content.Raw)

	default:
		content.HTML = ""
	}

	// Sanitize all HTML, no matter what source format
	content.HTML = markdown.Sanitize(content.HTML)
}

// NewByExtension builds a Content record, choosing its format from the provided file extension
func (service *Content) NewByExtension(extension string, raw string) model.Content {
	format := service.FormatByExtension(extension)
	return service.New(format, raw)
}

// FormatByExtension returns the content format implied by a file extension, defaulting to HTML
func (service *Content) FormatByExtension(extension string) string {

	switch extension {

	case "md":
		return model.ContentFormatMarkdown

	case "json":
		return model.ContentFormatEditorJS

	default:
		return model.ContentFormatHTML
	}
}

// ApplyLinks rewrites bare URLs in the text of the rendered HTML as clickable links, and sanitizes the result
func (service *Content) ApplyLinks(content *model.Content) {

	// Link only the text, so that a URL inside a tag can never break out of its attribute
	content.HTML = replace.LinkURLs(content.HTML)

	// RULE: Every writer of Content.HTML ends with the sanitizer, whatever it believes about its own output
	content.HTML = markdown.Sanitize(content.HTML)
}

// ApplyTags rewrites each hashtag in the rendered HTML as a link back to the Template's tag URL
func (service *Content) ApplyTags(content *model.Content, base string, tags []string) {

	// RULE: Skip processing if content is empty
	if content.HTML == "" {
		return
	}

	// Wrap each #hashtag in a link back to the Template's tag URL
	content.HTML = replace.Linkify(content.HTML, base, tags)
}

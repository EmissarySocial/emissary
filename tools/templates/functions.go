package templates

import (
	"html/template"
	"strings"
	"time"

	"github.com/EmissarySocial/hannibal/collections"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/benpate/color"
	"github.com/benpate/rosetta/convert"
	"github.com/benpate/rosetta/funcmap"
	"github.com/benpate/rosetta/ranges"
	"github.com/benpate/rosetta/sliceof"
	"github.com/dustin/go-humanize"
	"go.mongodb.org/mongo-driver/bson/primitive"

	"github.com/EmissarySocial/emissary/tools/customcss"
	"github.com/EmissarySocial/emissary/tools/datetime"
	"github.com/EmissarySocial/emissary/tools/groupie"
	"github.com/EmissarySocial/emissary/tools/markdown"
	"github.com/EmissarySocial/emissary/tools/parse"
	"github.com/EmissarySocial/emissary/tools/tinyDate"
	"github.com/benpate/icon"
)

// FuncMap returns every helper function available to Emissary HTML templates
func FuncMap(icons icon.Provider) template.FuncMap {

	result := funcmap.All()

	// RULE: Override rosetta's "markdown" helper so that every Markdown value in
	// every template is converted and sanitized by the application's single
	// converter, instead of rosetta's unsanitized one.
	result["markdown"] = func(value any) template.HTML {
		return template.HTML(markdown.ToHTML(convert.String(value))) // #nosec G203 -- markdown.ToHTML sanitizes its output
	}

	// markdownHardWraps converts as "markdown" does, and also renders every line break as a <br>
	result["markdownHardWraps"] = func(value any) template.HTML {
		return template.HTML(markdown.ToHTMLHardWraps(convert.String(value))) // #nosec G203 -- markdown.ToHTMLHardWraps sanitizes its output
	}

	// toTime reads a time, including an Emissary DateTime or a "2006-01-02" string, for templates to format
	result["toTime"] = toTime

	result["humanizeTime"] = func(value any) string {
		valueTime := convert.Time(value)
		return humanize.Time(valueTime)
	}

	result["tinyDate"] = func(value any) string {
		valueTime := convert.Time(value)
		if valueTime.IsZero() {
			return ""
		}
		return tinyDate.FormatDiff(valueTime, time.Now())
	}

	result["parseColor"] = func(value string) color.Color {
		return color.Parse(value)
	}

	// RULE: Escape before wrapping.  This helper returns template.HTML, so html/template
	// will not escape it downstream, and its inputs are plain text -- a search term and the
	// text it was found in -- neither of which is trusted markup.
	result["highlight"] = func(text string, search string) template.HTML {

		escapedText := template.HTMLEscapeString(text)

		if search == "" {
			return template.HTML(escapedText) // #nosec G203 -- escaped immediately above
		}

		escapedSearch := template.HTMLEscapeString(search)
		wrapped := strings.ReplaceAll(escapedText, escapedSearch, `<b class="highlight">`+escapedSearch+"</b>")

		return template.HTML(wrapped) // #nosec G203 -- both halves are escaped above; only the <b> wrapper is markup
	}

	// customCSS returns a stylesheet that a person wrote, ready for a <style> element, or nothing
	result["customCSS"] = customCSS

	result["collection"] = func(maximum int, collection streams.Document) (sliceof.Object[streams.Document], error) {

		// Make a channel of the first N documents
		ch := collections.RangeDocuments(collection)
		ch = ranges.Limit(maximum, ch)

		// Read all of the documents from the channel
		result := make([]streams.Document, 0, maximum)
		for document := range ch {
			result = append(result, document.UnwrapActivity())
		}

		// Return the result.
		return result, nil
	}

	result["parseTags"] = func(value string) sliceof.String {
		return parse.Hashtags(value)
	}

	result["groupie"] = func() *groupie.Groupie {
		return groupie.New()
	}

	result["replaceTags"] = func(value string, tags []any) string {

		for _, tag := range tags {
			if replacer, isReplacer := tag.(Replacer); isReplacer {
				value = replacer.Replace(value)
			}
		}

		return value
	}

	result["nilObjectID"] = func() primitive.ObjectID {
		return primitive.NilObjectID
	}

	result["newObjectID"] = func() string {
		return primitive.NewObjectID().Hex()
	}

	result["icon"] = func(name string) template.HTML {
		if icons == nil {
			return template.HTML("")
		}
		return template.HTML(icons.Get(name)) // #nosec G203 -- Icons.Get returns markup built from a fixed icon set; every call site passes a "token"-validated name
	}

	result["iconFilled"] = func(name string) template.HTML {
		if icons == nil {
			return template.HTML("")
		}
		return template.HTML(icons.Get(name + "-fill")) // #nosec G203 -- Icons.Get returns markup built from a fixed icon set; every call site passes a "token"-validated name
	}

	return result
}

// customCSS returns a stylesheet that customcss.Validate accepts, marked as trusted CSS, or
// an empty value when the stylesheet is missing, is not text, or breaks any of its rules
func customCSS(value any) template.CSS {

	// A template passes whatever the record holds, which is nil until a stylesheet is saved
	stylesheet := convert.String(value)

	if stylesheet == "" {
		return ""
	}

	// RULE: This returns template.CSS, which html/template does not escape, so refuse any
	// stylesheet that could close its <style> element, reach past the block that wraps it,
	// or load another website's files. A refused stylesheet is left off the page entirely.
	if err := customcss.Validate(stylesheet); err != nil {
		return ""
	}

	return template.CSS(stylesheet) // #nosec G203 -- customcss.Validate refuses "</", unbalanced blocks, and other websites' files
}

// toTime reads a time from a datetime.DateTime (which convert.Time does not recognize) or from
// anything that convert.Time understands
func toTime(value any) time.Time {

	switch typed := value.(type) {

	case datetime.DateTime:
		return typed.Time

	case *datetime.DateTime:
		if typed == nil {
			return time.Time{}
		}
		return typed.Time
	}

	return convert.Time(value)
}

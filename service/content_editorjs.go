package service

import (
	"encoding/json"
	"strings"

	"github.com/benpate/derp"
	"github.com/davidscottmills/goeditorjs"
)

// editorJSDocument is the part of an EditorJS document that renders to HTML
type editorJSDocument struct {
	Blocks []goeditorjs.EditorJSBlock `json:"blocks"`
}

// editorJSToHTML renders every block of an EditorJS document that a handler can render,
// and returns an error naming the block types it skipped
func (service *Content) editorJSToHTML(raw string) (string, error) {

	const location = "service.Content.editorJSToHTML"

	// A document that was never written has nothing to render
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}

	// RULE: a Content service built without an engine cannot render, and must not panic
	if service.editorJS == nil {
		return "", derp.Internal(location, "EditorJS engine is not configured")
	}

	// Parse the document's blocks
	document := editorJSDocument{}
	if err := json.Unmarshal([]byte(raw), &document); err != nil {
		return "", derp.Wrap(err, location, "Parsing EditorJS document")
	}

	// RULE: a block that cannot render is skipped, so one bad block never blanks the whole document (see AGENTS.md)
	var result strings.Builder
	var skipped []string
	var firstErr error

	for _, block := range document.Blocks {

		handler, isKnown := service.editorJS.BlockHandlers[block.Type]

		if !isKnown {
			skipped = append(skipped, block.Type)
			continue
		}

		html, err := handler.GenerateHTML(block)

		if err != nil {
			skipped = append(skipped, block.Type)

			// Keep the first handler's error as the cause; the skipped list names the rest
			if firstErr == nil {
				firstErr = err
			}
			continue
		}

		result.WriteString(html)
	}

	// Report what was skipped, with everything that rendered
	if len(skipped) == 0 {
		return result.String(), nil
	}

	if firstErr != nil {
		return result.String(), derp.Wrap(firstErr, location, "Skipping EditorJS blocks that cannot be rendered", skipped)
	}

	return result.String(), derp.Internal(location, "Skipping EditorJS blocks that cannot be rendered", skipped)
}

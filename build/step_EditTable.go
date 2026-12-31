package build

import (
	"io"
	"strings"

	"github.com/EmissarySocial/emissary/tools/formdata"
	"github.com/benpate/derp"
	"github.com/benpate/form"
	"github.com/benpate/rosetta/convert"
	"github.com/benpate/rosetta/schema"
	"github.com/benpate/table"
)

// StepTableEditor is a Step that edits a table of values stored at the provided path
type StepTableEditor struct {
	Path string
	Form form.Element
}

// Get renders this step during a GET request. Implements the Step interface.
func (step StepTableEditor) Get(builder Builder, buffer io.Writer) PipelineBehavior {

	const location = "build.StepTableEditor.Get"

	s := builder.schema()
	requestURL := builder.request().URL

	if err := step.newTable(builder, &s).Draw(requestURL, buffer); err != nil {
		return Halt().WithError(derp.Wrap(err, location, "Building HTML"))
	}

	return Continue().WithHeader("Hx-Push-Url", "false")
}

// Post applies this step during a POST request. Implements the Step interface.
func (step StepTableEditor) Post(builder Builder, _ io.Writer) PipelineBehavior {

	const location = "build.StepTableEditor.Post"

	s := builder.schema()
	object := builder.object()

	// Try to get the form post data
	body, err := formdata.Parse(builder.request())

	if err != nil {
		return Halt().WithError(derp.Wrap(err, location, "Failed to bind body", step))
	}

	if edit := builder.QueryParam("edit"); edit != "" {

		// Bounds checking
		editIndex, ok := convert.IntOk(edit, 0)

		if !ok {
			return Halt().WithError(derp.Internal(location, "Failed to convert edit index", step.Path, edit))
		}

		if editIndex < 0 {
			return Halt().WithError(derp.Internal(location, "Edit index out of range", step.Path, editIndex))
		}

		// Try to edit the row in the data table
		for _, field := range step.Form.AllElements() {
			path := step.Path + "." + edit + "." + field.Path

			if err := s.Set(object, path, body.Get(field.Path)); err != nil {
				return Halt().WithError(derp.Wrap(err, location, "Setting value in table", builder.objectType(), builder.objectID(), path))
			}
		}

		// Try to delete an existing record
	} else if deleteRow := builder.QueryParam("delete"); deleteRow != "" {

		table, err := s.Get(object, step.Path)

		if err != nil {
			return Halt().WithError(derp.Wrap(err, location, "Locating table in data object"))
		}

		// Bounds checking
		deleteIndex, ok := convert.IntOk(deleteRow, 0)

		if !ok {
			return Halt().WithError(derp.Internal(location, "Failed to convert edit index", step.Path, edit))
		}

		if (deleteIndex < 0) || (deleteIndex >= convert.SliceLength(table)) {
			return Halt().WithError(derp.Internal(location, "Edit index out of range", step.Path, deleteIndex))
		}

		// Try to find the schema element for this table control
		if ok := builder.schema().Remove(builder.object(), step.Path+"."+deleteRow); !ok {
			return Halt().WithError(derp.Internal(location, "Failed to remove row from table", step.Path))
		}
	}

	// Once we're done, re-build the table and send it back to the client
	if err := step.newTable(builder, &s).DrawView(builder.response()); err != nil {
		return Halt().WithError(derp.Wrap(err, location, "Building HTML"))
	}

	return Continue().WithHeader("Hx-Push-Url", "false")
}

// newTable returns the table widget for this step, which allows every edit and reads lookups from the builder
func (step StepTableEditor) newTable(builder Builder, s *schema.Schema) table.Table {

	// RULE: Chain the table's builder methods, because each returns a copy and changes nothing in place
	return table.
		New(s, &step.Form, builder.object(), step.Path, builder.factory().Icons(), step.getTargetURL(builder)).
		UseLookupProvider(builder.lookupProvider())
}

// getTargetURL returns the URL that the table should use for all of its links
func (step StepTableEditor) getTargetURL(builder Builder) string {
	originalPath := builder.request().URL.Path
	actionID := builder.actionID()
	pathSlice := strings.Split(originalPath, "/")

	if pathSlice == nil {
		return ""
	}

	pathSliceLength := len(pathSlice)
	if pathSliceLength < 1 {
		return ""
	}

	pathSlice[pathSliceLength-1] = actionID
	return strings.Join(pathSlice, "/")
}

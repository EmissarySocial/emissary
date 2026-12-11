package build

import (
	"io"
	"text/template"

	"github.com/benpate/rosetta/convert"
)

// StepSearchIndex is a Step that adds the object to the search index, or removes it
type StepSearchIndex struct {
	If *template.Template
}

// Get renders this step during a GET request. Implements the Step interface.
func (step StepSearchIndex) Get(builder Builder, _ io.Writer) PipelineBehavior {
	return nil
}

// Post queues the object's search index task, which adds, updates, or removes its SearchResult
// after the commit.  When `If` is FALSE, the task removes the SearchResult no matter what.
func (step StepSearchIndex) Post(builder Builder, _ io.Writer) PipelineBehavior {

	searchResultService := builder.factory().SearchResult()

	// RULE: When `If` is FALSE, remove the object from the index no matter what
	if !convert.Bool(executeTemplate(step.If, builder)) {
		searchResultService.QueueRemove(builder.session(), searchIndexObjectID(builder))
		return Continue()
	}

	queueSearchIndex(builder, searchResultService)
	return Continue()
}

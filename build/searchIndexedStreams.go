package build

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/convert"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
)

// SearchIndexedStreams finds the posts in the search index that match the query and that the caller may view
func SearchIndexedStreams(factory Factory, session data.Session, authorization model.Authorization, query model.TextQuery) ([]model.Stream, error) {

	// RULE: Without a word or filter to look for, the index would return everything
	if query.Index == "" && len(query.Filters) == 0 {
		return []model.Stream{}, nil
	}

	// Accounts are indexed alongside posts, so leave them out here
	search := NewSearchBuilder(factory.SearchTag(), factory.SearchResult(), factory.Rule(), authorization.UserID, session, exp.NotEqual("type", "Person"), query.IndexedWords())

	// What the index cannot check is checked below, and may turn away many of these
	if search = search.Top120(); query.IsFiltered() {
		search = search.Top600()
	}

	// Read the matching rows, newest first
	rows, err := search.ByCreateDate().Reverse().Slice()

	if err != nil {
		return nil, derp.Wrap(err, "build.SearchIndexedStreams", "Querying search index", query.Index)
	}

	// Keep each post that the caller may still view, and whose text matches
	result := make([]model.Stream, 0, len(rows))

	for _, row := range rows {

		// An index row can outlive the visibility it was created under, so check the Stream itself
		stream := model.NewStream()

		if err := factory.Stream().LoadVisibleByURL(session, &authorization, row.URL, &stream); err != nil {
			continue
		}

		if query.Allows(convert.StreamText(&stream)) {
			result = append(result, stream)
		}
	}

	// Indexed and accounted for
	return result, nil
}

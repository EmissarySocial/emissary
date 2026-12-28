package consumer

import "github.com/EmissarySocial/hannibal/streams"

// repliesAreEmpty returns TRUE if a document certainly has no replies to crawl, reading only
// what it already holds.  A link, or any shape it does not recognize, may hold replies.
func repliesAreEmpty(document streams.Document) bool {

	// RULE: Reading a property of a bare URL loads it, so only a map is read
	if !document.IsMap() {
		return false
	}

	replies := document.Replies()

	if replies.IsNil() {
		return true
	}

	// A link to the collection is the crawl's to load
	if !replies.IsMap() {
		return false
	}

	if replies.TotalItems() > 0 {
		return false
	}

	if replies.Items().NotEmpty() {
		return false
	}

	return pageIsEmpty(replies.First())
}

// pageIsEmpty returns TRUE if a collection's "first" page is absent, or is embedded with no items
// and no next page
func pageIsEmpty(page streams.Document) bool {

	if page.IsNil() {
		return true
	}

	// A link to the page is the crawl's to load
	if !page.IsMap() {
		return false
	}

	if page.Items().NotEmpty() {
		return false
	}

	return page.Next().IsNil()
}

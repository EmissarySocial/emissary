package service

import (
	"slices"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/convert"
	"github.com/benpate/data"
	"github.com/benpate/data/option"
	"github.com/benpate/derp"
	"github.com/benpate/exp"
)

// streamSearchScan is the most of a User's own posts that one search reads, newest first
const streamSearchScan = 2000

// SearchOwn finds the User's own posts that match the query, including those that are not
// public and so are not in the search index
func (service *Stream) SearchOwn(session data.Session, authorization model.Authorization, query model.TextQuery) ([]model.Stream, error) {

	// RULE: An anonymous visitor has no posts of their own
	if authorization.NotAuthenticated() || query.IsEmpty() {
		return []model.Stream{}, nil
	}

	// Read the User's newest posts
	streams, err := service.QueryByUser(session, authorization, authorization.UserID, exp.All(), option.MaxRows(streamSearchScan))

	if err != nil {
		return nil, derp.Wrap(err, "service.Stream.SearchOwn", "Querying posts")
	}

	// It's all about me
	return slices.DeleteFunc(streams, func(stream model.Stream) bool {
		return !query.Matches(convert.StreamText(&stream))
	}), nil
}

// LoadVisibleByURL loads the Stream at a URL, if the caller may view it
func (service *Stream) LoadVisibleByURL(session data.Session, authorization *model.Authorization, url string, stream *model.Stream) error {

	const location = "service.Stream.LoadVisibleByURL"

	// Load the Stream and its Template
	if err := service.LoadByURL(session, url, stream); err != nil {
		return derp.Wrap(err, location, "Loading stream")
	}

	template, err := service.templateService.Load(stream.TemplateID)

	if err != nil {
		return derp.Wrap(err, location, "Loading template")
	}

	// RULE: The caller must be allowed to view this Stream
	allowed, err := service.permissionService.UserCan(session, authorization, &template, stream, "view")

	if err != nil {
		return derp.Wrap(err, location, "Checking permissions")
	}

	if !allowed {
		return derp.Forbidden(location, "User is not authorized to view this stream")
	}

	// I can see clearly now
	return nil
}

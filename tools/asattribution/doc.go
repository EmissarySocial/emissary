// Package asattribution refuses an ActivityStreams document whose first author is on another host.
//
// It is a hannibal streams.Client decorator.  A document may name several authors in its
// attributedTo property, and they may be on several servers.  This package follows Mastodon,
// which reads only the first one, treats it as the profile that wrote the post, and drops the
// post unless that author is on the same host as the post's own id.  Any further authors are
// not checked, so a reader should treat them as claims that nobody has confirmed.
//
// Mastodon's use of attributedTo: https://docs.joinmastodon.org/spec/activitypub/#status
// Mastodon's host check (trustworthy_attribution?):
// https://github.com/mastodon/mastodon/blob/main/app/services/activitypub/fetch_remote_status_service.rb
//
// The Client checks every document it loads, and every object embedded in it, and refuses the
// load with a Forbidden error.  The check reads only the document it is given.  It starts no
// loads and changes nothing, so it is safe below a shared cache.  Require is exported so that
// code which receives a document some other way can apply the same rule.
package asattribution

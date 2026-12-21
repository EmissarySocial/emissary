package mastodon

import (
	"context"
	"strings"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/service"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/hannibal/vocab"
	"github.com/benpate/toot/object"
)

// searchResolveTimeout is how long a search waits for other servers before answering without them
const searchResolveTimeout = 5 * time.Second

// searchResolveSession is how long a lookup may carry on in the background after the search has answered
const searchResolveSession = time.Minute

// resolveWithin runs a lookup that may ask another server, and gives up on it when the context ends.
// found is FALSE when it found nothing in time.
func resolveWithin[T any](ctx context.Context, factory *service.Factory, lookup func(data.Session) (T, bool)) (T, bool) {

	return answerWithin(ctx, func() (T, bool) {

		// RULE: The lookup can outlive its request, so it needs a session of its own
		session, cancel, err := factory.Session(searchResolveSession)

		if err != nil {
			var nothing T
			derp.Report(derp.Wrap(err, "handler.mastodon.resolveWithin", "Creating session"))
			return nothing, false
		}

		defer cancel()

		return lookup(session)
	})
}

// answerWithin returns the work's answer, or FALSE if the context ends first
func answerWithin[T any](ctx context.Context, work func() (T, bool)) (T, bool) {

	// The channel holds one answer, so late work finishes instead of waiting forever to be heard
	answers := make(chan T, 1)

	// Late work still saves what it fetched, so the next search finds it at once
	go func() {
		defer close(answers)
		defer recoverGoroutine("handler.mastodon.answerWithin")

		if answer, found := work(); found {
			answers <- answer
		}
	}()

	select {

	case answer, found := <-answers:
		return answer, found

	// Ain't nobody got time for that
	case <-ctx.Done():
		var nothing T
		return nothing, false
	}
}

// resolveOneAccount looks up a single account by its whole handle (user@domain) or its address. It is
// fetched from another server only when resolve is set.
func resolveOneAccount(ctx context.Context, factory *service.Factory, session data.Session, auth model.Authorization, host string, query string, resolve bool) (object.Account, bool) {

	// RULE: Only a link or a whole handle names one account
	query = strings.TrimPrefix(query, "@")

	if !webURL(query) && !isWholeHandle(query, factory.ActivityStream().AllowPrivateIPs()) {
		return object.Account{}, false
	}

	// A local user -- only when the query is a URL, or an explicit
	// "username@<this domain>", so a remote "name@elsewhere" can never collide
	// with a local account that happens to share the username.
	localName := ""

	if name, domain, found := strings.Cut(query, "@"); !found {
		localName = query
	} else if domain == host {
		localName = name
	}

	if localName != "" {
		user := model.NewUser()
		if err := factory.User().LoadByUsername(session, localName, &user); err == nil {

			if isBlockedPerson(factory, session, auth, user.ActivityPubURL()) {
				return object.Account{}, false
			}

			return tootUser(factory, session, auth, &user), true
		}
	}

	// RULE: An anonymous caller must never make this server fetch an address they choose
	if !resolve || auth.NotAuthenticated() {
		return object.Account{}, false
	}

	// A remote actor: dereference it. A miss is "no results", not an error.
	return resolveWithin(ctx, factory, func(session data.Session) (object.Account, bool) {

		document, err := factory.ActivityStream().UserClient(auth.UserID).Load(query)

		if err != nil || !document.IsActor() || isBlockedPerson(factory, session, auth, document.ID()) {
			return object.Account{}, false
		}

		return mapDocumentToAccount(factory, session, document), true
	})
}

// resolveOneStatus looks up the post that a link names, fetching it when it is on another server.
// found is FALSE for anything that is not a link to a post the caller may read.
func resolveOneStatus(ctx context.Context, factory *service.Factory, auth model.Authorization, query string) (object.Status, bool) {

	// RULE: An anonymous caller must never make this server fetch an address they choose
	if auth.NotAuthenticated() || !webURL(query) {
		return object.Status{}, false
	}

	return resolveWithin(ctx, factory, func(session data.Session) (object.Status, bool) {

		postURL := query

		// A link to another server is loaded first, because the address people copy is often not the post's ID
		if !isLocalProfile(factory, query) {

			document, err := factory.ActivityStream().UserClient(auth.UserID).Load(query)

			// A broken link, a profile, or a deleted post finds nothing, and is not an error
			if err != nil || !document.IsObject() || document.Type() == vocab.ObjectTypeTombstone || document.ID() == "" {
				return object.Status{}, false
			}

			postURL = document.ID()
		}

		status, err := statusForBookmarkURL(factory, session, auth, postURL)

		if err != nil {
			return object.Status{}, false
		}

		// RULE: A link does not get around a block on the post's author
		if authorURL, err := resolveAccountURL(factory, session, status.Account.ID); err != nil || isBlockedPerson(factory, session, auth, authorURL) {
			return object.Status{}, false
		}

		// Return to sender
		return status, true
	})
}

// isWholeHandle returns TRUE for a "user@domain" whose domain could be a real one. With allowLocal, a
// name on a private network counts.
func isWholeHandle(query string, allowLocal bool) bool {

	username, domain, found := strings.Cut(query, "@")

	if !found || username == "" || domain == "" || strings.ContainsAny(query, " \t/") || strings.Contains(domain, "@") {
		return false
	}

	// RULE: Apps search on every keystroke, so a half-typed domain ("ann@masto") is not looked up
	return allowLocal || strings.Contains(strings.Trim(domain, "."), ".") && !strings.HasSuffix(domain, ".")
}

// isBlockedPerson returns TRUE if the caller, or this server, blocks the person at a profile address
func isBlockedPerson(factory *service.Factory, session data.Session, auth model.Authorization, profileURL string) bool {

	allowed, err := withoutBlocked(factory, session, auth, []model.PersonLink{{ProfileURL: profileURL}})

	// RULE: When the rules cannot be read, nobody is shown
	if err != nil {
		derp.Report(derp.Wrap(err, "handler.mastodon.isBlockedPerson", "Checking rules"))
		return true
	}

	// You shall not pass
	return len(allowed) == 0
}

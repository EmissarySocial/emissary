package consumer

import (
	"errors"
	"net/http"

	"github.com/EmissarySocial/emissary/service"
	"github.com/EmissarySocial/emissary/tools/ascache"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/derp"
	"github.com/benpate/turbine/queue"
	"github.com/rs/zerolog/log"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// isGoneAtOrigin asks a URL's own server whether it is gone, past the cache and its cooldown. It returns
// an error only when the answer may change on a retry; a refusal or a live document is "not gone".
func isGoneAtOrigin(client streams.Client, url string, forbiddenIsGone bool) (bool, error) {

	const location = "consumer.isGoneAtOrigin"

	// WRITEONLY skips the cached copy and the failure memo, and MinAge(0) skips the cooldown
	document, err := client.Load(url, ascache.WithWriteOnly(), ascache.WithMinAge(0))

	// A 410 arrives as a Tombstone, so a document is gone only when it says so
	if err == nil {
		return document.Type() == vocab.ObjectTypeTombstone, nil
	}

	// RULE: A 429 is a 4xx too, so it is retried before anything reads it as an answer
	if isTooMany, _ := derp.IsTooManyRequests(err); isTooMany {
		return false, derp.Wrap(err, location, "Origin is throttling requests", url)
	}

	// RULE: Only the origin's own answer counts. 404 and 410 mean gone. A 403 means gone only for an
	// account, whose server answers 403 when it is suspended; a post's server answers 403 to a reader
	// it does not allow.
	status := originStatus(err)

	switch status {
	case http.StatusNotFound, http.StatusGone:
		return true, nil

	case http.StatusForbidden:
		return forbiddenIsGone, nil
	}

	// Any other answer below 500, a refusal or a web page, means "still there"
	if (status >= http.StatusOK) && (status < http.StatusInternalServerError) {
		return false, nil
	}

	// RULE: A refusal made here, such as the guard against private addresses, carries a 4xx with no
	// response. It will not change on a retry, and it says nothing about the origin.
	if (status == 0) && derp.IsClientError(err) {
		return false, nil
	}

	// A server error or a transport failure may recover
	return false, derp.Wrap(err, location, "Asking origin about deleted document", url)
}

// originStatus returns the HTTP status that a URL's server answered with, or 0 when no response arrived
func originStatus(err error) int {

	// The response that arrived is carried by the HTTPError, whatever code the wrapping added
	var httpError derp.HTTPError

	if errors.As(err, &httpError) {
		return httpError.Response.StatusCode
	}

	return 0
}

// originRetryResult decides how a task ends when the origin could not answer: a 429 waits for the
// host, and any other failure is retried until the final attempt, which ends quietly.
func originRetryResult(err error, finalAttempt bool) queue.Result {

	const location = "consumer.originRetryResult"

	if isTooMany, _ := derp.IsTooManyRequests(err); isTooMany {
		return requeue(err)
	}

	// RULE: A deleted object's server is often gone too, so the final attempt is a Success,
	// because Failure reports the error
	if finalAttempt {
		log.Debug().Str("loc", location).Int("code", derp.ErrorCode(err)).Msg("Origin never answered; keeping what the Delete named")
		return queue.Success()
	}

	return queue.Error(err)
}

// deleteOriginClient returns the client that asks an origin about an unverified Delete of an object. It
// signs as a User with a private copy, then a User who follows the author, then the application.
func deleteOriginClient(factory *service.Factory, session data.Session, holders []primitive.ObjectID, authorID string) (streams.Client, error) {

	const location = "consumer.deleteOriginClient"

	activityService := factory.ActivityStream()

	// A User with a private copy has already been allowed to read it
	for _, holder := range holders {
		if !holder.IsZero() {
			return activityService.UserClient(holder), nil
		}
	}

	// A User who follows the author may read a followers-only post
	followings, err := factory.Following().QueryByProfileURL(session, authorID)

	if err != nil {
		return nil, derp.Wrap(err, location, "Finding a User who follows the author", authorID)
	}

	for _, following := range followings {
		return activityService.UserClient(following.UserID), nil
	}

	// Anyone may read a public post
	return activityService.AppClient(), nil
}

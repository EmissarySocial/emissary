package service

import (
	"crypto/sha256"
	"encoding/hex"
	"html"
	"net/url"

	"github.com/EmissarySocial/emissary/tools/postcommit"
	"github.com/EmissarySocial/hannibal/datetime"
	"github.com/EmissarySocial/hannibal/sender"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/data"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/schema/format"
	"github.com/benpate/uri"
)

// webfingerFormat is rosetta's check for a bare @user@host handle, which accepts internationalized handles
var webfingerFormat = format.WebFinger("")

// isValidHandle reports whether the value is a bare @user@host handle that the WebFinger format accepts unchanged
func isValidHandle(value string) bool {

	result, err := webfingerFormat(value)

	if err != nil {
		return false
	}

	return (result != "") && (result == value)
}

// isValidActorURL reports whether the value is an http(s) URL with a valid hostname that survives parsing unchanged
func isValidActorURL(value string) bool {

	parsed, err := uri.ParseURL(value)

	if err != nil {
		return false
	}

	// RULE: A URL that re-encodes differently carries characters (such as markup) that a profile URL never needs
	return parsed.String() == value
}

// sendGuestCode_ActivityPub delivers a guest sign-in code to an actor as an ActivityPub direct message
func (service *Identity) sendGuestCode_ActivityPub(session data.Session, actor streams.Document, code string) error {

	// Create the outbound message
	hostname := service.hostname()
	recipientID := actor.ID()

	// RULE: The greeting names the resolved actor, escaped, and never the text a visitor typed (BUG-006215)
	handle := actorHandle(actor)
	greeting := "Hello,"

	if handle != "" {
		greeting = "Hello " + html.EscapeString(handle)
	}

	// RULE: The message's id names a hash of the code, never the code, and in hex rather than raw bytes
	idHash := sha256.Sum256([]byte(code))
	objectID := service.host + "/@guest/signin/" + hex.EncodeToString(idHash[:])

	// RULE: The code travels as a query value, which errorHandler never reports
	signinURL := service.host + "/@guest/signin/jwt?token=" + url.QueryEscape(code)
	publishedDate := datetime.Now()

	content := greeting +
		"<br><br>" +
		"Here is your guest code to sign in to " + hostname + ". " +
		"This code is valid for ONE HOUR." +
		"<br><br>" +
		"To continue, click the link below and you'll be linked back to your guest profile on " + hostname +
		"<br><br>" +
		"<a href='" + signinURL + "' target='_blank' rel='noopener noreferrer'>Click here to Sign In &rarr;</a>"

	// The Mention names the resolved handle as plain text, and only when the actor has one
	mention := mapof.Any{
		vocab.PropertyType: vocab.LinkTypeMention,
		vocab.PropertyHref: recipientID,
	}

	if handle != "" {
		mention[vocab.PropertyName] = handle
	}

	activity := mapof.Any{
		vocab.AtContext:         vocab.ContextTypeActivityStreams,
		vocab.PropertyID:        objectID,
		vocab.PropertyType:      vocab.ActivityTypeCreate,
		vocab.PropertyActor:     service.host + "/@application",
		vocab.PropertyPublished: publishedDate,
		vocab.PropertyTo:        []string{recipientID},
		vocab.PropertyObject: mapof.Any{
			vocab.PropertyType:         vocab.ObjectTypeNote,
			vocab.PropertyID:           objectID,
			vocab.PropertyPublished:    publishedDate,
			vocab.PropertyAttributedTo: service.host + "/@application",
			vocab.PropertyTo:           []string{recipientID},
			vocab.PropertyContent:      content,
			vocab.PropertyTag:          []mapof.Any{mention},
		},
	}

	// Deliver as a post-commit ActivityPub send, signed as @application. The caller resolved the
	// recipient synchronously before minting the code, so a bad address is still reported in real
	// time; only the signed HTTP POST is deferred to the queue (POST-COMMIT-FEDERATION.md F5).
	postcommit.Publish(session, service.queue, sender.OutboxSendToAllRecipients, activity)

	return nil
}

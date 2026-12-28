package activitypub

import (
	"net/http"

	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/emissary/tools/assanitizer"
	"github.com/EmissarySocial/hannibal/router"
	"github.com/EmissarySocial/hannibal/sigs"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/validator"
	"github.com/benpate/derp"
)

// ReceiveSigned parses an inbound ActivityPub request for an inbox whose sender may not be the
// author, and returns the activity with the ID of the actor that signed the delivery.
func ReceiveSigned(request *http.Request, client streams.Client, keys PublicKeyProvider) (streams.Document, string, error) {

	const location = "handler.activitypub.ReceiveSigned"

	// RULE: The key is found through Emissary's own client stack, with the same refresh and
	// host rules as every other inbox (BUG-19, BUG-22).  Nothing but the signature is checked.
	signatureValidator := validator.NewHTTPSig(
		keys.PublicKeyFinder,
		sigs.WithRefreshKey(keys.RefreshPublicKey),
		sigs.WithHostname(keys.RequestHostname(request)),
	)

	activity, signature, err := router.ReceiveSigned(request, client, router.WithValidators(signatureValidator))

	if err != nil {
		return streams.NilDocument(), "", derp.Wrap(err, location, "Receiving ActivityPub request")
	}

	// RULE: Only a JSON object is an activity.  A bare URL would be fetched by the first read of
	// any property, and again by each read after it, with nothing to make the answers agree.
	if !activity.IsMap() {
		return streams.NilDocument(), "", derp.BadRequest(location, "Activity must be a JSON object")
	}

	// RULE: reserved "emissary:" properties are server-generated only, so inbound ones are
	// forgeries.  Strip them here, before the activity can reach storage or the queue.
	assanitizer.Strip(activity.Value(), model.NamespaceEmissary)

	// Signed by someone.  Whether that someone wrote it is the caller's question.
	return activity, signature.ActorID(), nil
}

package model

import (
	"github.com/EmissarySocial/hannibal/vocab"
	"github.com/benpate/rosetta/mapof"
)

// SharedLinkJSONLD returns the Link attachment that names the web page this Stream shares,
// or nil when it shares none.
func (stream Stream) SharedLinkJSONLD() mapof.Any {

	if stream.SharedURL == "" {
		return nil
	}

	return mapof.Any{
		vocab.PropertyType:      vocab.CoreTypeLink,
		vocab.PropertyHref:      stream.SharedURL,
		vocab.PropertyMediaType: MimeTypeHTML,
	}
}

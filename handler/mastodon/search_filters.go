package mastodon

import (
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/toot/object"
)

// statusFacts returns what filters check about a post that is already a Mastodon status
func statusFacts(status object.Status) model.PostFacts {

	facts := model.PostFacts{
		Author:    status.Account.URL,
		Language:  status.Language,
		Poll:      status.Poll != nil,
		Link:      status.Card != nil || model.HasWebLink(status.Content),
		Reply:     status.InReplyToID != "",
		Sensitive: status.Sensitive,
	}

	facts.Date, _ = time.Parse(time.RFC3339, status.CreatedAt)

	for _, media := range status.MediaAttachments {
		facts.Media = append(facts.Media, media.Type)
	}

	return facts
}

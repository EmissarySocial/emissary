package service

import (
	"github.com/EmissarySocial/emissary/model"
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
)

// LatestMessages reduces inbox rows, newest first, to the latest version of each message
func LatestMessages(rows []model.InboxActivity, client streams.Client) []streams.Document {

	type version struct{ url, actor string }

	result := make([]streams.Document, 0, len(rows))
	done := map[version]bool{}

	for _, row := range rows {

		// Rows are newest first, so the first one from each actor settles the message
		key := version{url: row.ObjectID, actor: row.ActorID}

		if done[key] {
			continue
		}

		// RULE: A Delete hides only the message that its own actor wrote
		if row.ActivityType == vocab.ActivityTypeDelete {
			done[key] = true
			continue
		}

		message := streams.NewDocument(row.RawActivity, streams.WithClient(client)).Object()

		// RULE: A message counts only from its own author, on the server its address names
		if model.DocumentAuthorURL(message) != row.ActorID || message.ID() != row.ObjectID || !model.SameHost(row.ActorID, row.ObjectID) {
			continue
		}

		done[key] = true
		result = append(result, message)
	}

	return result
}

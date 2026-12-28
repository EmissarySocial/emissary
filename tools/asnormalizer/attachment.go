package asnormalizer

import (
	"github.com/EmissarySocial/hannibal/streams"
	"github.com/EmissarySocial/hannibal/vocab"
)

// Attachment normalizes each attachment in the provided document into a plain map
func Attachment(document streams.Document) []map[string]any {

	result := make([]map[string]any, 0, document.Len())

	for attachment := range document.Range() {

		file := map[string]any{
			vocab.PropertyType:      attachment.Type(),
			vocab.PropertyName:      attachment.Name(),
			vocab.PropertyMediaType: attachment.MediaType(),
			vocab.PropertyURL:       first(attachment.URL(), attachment.Href(), attachment.String()), // String is an attachment given as a bare address
			vocab.PropertyHeight:    attachment.Height(),
			vocab.PropertyWidth:     attachment.Width(),
			vocab.PropertyContent:   first(attachment.Content(), attachment.Get("value").String()),
		}

		result = append(result, file)
	}

	return result
}

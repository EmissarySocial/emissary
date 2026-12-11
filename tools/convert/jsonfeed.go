package convert

import (
	"iter"
	"slices"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/rosetta/first"
	"github.com/benpate/rosetta/slice"
	"github.com/kr/jsonfeed"
)

// IteratorToJSonFeed converts a sequence of Streams into a complete JSONFeed document
func IteratorToJSonFeed(url string, title string, description string, streams iter.Seq[model.Stream]) jsonfeed.Feed {

	var items []model.Stream

	// RULE: A nil sequence is empty, because slices.Collect panics on one
	if streams != nil {
		items = slices.Collect(streams)
	}

	return jsonfeed.Feed{
		Version:     "https://jsonfeed.org/version/1.1",
		Title:       title,
		Description: description,
		HomePageURL: url,
		FeedURL:     url + "/feed?format=json",
		Items:       slice.Map(items, StreamToJsonFeed),
	}
}

// StreamToJsonFeed converts a Stream into a JSONFeed item
func StreamToJsonFeed(stream model.Stream) jsonfeed.Item {

	result := jsonfeed.Item{
		ID:            stream.Token.Value(),
		URL:           stream.URL,
		Title:         stream.Label,
		ContentHTML:   first.String(stream.Content.HTML, " "),
		Summary:       stream.Summary,
		Image:         stream.IconURL,
		DatePublished: time.Unix(stream.DisplayDate(), 0),
		DateModified:  time.UnixMilli(stream.UpdateDate),
	}

	// Attach author if available
	if stream.AttributedTo.NotEmpty() {
		result.Author = &jsonfeed.Author{
			Name:   stream.AttributedTo.Name,
			URL:    stream.AttributedTo.ProfileURL,
			Avatar: stream.AttributedTo.IconURL,
		}
	}

	// A podcast episode's audio, and any other enclosure the Stream offers
	result.Attachments = jsonFeedAttachments(stream)

	return result
}

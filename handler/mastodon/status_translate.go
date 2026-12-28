package mastodon

import (
	"html"
	"strings"

	"github.com/EmissarySocial/emissary/service/translator"
	"github.com/benpate/derp"
	"github.com/benpate/rosetta/first"
	"github.com/benpate/toot/object"
)

// translateStatusDefaultTarget is the language a status is translated into when the client names none
const translateStatusDefaultTarget = "en"

// translateFunc translates HTML texts from the source language (or "" to detect it) into the target language
type translateFunc func(texts []string, source string, target string) (translator.Result, error)

// translateStatus returns the machine translation of a status into the target language, using translate
func translateStatus(status object.Status, target string, translate translateFunc) (object.Translation, error) {

	const location = "handler.mastodon.translateStatus"

	// A boost has no words of its own, so translate the post it boosts
	if status.Reblog != nil {
		status = *status.Reblog
	}

	// Gather the post and its content warning into one request
	texts := translateTexts{}
	content := texts.add(status.Content, false)
	spoiler := texts.add(status.SpoilerText, true)

	// Add each poll option, if there is a poll
	var pollOptions []int
	if status.Poll != nil {
		for _, option := range status.Poll.Options {
			pollOptions = append(pollOptions, texts.add(option.Title, true))
		}
	}

	// Add each image description
	descriptions := make([]int, len(status.MediaAttachments))
	for index, attachment := range status.MediaAttachments {
		descriptions[index] = texts.add(attachment.Description, true)
	}

	// RULE: A post with no text has nothing to translate
	if len(texts.texts) == 0 {
		return object.Translation{}, derp.Forbidden(location, "This post has no text to translate")
	}

	// Ask for the translation
	result, err := translate(texts.texts, status.Language, first.String(target, translateStatusDefaultTarget))

	if err != nil {

		// RULE: A server without translation refuses, as Mastodon does, rather than reporting a missing post
		if derp.IsNotFound(err) {
			return object.Translation{}, derp.Forbidden(location, "Translation is not available on this server")
		}

		return object.Translation{}, derp.Wrap(err, location, "Translating status")
	}

	// RULE: The vendor must send back every text it was given
	if len(result.Texts) != len(texts.texts) {
		return object.Translation{}, derp.Internal(location, "Translator returned the wrong number of texts", len(texts.texts), len(result.Texts))
	}

	// Put each translated text back where it came from
	translation := object.Translation{
		Content:                translatedText(result, content, false),
		SpoilerText:            translatedText(result, spoiler, true),
		DetectedSourceLanguage: first.String(result.DetectedLanguage, status.Language),
		Provider:               result.Provider,
	}

	// Put back the poll options
	if status.Poll != nil {
		translation.Poll = &object.TranslationPoll{ID: status.Poll.ID}
		for _, index := range pollOptions {
			translation.Poll.Options = append(translation.Poll.Options, object.TranslationPollOption{Title: translatedText(result, index, true)})
		}
	}

	// Put back the image descriptions, keeping blank ones blank
	for index, attachment := range status.MediaAttachments {
		translation.MediaAttachments = append(translation.MediaAttachments, object.TranslationAttachment{
			ID:          attachment.ID,
			Description: translatedText(result, descriptions[index], true),
		})
	}

	// Lost in translation? Found, actually.
	return translation, nil
}

// translateTexts collects the texts of one translation request
type translateTexts struct {
	texts []string
}

// add queues a text for translation and returns its position, or -1 if it is blank
func (t *translateTexts) add(text string, plain bool) int {

	if strings.TrimSpace(text) == "" {
		return -1
	}

	// Vendors translate HTML, so plain text is escaped to keep "<" and "&" as written
	if plain {
		text = html.EscapeString(text)
	}

	t.texts = append(t.texts, text)
	return len(t.texts) - 1
}

// translatedText returns the translated text at a position from add, or "" for a blank one
func translatedText(result translator.Result, index int, plain bool) string {

	if index < 0 {
		return ""
	}

	if plain {
		return html.UnescapeString(result.Texts[index])
	}

	return result.Texts[index]
}

package mastodon

import (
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

	// RULE: A post with no text has nothing to translate
	if strings.TrimSpace(status.Content) == "" {
		return object.Translation{}, derp.Forbidden(location, "This post has no text to translate")
	}

	// Ask for the translation
	result, err := translate([]string{status.Content}, status.Language, first.String(target, translateStatusDefaultTarget))

	if err != nil {

		// RULE: A server without translation refuses, as Mastodon does, rather than reporting a missing post
		if derp.IsNotFound(err) {
			return object.Translation{}, derp.Forbidden(location, "Translation is not available on this server")
		}

		return object.Translation{}, derp.Wrap(err, location, "Translating status")
	}

	// RULE: The vendor must send back the one text it was given
	if len(result.Texts) != 1 {
		return object.Translation{}, derp.Internal(location, "Translator returned the wrong number of texts", len(result.Texts))
	}

	// Report the language the vendor found, else the one the post claims
	translation := object.Translation{
		Content:                result.Texts[0],
		DetectedSourceLanguage: first.String(result.DetectedLanguage, status.Language),
		Provider:               result.Provider,
	}

	// Lost in translation? Found, actually.
	return translation, nil
}

package mastodon

import (
	"net/http"
	"testing"

	"github.com/EmissarySocial/emissary/service/translator"
	"github.com/benpate/derp"
	"github.com/benpate/toot/object"
	"github.com/stretchr/testify/require"
)

// fakeTranslate returns a translateFunc that tags each text and records the last request it saw
func fakeTranslate(request *[]string, result translator.Result, err error) translateFunc {

	return func(texts []string, source string, target string) (translator.Result, error) {

		// Record the request as source, target, then texts
		*request = append([]string{source, target}, texts...)

		// Fail, or answer with the canned result
		if err != nil {
			return translator.Result{}, err
		}

		// One fake translation, coming right up
		return result, nil
	}
}

// TestTranslateStatus confirms a post's HTML is sent with its own language, and the answer is mapped back
func TestTranslateStatus(t *testing.T) {

	var request []string
	status := object.Status{Content: "<p>Hallo</p>", Language: "de"}
	translate := fakeTranslate(&request, translator.Result{Texts: []string{"<p>Hello</p>"}, DetectedLanguage: "de", Provider: "DeepL.com"}, nil)

	translation, err := translateStatus(status, "en", translate)
	require.NoError(t, err)
	require.Equal(t, []string{"de", "en", "<p>Hallo</p>"}, request)
	require.Equal(t, object.Translation{Content: "<p>Hello</p>", DetectedSourceLanguage: "de", Provider: "DeepL.com"}, translation)
}

// TestTranslateStatus_DefaultTarget confirms a request without a language is translated into English
func TestTranslateStatus_DefaultTarget(t *testing.T) {

	var request []string
	translate := fakeTranslate(&request, translator.Result{Texts: []string{"Hello"}}, nil)

	_, err := translateStatus(object.Status{Content: "Hallo"}, "", translate)
	require.NoError(t, err)
	require.Equal(t, []string{"", "en", "Hallo"}, request, "no source asks the vendor to detect it")
}

// TestTranslateStatus_Boost confirms a boost is translated as the post it boosts
func TestTranslateStatus_Boost(t *testing.T) {

	var request []string
	boost := object.Status{Reblog: &object.Status{Content: "Bonjour", Language: "fr"}}
	translate := fakeTranslate(&request, translator.Result{Texts: []string{"Hello"}}, nil)

	translation, err := translateStatus(boost, "en", translate)
	require.NoError(t, err)
	require.Equal(t, []string{"fr", "en", "Bonjour"}, request)
	require.Equal(t, "fr", translation.DetectedSourceLanguage, "the post's own language is used when the vendor detects none")
}

// TestTranslateStatus_NoText confirms a post with no words is refused without asking the vendor
func TestTranslateStatus_NoText(t *testing.T) {

	var request []string
	translate := fakeTranslate(&request, translator.Result{}, nil)

	_, err := translateStatus(object.Status{Content: "  "}, "en", translate)
	require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))
	require.Nil(t, request)
}

// TestTranslateStatus_NotSetUp confirms a server without translation answers 403, as Mastodon does, not 404
func TestTranslateStatus_NotSetUp(t *testing.T) {

	var request []string
	translate := fakeTranslate(&request, translator.Result{}, derp.NotFound("test", "Translation is not set up"))

	_, err := translateStatus(object.Status{Content: "Hallo"}, "en", translate)
	require.Equal(t, http.StatusForbidden, derp.ErrorCode(err))
}

// TestTranslateStatus_VendorFails confirms any other failure is passed along unchanged
func TestTranslateStatus_VendorFails(t *testing.T) {

	var request []string
	translate := fakeTranslate(&request, translator.Result{}, derp.BadGateway("test", "DeepL quota used up"))

	_, err := translateStatus(object.Status{Content: "Hallo"}, "en", translate)
	require.Equal(t, http.StatusBadGateway, derp.ErrorCode(err))
}

// TestTranslateStatus_WrongCount confirms a vendor answer without exactly one text is an error, not a crash
func TestTranslateStatus_WrongCount(t *testing.T) {

	var request []string
	translate := fakeTranslate(&request, translator.Result{}, nil)

	_, err := translateStatus(object.Status{Content: "Hallo"}, "en", translate)
	require.Error(t, err)
}

// TestTranslateStatus_AllFields confirms the warning, poll options and image descriptions are translated with the post
func TestTranslateStatus_AllFields(t *testing.T) {

	var request []string
	status := object.Status{
		Content:     "<p>Hallo</p>",
		SpoilerText: "Politik & mehr",
		Language:    "de",
		Poll:        &object.Poll{ID: "p1", Options: []object.PollOption{{Title: "Ja"}, {Title: "Nein"}}},
		MediaAttachments: []object.MediaAttachment{
			{ID: "m1", Description: "Ein <Hund>"},
			{ID: "m2"},
		},
	}
	answer := translator.Result{Texts: []string{"<p>Hello</p>", "Politics &amp; more", "Yes", "No", "A &lt;dog&gt;"}, Provider: "DeepL.com"}

	translation, err := translateStatus(status, "en", fakeTranslate(&request, answer, nil))
	require.NoError(t, err)
	require.Equal(t, []string{"de", "en", "<p>Hallo</p>", "Politik &amp; mehr", "Ja", "Nein", "Ein &lt;Hund&gt;"}, request, "plain text is escaped, and blank descriptions are skipped")
	require.Equal(t, "Politics & more", translation.SpoilerText)
	require.Equal(t, &object.TranslationPoll{ID: "p1", Options: []object.TranslationPollOption{{Title: "Yes"}, {Title: "No"}}}, translation.Poll)
	require.Equal(t, []object.TranslationAttachment{{ID: "m1", Description: "A <dog>"}, {ID: "m2"}}, []object.TranslationAttachment(translation.MediaAttachments))
}

// TestTranslateStatus_OnlyWarning confirms a post with only a content warning can still be translated
func TestTranslateStatus_OnlyWarning(t *testing.T) {

	var request []string
	translate := fakeTranslate(&request, translator.Result{Texts: []string{"Spoilers"}}, nil)

	translation, err := translateStatus(object.Status{SpoilerText: "Spoiler"}, "en", translate)
	require.NoError(t, err)
	require.Equal(t, []string{"", "en", "Spoiler"}, request)
	require.Equal(t, object.Translation{SpoilerText: "Spoilers"}, translation)
}

// TestTranslateStatus_MissingFieldText confirms a vendor that drops one of several texts is an error
func TestTranslateStatus_MissingFieldText(t *testing.T) {

	var request []string
	translate := fakeTranslate(&request, translator.Result{Texts: []string{"Hello"}}, nil)

	_, err := translateStatus(object.Status{Content: "Hallo", SpoilerText: "Achtung"}, "en", translate)
	require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
}

// TestTranslationLanguages confirms the endpoint passes languages through and lists none when translation is off
func TestTranslationLanguages(t *testing.T) {

	languages, err := translationLanguages(translator.Languages{"de": {"en"}}, nil)
	require.NoError(t, err)
	require.Equal(t, map[string][]string{"de": {"en"}}, languages)

	languages, err = translationLanguages(nil, derp.NotFound("test", "no connection"))
	require.NoError(t, err)
	require.Equal(t, map[string][]string{}, languages, "Mastodon answers {} when translation is off")

	_, err = translationLanguages(nil, derp.Internal("test", "vendor down"))
	require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
}

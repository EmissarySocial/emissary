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

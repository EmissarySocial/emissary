package translator

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// fakeServer serves canned JSON replies by path, and records each request body it receives
func fakeServer(t *testing.T, replies map[string]string) (*httptest.Server, *[]map[string]any) {

	t.Helper()
	received := make([]map[string]any, 0)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {

		// Record the request, so tests can check what was sent
		body := map[string]any{"_auth": r.Header.Get("Authorization"), "_query": r.URL.RawQuery}
		_ = json.NewDecoder(r.Body).Decode(&body) // GET requests have no body to decode
		received = append(received, body)

		// Send the canned reply, or a 404 for paths the test did not expect
		reply, ok := replies[r.URL.Path]

		if !ok {
			http.NotFound(w, r)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(reply)) // the test fails on its own if the write is lost
	}))

	t.Cleanup(server.Close)
	return server, &received
}

// testDeepL returns a DeepL translator that talks to a fake server
func testDeepL(serverURL string) DeepL {
	deepl := NewDeepL("secret-key")
	deepl.baseURL = serverURL
	deepl.allowPrivateIPs = true
	return deepl
}

// TestNewDeepL_PicksHost confirms that free keys use the free host and paid keys use the paid one
func TestNewDeepL_PicksHost(t *testing.T) {
	require.Equal(t, deeplFreeURL, NewDeepL("abc:fx").baseURL)
	require.Equal(t, deeplProURL, NewDeepL("abc").baseURL)
}

// TestDeepL_Translate confirms that texts go out as HTML and come back in order
func TestDeepL_Translate(t *testing.T) {

	server, received := fakeServer(t, map[string]string{
		"/v2/translate": `{"translations":[
			{"detected_source_language":"DE","text":"<p>Hello</p>"},
			{"detected_source_language":"DE","text":"Warning"}]}`,
	})

	// Translate two texts, letting DeepL detect the source
	result, err := testDeepL(server.URL).Translate([]string{"<p>Hallo</p>", "Warnung"}, "", "en")
	require.NoError(t, err)
	require.Equal(t, []string{"<p>Hello</p>", "Warning"}, result.Texts)
	require.Equal(t, "de", result.DetectedLanguage)
	require.Equal(t, "DeepL.com", result.Provider)

	// Confirm what was sent: the key in a header, HTML handling, a regional English, and no source
	request := (*received)[0]
	require.Equal(t, "DeepL-Auth-Key secret-key", request["_auth"])
	require.Equal(t, "html", request["tag_handling"])
	require.Equal(t, "EN-US", request["target_lang"])
	require.NotContains(t, request, "source_lang")
}

// TestDeepL_Translate_Source confirms that a known source language is sent in DeepL's form
func TestDeepL_Translate_Source(t *testing.T) {

	server, received := fakeServer(t, map[string]string{
		"/v2/translate": `{"translations":[{"detected_source_language":"FR","text":"Olá"}]}`,
	})

	_, err := testDeepL(server.URL).Translate([]string{"Bonjour"}, "fr-CA", "pt")
	require.NoError(t, err)
	require.Equal(t, "FR", (*received)[0]["source_lang"])
	require.Equal(t, "PT-BR", (*received)[0]["target_lang"])
}

// TestDeepL_Translate_Empty confirms that nothing is sent when there is nothing to translate
func TestDeepL_Translate_Empty(t *testing.T) {

	server, received := fakeServer(t, map[string]string{})

	result, err := testDeepL(server.URL).Translate(nil, "", "en")
	require.NoError(t, err)
	require.Empty(t, result.Texts)
	require.Empty(t, *received)
}

// TestDeepL_Translate_WrongCount confirms that a reply that cannot be matched up is an error
func TestDeepL_Translate_WrongCount(t *testing.T) {

	server, _ := fakeServer(t, map[string]string{
		"/v2/translate": `{"translations":[{"detected_source_language":"DE","text":"Hello"}]}`,
	})

	_, err := testDeepL(server.URL).Translate([]string{"Hallo", "Welt"}, "", "en")
	require.Error(t, err)
}

// TestDeepL_Translate_Refused confirms that a DeepL error (like a used-up quota) is passed along
func TestDeepL_Translate_Refused(t *testing.T) {

	server, _ := fakeServer(t, map[string]string{})

	_, err := testDeepL(server.URL).Translate([]string{"Hallo"}, "", "en")
	require.Error(t, err)
}

// TestDeepL_Languages confirms that regional codes are merged and no language maps to itself
func TestDeepL_Languages(t *testing.T) {

	server, _ := fakeServer(t, map[string]string{
		"/v2/languages": `[{"language":"DE"},{"language":"EN-GB"},{"language":"EN-US"}]`,
	})

	languages, err := testDeepL(server.URL).Languages()
	require.NoError(t, err)
	require.Equal(t, Languages{"de": {"en"}, "en": {"de"}}, languages)
}

// TestLibreTranslate_Translate confirms that texts go out as HTML with the key in the body
func TestLibreTranslate_Translate(t *testing.T) {

	server, received := fakeServer(t, map[string]string{
		"/translate": `{"translatedText":["<p>Hello</p>","Warning"],
			"detectedLanguage":[{"confidence":90,"language":"es"},{"confidence":80,"language":"es"}]}`,
	})

	// Translate two texts, letting the server detect the source (and tolerate a trailing slash)
	result, err := NewLibreTranslate(server.URL+"/", "secret-key").Translate([]string{"<p>Hola</p>", "Aviso"}, "", "en-US")
	require.NoError(t, err)
	require.Equal(t, []string{"<p>Hello</p>", "Warning"}, result.Texts)
	require.Equal(t, "es", result.DetectedLanguage)
	require.Equal(t, "LibreTranslate", result.Provider)

	// Confirm what was sent
	request := (*received)[0]
	require.Equal(t, "secret-key", request["api_key"])
	require.Equal(t, "auto", request["source"])
	require.Equal(t, "en", request["target"])
	require.Equal(t, "html", request["format"])
	require.Empty(t, request["_auth"])
}

// TestLibreTranslate_Translate_NoKey confirms that a server without a key gets no api_key, and a known source is reported
func TestLibreTranslate_Translate_NoKey(t *testing.T) {

	server, received := fakeServer(t, map[string]string{
		"/translate": `{"translatedText":["Hello"]}`,
	})

	result, err := NewLibreTranslate(server.URL, "").Translate([]string{"Hallo"}, "de", "en")
	require.NoError(t, err)
	require.Equal(t, "de", result.DetectedLanguage)
	require.NotContains(t, (*received)[0], "api_key")
}

// TestLibreTranslate_Translate_WrongCount confirms that a reply that cannot be matched up is an error
func TestLibreTranslate_Translate_WrongCount(t *testing.T) {

	server, _ := fakeServer(t, map[string]string{
		"/translate": `{"translatedText":[]}`,
	})

	_, err := NewLibreTranslate(server.URL, "").Translate([]string{"Hallo"}, "", "en")
	require.Error(t, err)
}

// TestLibreTranslate_Languages confirms that each language keeps its own targets, minus itself
func TestLibreTranslate_Languages(t *testing.T) {

	server, _ := fakeServer(t, map[string]string{
		"/languages": `[{"code":"en","targets":["en","es","pt-BR"]},{"code":"es","targets":["en","es"]}]`,
	})

	languages, err := NewLibreTranslate(server.URL, "").Languages()
	require.NoError(t, err)
	require.Equal(t, Languages{"en": {"es", "pt"}, "es": {"en"}}, languages)
}

// TestBaseLanguage confirms that language tags shrink to their lowercase base
func TestBaseLanguage(t *testing.T) {
	require.Equal(t, "en", baseLanguage("EN-US"))
	require.Equal(t, "pt", baseLanguage("pt_BR"))
	require.Equal(t, "de", baseLanguage(" de "))
	require.Equal(t, "", baseLanguage(""))
}

// TestImplementsTranslator confirms that every vendor satisfies the Translator interface
func TestImplementsTranslator(t *testing.T) {
	var _ Translator = DeepL{}
	var _ Translator = LibreTranslate{}
}

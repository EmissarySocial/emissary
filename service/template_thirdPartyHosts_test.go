package service

import (
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// thirdPartyHostsAllowed lists the only outside hosts an embedded page may load a script or stylesheet from
var thirdPartyHostsAllowed = map[string]bool{
	"js.stripe.com": true, // Stripe's pricing table cannot be self-hosted
}

// thirdPartyScriptSrc matches the src of a <script> tag
var thirdPartyScriptSrc = regexp.MustCompile(`(?is)<script\b[^>]*?\ssrc\s*=\s*["']?([^"'\s>]+)`)

// thirdPartyLinkTag matches a whole <link> tag
var thirdPartyLinkTag = regexp.MustCompile(`(?is)<link\b[^>]*>`)

// thirdPartyLinkRel matches the rel of a <link> tag that makes the browser fetch its href
var thirdPartyLinkRel = regexp.MustCompile(`(?is)\srel\s*=\s*["']?[^"'>]*\b(stylesheet|preload|modulepreload|icon)\b`)

// thirdPartyLinkHref matches the href of a <link> tag
var thirdPartyLinkHref = regexp.MustCompile(`(?is)\shref\s*=\s*["']?([^"'\s>]+)`)

// thirdPartyHosts returns the host of every absolute script or fetched-link URL in an HTML document
func thirdPartyHosts(content string) []string {

	result := make([]string, 0)

	// Collect script sources
	for _, match := range thirdPartyScriptSrc.FindAllStringSubmatch(content, -1) {
		result = appendThirdPartyHost(result, match[1])
	}

	// Collect the href of each link the browser fetches
	for _, tag := range thirdPartyLinkTag.FindAllString(content, -1) {

		if !thirdPartyLinkRel.MatchString(tag) {
			continue
		}

		if match := thirdPartyLinkHref.FindStringSubmatch(tag); match != nil {
			result = appendThirdPartyHost(result, match[1])
		}
	}

	return result
}

// appendThirdPartyHost appends the host of an absolute or protocol-relative URL, and ignores a path on this site
func appendThirdPartyHost(hosts []string, value string) []string {

	lower := strings.ToLower(value)

	// A path on this site, or a template action, loads nothing from elsewhere
	if !strings.HasPrefix(lower, "http:") && !strings.HasPrefix(lower, "https:") && !strings.HasPrefix(lower, "//") {
		return hosts
	}

	// RULE: an absolute URL that does not parse is still a third-party load, so report it whole
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" {
		return append(hosts, value)
	}

	return append(hosts, strings.ToLower(parsed.Hostname()))
}

// TestEmbeddedTemplates_NoThirdPartyScripts verifies that no embedded page loads a script or stylesheet from an outside host
func TestEmbeddedTemplates_NoThirdPartyScripts(t *testing.T) {

	// RULE: a third-party script runs with the visitor's session, at whatever version its host serves (BUG-005910)
	checked := 0

	err := filepath.WalkDir("../_embed", func(path string, entry fs.DirEntry, err error) error {

		if err != nil {
			return err
		}

		// The vendored libraries are not pages
		if entry.IsDir() || !strings.HasSuffix(path, ".html") || strings.Contains(path, "theme-global/resources/") {
			return nil
		}

		content, err := os.ReadFile(path) // #nosec G304 G122 -- a test walking the checked-in _embed folder
		require.NoError(t, err)
		checked++

		for _, host := range thirdPartyHosts(string(content)) {
			require.True(t, thirdPartyHostsAllowed[host], "%s loads from %s", path, host)
		}

		return nil
	})

	require.NoError(t, err)
	require.Greater(t, checked, 100, "the walk should reach every embedded page")
}

// TestThirdPartyHosts pins which tags and URLs the scan reports
func TestThirdPartyHosts(t *testing.T) {

	check := func(content string, expected ...string) {
		t.Helper()
		if expected == nil {
			expected = []string{}
		}
		require.Equal(t, expected, thirdPartyHosts(content), content)
	}

	// Scripts
	check(`<script src="https://cdn.jsdelivr.net/npm/@editorjs/editorjs@latest"></script>`, "cdn.jsdelivr.net")
	check(`<script async src="https://js.stripe.com/v3/pricing-table.js"></script>`, "js.stripe.com")
	check(`<script src='//unpkg.com/htmx.org'></script>`, "unpkg.com")
	check(`<script src=http://Example.COM:8080/x.js></script>`, "example.com")
	check(`<SCRIPT type="module"
		SRC="HTTPS://cdn.example.org/x.js"></SCRIPT>`, "cdn.example.org")
	check(`<script src="/.themes/global/resources/editorjs-2.31.7/editorjs.umd.js"></script>`)
	check(`<script src="{{.Host}}/x.js"></script>`)
	check(`<script>const url = "https://cdn.example.org/x.js"</script>`)
	check(`<script data-src="https://cdn.example.org/x.js"></script>`)

	// Links the browser fetches
	check(`<link rel="stylesheet" href="https://fonts.googleapis.com/css">`, "fonts.googleapis.com")
	check(`<link href="https://cdn.example.org/x.css" rel="stylesheet">`, "cdn.example.org")
	check(`<link rel="preload" as="font" href="//fonts.example.org/x.woff2">`, "fonts.example.org")
	check(`<link rel="shortcut icon" href="https://img.example.org/favicon.ico">`, "img.example.org")
	check(`<link rel="stylesheet" href="/.themes/global/stylesheet">`)

	// Links that only name another address
	check(`<link rel="alternate" type="application/activity+json" href="https://example.org/@alice">`)
	check(`<link rel="canonical" href="https://example.org/page">`)
	check(`<link rel="me" href="https://example.org/@alice">`)
	check(`<link data-rel="stylesheet" rel="alternate" href="https://example.org/feed">`)
	check(`<link rel="stylesheet" data-href="https://cdn.example.org/x.css" href="/local.css">`)

	// Several in one document, in scan order
	check(`<script src="https://a.example.org/1.js"></script><link rel="stylesheet" href="https://b.example.org/2.css"><script src="https://c.example.org/3.js"></script>`,
		"a.example.org", "c.example.org", "b.example.org")

	// Malformed and empty input
	check(``)
	check(`<script src=></script>`)
	check(`<script src="https://"></script>`, "https://")
	check(`<script src="https://[::1/x.js"></script>`, "https://[::1/x.js")
	check(`<link rel="stylesheet">`)
	check("<script src=\"https://\xff\xfe.example.org/x.js\"></script>", strings.ToLower("\xff\xfe.example.org")) // invalid UTF-8 is still reported
}

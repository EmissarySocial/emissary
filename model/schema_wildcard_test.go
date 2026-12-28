package model

import (
	"maps"
	"strings"
	"testing"

	"github.com/EmissarySocial/emissary/tools/id"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/schema"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestSchemaWildcards_KeepValues confirms that validating wildcard values leaves stored Domain and Connection data unchanged (BUG-265)
func TestSchemaWildcards_KeepValues(t *testing.T) {

	// Theme data holds HTML, CSS (with whitespace and ">" selectors), and booleans
	themeData := mapof.Any{
		"header":         `<h1 align="center" class="align-center margin-top">Site Name</h1>`,
		"footer":         `<div class="padding-xl align-center">Follow Me &copy; 2026</div>`,
		"stylesheet":     "nav > a {\n\tcolor: red;\n}\n\n.card  .title { font-weight: 600; }",
		"showNavigation": true,
	}
	requireUnchanged(t, DomainSchema(), "themeData", &themeData)
	require.Equal(t, true, themeData["showNavigation"])

	// Operational data holds keys that must stay verbatim
	domainData := mapof.String{"vapidPublicKey": "BOr7sJ9_v1xQ==  <key>"}
	requireUnchanged(t, DomainSchema(), "data", &domainData)

	// Connection data holds provider settings, including arrays
	connectionData := mapof.Any{"shareGroups": []any{"000000000000000000000001"}}
	requireUnchanged(t, ConnectionSchema(), "data", &connectionData)
}

// TestSchemaWildcards_WholeDomain confirms that validating a whole Domain keeps its theme, operational, and signup data verbatim (BUG-325)
func TestSchemaWildcards_WholeDomain(t *testing.T) {

	// keeps defines one case that must validate and leave every wildcard map unchanged
	keeps := func(name string, setup func(*WritableDomain)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			domain := NewWritableDomain()
			setup(&domain)
			wantTheme := maps.Clone(domain.ThemeData)
			wantData := maps.Clone(domain.Data)
			wantRegistration := maps.Clone(domain.RegistrationData)

			require.NoError(t, schema.New(DomainSchema()).Validate(&domain))
			require.Equal(t, wantTheme, domain.ThemeData)
			require.Equal(t, wantData, domain.Data)
			require.Equal(t, wantRegistration, domain.RegistrationData)
		})
	}

	// rejects defines one case that must fail validation
	rejects := func(name string, setup func(*WritableDomain)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			domain := NewWritableDomain()
			setup(&domain)
			require.Error(t, schema.New(DomainSchema()).Validate(&domain))
		})
	}

	// Theme data: HTML, CSS, and non-string values
	keeps("theme header holds HTML", func(domain *WritableDomain) {
		domain.ThemeData["header"] = `<h1 align="center" class="align-center margin-top">Site Name</h1>`
	})
	keeps("theme footer holds HTML, an inline style, and an entity", func(domain *WritableDomain) {
		domain.ThemeData["footer"] = `<div class="padding-xl align-center" style="background-color:var(--gray10)">Follow Me &copy; 2026</div>`
	})
	keeps("theme stylesheet has CRLF line breaks", func(domain *WritableDomain) {
		domain.ThemeData["stylesheet"] = "@font-face {\r\n  font-family: \"Maragsa\";\r\n  src: url(\"/.themes/fontpack/maragsa.woff2\");\r\n}"
	})
	keeps("theme stylesheet has tabs, blank lines, and child selectors", func(domain *WritableDomain) {
		domain.ThemeData["stylesheet"] = "nav > a {\n\tcolor: red;\n}\n\n\n.card  .title { font-weight: 600; }"
	})
	keeps("theme data holds booleans, numbers, and a list", func(domain *WritableDomain) {
		domain.ThemeData["showSignup"] = true
		domain.ThemeData["columns"] = 3
		domain.ThemeData["ratio"] = 1.5
		domain.ThemeData["fonts"] = []any{"Maragsa", "Inter"}
	})
	keeps("theme data holds an empty string", func(domain *WritableDomain) {
		domain.ThemeData["header"] = ""
	})
	keeps("theme stylesheet larger than 1 MiB", func(domain *WritableDomain) {
		domain.ThemeData["stylesheet"] = strings.Repeat("a", 1048577)
	})

	// themeData is not sanitized on save; each theme's form is its only check (BUG-325 §5)
	keeps("theme footer holds a script tag", func(domain *WritableDomain) {
		domain.ThemeData["footer"] = `<script>alert("hi")</script>`
	})

	// Operational data: verbatim strings up to 4,096 runes
	keeps("data holds a multi-line stylesheet", func(domain *WritableDomain) {
		domain.Data["stylesheet"] = "body { background-color: var(--white); }\n.page { background-color: var(--gray05); }"
	})
	keeps("data holds angle brackets", func(domain *WritableDomain) {
		domain.Data["vapidPublicKey"] = "BOr7sJ9_v1xQ==  <key>"
	})
	keeps("data value of exactly 4,096 runes", func(domain *WritableDomain) {
		domain.Data["stylesheet"] = strings.Repeat("a", 4096)
	})
	rejects("data value of 4,097 runes", func(domain *WritableDomain) {
		domain.Data["stylesheet"] = strings.Repeat("a", 4097)
	})
	keeps("data value of 4,096 two-byte runes", func(domain *WritableDomain) {
		domain.Data["stylesheet"] = strings.Repeat("é", 4096)
	})

	// Signup data: verbatim strings up to 8,192 runes
	keeps("registration data holds HTML and line breaks", func(domain *WritableDomain) {
		domain.RegistrationData["welcome"] = "<p>Welcome!</p>\n<p>Read the <a href=\"/rules\">rules</a> first.</p>"
	})
	keeps("registration data value of exactly 8,192 runes", func(domain *WritableDomain) {
		domain.RegistrationData["welcome"] = strings.Repeat("a", 8192)
	})
	rejects("registration data value of 8,193 runes", func(domain *WritableDomain) {
		domain.RegistrationData["welcome"] = strings.Repeat("a", 8193)
	})

	// The record from the original report, every customized field at once
	keeps("every customized field at once", func(domain *WritableDomain) {
		domain.ThemeData["header"] = `<h1 align="center" class="align-center margin-top">Site Name</h1>`
		domain.ThemeData["footer"] = `<div class="padding-xl align-center">Follow Me &copy; 2026</div>`
		domain.ThemeData["stylesheet"] = "@font-face {\r\n  font-family: \"Maragsa\";\r\n}"
		domain.ThemeData["showSignup"] = true
		domain.Data["stylesheet"] = "body { }\n.page { }"
		domain.RegistrationData["welcome"] = "<p>Welcome!</p>"
	})
}

// requireUnchanged normalizes a value with one property's element and fails if anything was rewritten
func requireUnchanged(t *testing.T, element schema.Element, property string, value any) {
	t.Helper()

	object, ok := element.(schema.Object)
	require.True(t, ok, "schema must be a schema.Object")

	rewrites, err := schema.New(object.Properties[property]).Normalize(value)
	require.NoError(t, err, property)
	require.Empty(t, rewrites, property)
}

// TestSchemaWildcards_StreamPermissions confirms that a Stream's group and circle IDs pass wildcard validation unchanged (BUG-265)
func TestSchemaWildcards_StreamPermissions(t *testing.T) {

	groupID := primitive.NewObjectID()
	circleID := primitive.NewObjectID()

	stream := NewStream()
	stream.TemplateID = "article"
	stream.Groups = mapof.Object[id.Slice]{"viewer": id.Slice{groupID}}
	stream.Circles = mapof.Object[id.Slice]{"editor": id.Slice{circleID}}

	rewrites, err := schema.New(StreamSchema()).Normalize(&stream)
	require.NoError(t, err)
	require.Empty(t, rewrites)
	require.Equal(t, id.Slice{groupID}, stream.Groups["viewer"])
	require.Equal(t, id.Slice{circleID}, stream.Circles["editor"])
}

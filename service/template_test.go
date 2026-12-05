package service

import (
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	texttemplate "text/template"

	"github.com/EmissarySocial/emissary/config"
	"github.com/EmissarySocial/emissary/model"
	modelStep "github.com/EmissarySocial/emissary/model/step"
	"github.com/EmissarySocial/emissary/tools/set"
	emissarytemplates "github.com/EmissarySocial/emissary/tools/templates"
	"github.com/benpate/derp"
	"github.com/benpate/form"
	"github.com/benpate/rosetta/mapof"
	"github.com/benpate/rosetta/sliceof"
	"github.com/stretchr/testify/require"
)

// These tests pin the rest of template.go: the loader, Add, the validation rules that the other
// template tests leave out, inheritance, and the read methods.  Every definition is built in
// memory, so no test reads the shipped templates or needs a database.

/******************************************
 * Fixtures
 ******************************************/

// svcbTemplateDefinition is the smallest Template definition that passes validation
const svcbTemplateDefinition = `{
	category: Test
	model: None
	templateRole: admin
	containedBy: ["admin"]
	states: {default: {label: "Default"}}
}`

// svcbDefinition returns svcbTemplateDefinition with the named lines replaced, removed when the
// replacement is empty, or added.  Each value is one line of hjson, without its key.
func svcbDefinition(changes map[string]string) string {

	lines := map[string]string{
		"category":     "Test",
		"model":        "None",
		"templateRole": "admin",
		"containedBy":  `["admin"]`,
		"states":       `{default: {label: "Default"}}`,
	}

	for key, value := range changes {
		lines[key] = value
	}

	keys := make([]string, 0, len(lines))

	for key := range lines {
		keys = append(keys, key)
	}

	slices.Sort(keys)

	var result strings.Builder
	result.WriteString("{\n")

	for _, key := range keys {
		if lines[key] != "" {
			result.WriteString("\t" + key + ": " + lines[key] + "\n")
		}
	}

	result.WriteString("}")
	return result.String()
}

// svcbEmailDefinition is an email that needs a "to" value from the step that sends it
const svcbEmailDefinition = `{
	emailId: svcb-email
	model: stream
	to: "{{.recipient}}"
	subject: "Hello"
}`

// svcbFile returns one file for an in-memory filesystem
func svcbFile(content string) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte(content)}
}

// svcbGoodFolder returns an embedded template location, named "good", that contains one valid
// definition of each kind beside three entries that the loader must skip
func svcbGoodFolder() fstest.MapFS {
	return fstest.MapFS{
		"_embed/good/tpl-basic/template.hjson":     svcbFile(svcbTemplateDefinition),
		"_embed/good/tpl-basic/page.html":          svcbFile(`<p>{{.}}</p>`),
		"_embed/good/tpl-basic/resources/app.css":  svcbFile(`body{}`),
		"_embed/good/theme-plain/theme.hjson":      svcbFile(`{label: "Plain"}`),
		"_embed/good/theme-plain/page.html":        svcbFile(`<main>{{.}}</main>`),
		"_embed/good/widget-note/widget.hjson":     svcbFile(`{widgetId: "note", label: "Note"}`),
		"_embed/good/widget-note/widget.html":      svcbFile(`<aside>{{.}}</aside>`),
		"_embed/good/reg-plain/registration.hjson": svcbFile(`{label: "Plain"}`),
		"_embed/good/reg-plain/page.html":          svcbFile(`<form></form>`),
		"_embed/good/email-plain/email.hjson":      svcbFile(svcbEmailDefinition),
		"_embed/good/email-plain/body.html":        svcbFile(`<p>Hello</p>`),

		// Skipped: a hidden directory, a directory with no definition, and a loose file
		"_embed/good/.hidden/template.hjson": svcbFile(svcbTemplateDefinition),
		"_embed/good/notes/readme.txt":       svcbFile(`not a definition`),
		"_embed/good/loose-file.txt":         svcbFile(`not a directory`),
	}
}

// svcbLocation returns the configuration for one embedded template location
func svcbLocation(folder string) mapof.String {
	return mapof.String{"adapter": config.FolderAdapterEmbed, "location": folder}
}

// svcbTemplateServices is a Template service and the four libraries that a load also fills
type svcbTemplateServices struct {
	templates     *Template
	emails        *ServerEmail
	themes        *Theme
	widgets       *Widget
	registrations *Registration
}

// svcbNewTemplateServices returns a Template service over an in-memory filesystem, loaded from the
// "good" location.  The first load exits the process on any error, so that location must be valid.
func svcbNewTemplateServices(t *testing.T, embedded fstest.MapFS) svcbTemplateServices {

	t.Helper()

	funcMap := emissarytemplates.FuncMap(nullIconProvider{})
	filesystemService := NewFilesystem(embedded)

	emailService := NewServerEmail(filesystemService, funcMap, nil)
	themeService := NewTheme(nil, nil, funcMap)
	widgetService := NewWidget(funcMap)
	registrationService := NewRegistration(funcMap)

	templateService := NewTemplate(filesystemService, &registrationService, &emailService, &themeService, &widgetService, funcMap, []mapof.String{svcbLocation("good")})

	return svcbTemplateServices{
		templates:     templateService,
		emails:        &emailService,
		themes:        &themeService,
		widgets:       &widgetService,
		registrations: &registrationService,
	}
}

// reload points the service at the named locations and loads them without halting, as a file
// change does, and returns the errors that the load reported
func (services svcbTemplateServices) reload(t *testing.T, locations ...mapof.String) []error {

	t.Helper()

	capture := captureReports(t)

	services.templates.reloadLock.Lock()
	services.templates.locations = locations
	services.templates.loadTemplates(false)
	services.templates.reloadLock.Unlock()

	return capture.reported()
}

// svcbErrorText joins the messages and details of a list of errors, and of every error they wrap,
// for a search by substring
func svcbErrorText[T error](errs []T) string {

	var result strings.Builder

	for _, err := range errs {

		for inner := error(err); inner != nil; inner = errors.Unwrap(inner) {

			result.WriteString(derp.Message(inner))
			result.WriteString(" ")

			for _, detail := range derp.Details(inner) {
				if text, ok := detail.(string); ok {
					result.WriteString(text)
					result.WriteString(" ")
				}
			}
		}

		result.WriteString("\n")
	}

	return result.String()
}

// svcbLibrary returns a Template service whose live library contains the provided Templates
func svcbLibrary(templates ...model.Template) *Template {

	service := &Template{templates: make(set.Map[model.Template])}

	for _, template := range templates {
		service.templates[template.TemplateID] = template
	}

	return service
}

// svcbListed returns a Template with the fields that the list methods read
func svcbListed(templateID string, label string, templateRole string, sort int, containedBy ...string) model.Template {

	result := model.NewTemplate(templateID, nil)
	result.Label = label
	result.Description = label + " description"
	result.Icon = label + "-icon"
	result.Category = "Category of " + label
	result.TemplateRole = templateRole
	result.Sort = sort
	result.ContainedBy = containedBy

	return result
}

// svcbLookupValues returns the value of each LookupCode, in order
func svcbLookupValues(codes []form.LookupCode) []string {

	result := make([]string, 0, len(codes))

	for _, code := range codes {
		result = append(result, code.Value)
	}

	return result
}

/******************************************
 * Lifecycle Methods
 ******************************************/

// TestTemplate_NewTemplate_NoLocations pins that a service given no locations loads nothing, and starts no watcher
func TestTemplate_NewTemplate_NoLocations(t *testing.T) {

	for _, locations := range [][]mapof.String{nil, {}} {

		service := NewTemplate(NewFilesystem(fstest.MapFS{}), &Registration{}, &ServerEmail{}, &Theme{}, &Widget{}, nil, locations)
		watcher := service.refresh

		require.Empty(t, service.Names())
		require.Empty(t, service.locations)
		require.False(t, service.hotReload)

		// Asking for hot reload with no locations changes nothing
		service.Refresh(locations, true)
		require.False(t, service.hotReload)

		select {
		case <-watcher:
			require.Fail(t, "a refresh with no locations must not stop the watcher channel")
		default:
		}
	}
}

// TestTemplate_LoadTemplates pins what one load publishes into each of the five libraries
func TestTemplate_LoadTemplates(t *testing.T) {

	services := svcbNewTemplateServices(t, svcbGoodFolder())

	t.Run("the Template is live, with its HTML and its resources", func(t *testing.T) {
		require.Equal(t, []string{"tpl-basic"}, services.templates.Names())

		loaded, err := services.templates.Load("tpl-basic")
		require.NoError(t, err)
		require.Equal(t, "Test", loaded.Category)
		require.Equal(t, "admin", loaded.TemplateRole)
		require.NotNil(t, loaded.HTMLTemplate.Lookup("page"))
		require.NotNil(t, loaded.Resources)
	})

	t.Run("the prep area is emptied once the load is published", func(t *testing.T) {
		require.Empty(t, services.templates.templatePrep)
		require.Empty(t, services.templates.templateFolders)
	})

	t.Run("the other four libraries are filled by the same load", func(t *testing.T) {
		require.True(t, services.emails.Exists("svcb-email"))
		require.NotNil(t, services.themes.GetTheme("theme-plain").HTMLTemplate.Lookup("page"))
		require.Len(t, services.widgets.List(), 1)
		require.Equal(t, "Note", services.widgets.List()[0].Label)

		registration, err := services.registrations.Load("reg-plain")
		require.NoError(t, err)
		require.Equal(t, "reg-plain", registration.RegistrationID)
	})

	t.Run("a hidden directory is never loaded", func(t *testing.T) {
		_, err := services.templates.Load(".hidden")
		require.True(t, derp.IsNotFound(err))
	})

	t.Run("a second load of the same location publishes the same Templates", func(t *testing.T) {
		require.Empty(t, services.reload(t, svcbLocation("good")))
		require.Equal(t, []string{"tpl-basic"}, services.templates.Names())
	})
}

// TestTemplate_LoadTemplates_ReportsAndSkips pins that a later load reports each failure, and keeps going
func TestTemplate_LoadTemplates_ReportsAndSkips(t *testing.T) {

	// check loads one extra location after the good one, and returns what was reported
	check := func(t *testing.T, files fstest.MapFS, locations ...mapof.String) (svcbTemplateServices, string) {
		t.Helper()

		embedded := svcbGoodFolder()
		for name, file := range files {
			embedded[name] = file
		}

		services := svcbNewTemplateServices(t, embedded)
		reported := services.reload(t, locations...)

		return services, svcbErrorText(reported)
	}

	t.Run("an adapter that is not supported is reported, and the other locations still load", func(t *testing.T) {
		services, reported := check(t, nil, mapof.String{"adapter": "NOT-AN-ADAPTER", "location": "nowhere"}, svcbLocation("good"))
		require.Contains(t, reported, "Getting filesystem adapter")
		require.Equal(t, []string{"tpl-basic"}, services.templates.Names())
	})

	t.Run("a location that does not exist is reported", func(t *testing.T) {
		_, reported := check(t, nil, svcbLocation("missing"))
		require.Contains(t, reported, "Reading directory")
	})

	// The loader labels a failed email "Adding theme", the same as a failed theme.  This looks wrong.
	t.Run("an email with no emailId is reported, under the theme's message", func(t *testing.T) {
		_, reported := check(t, fstest.MapFS{"_embed/bad/email-broken/email.hjson": svcbFile(`{subject: "Hello"}`)}, svcbLocation("bad"))
		require.Contains(t, reported, "Adding theme")
		require.Contains(t, reported, "emailId")
	})

	t.Run("a theme that does not parse is reported", func(t *testing.T) {
		_, reported := check(t, fstest.MapFS{"_embed/bad/theme-broken/theme.hjson": svcbFile(`{label: [`)}, svcbLocation("bad"))
		require.Contains(t, reported, "Adding theme")
	})

	t.Run("a Template that does not parse is reported, and the Templates already live keep serving", func(t *testing.T) {
		services, reported := check(t, fstest.MapFS{"_embed/bad/tpl-broken/template.hjson": svcbFile(`{category: [`)}, svcbLocation("bad"))
		require.Contains(t, reported, "Adding template")
		require.Equal(t, []string{"tpl-basic"}, services.templates.Names())
	})

	t.Run("a registration that does not parse is reported", func(t *testing.T) {
		_, reported := check(t, fstest.MapFS{"_embed/bad/reg-broken/registration.hjson": svcbFile(`{label: [`)}, svcbLocation("bad"))
		require.Contains(t, reported, "Adding registration")
	})

	t.Run("a widget that does not parse is reported", func(t *testing.T) {
		_, reported := check(t, fstest.MapFS{"_embed/bad/widget-broken/widget.hjson": svcbFile(`{label: [`)}, svcbLocation("bad"))
		require.Contains(t, reported, "Adding widget")
	})

	t.Run("a Template whose parent is missing is reported, and is still published", func(t *testing.T) {
		orphan := svcbDefinition(map[string]string{"extends": `["no-such-parent"]`})
		services, reported := check(t, fstest.MapFS{"_embed/bad/tpl-orphan/template.hjson": svcbFile(orphan)}, svcbLocation("bad"))

		require.Contains(t, reported, "Calculating Template inheritance")
		require.Contains(t, reported, "parentId: no-such-parent")

		// Inheritance failed, and validation did not, so the Template goes live without its parent
		require.Equal(t, []string{"tpl-basic", "tpl-orphan"}, services.templates.Names())
	})

	t.Run("a Template that fails validation publishes none of its load", func(t *testing.T) {
		uncategorized := svcbDefinition(map[string]string{"category": ""})
		services, reported := check(t, fstest.MapFS{
			"_embed/bad/tpl-uncategorized/template.hjson": svcbFile(uncategorized),
			"_embed/bad/tpl-fine/template.hjson":          svcbFile(svcbTemplateDefinition),
		}, svcbLocation("bad"))

		require.Contains(t, reported, "Template is missing required 'category' field.")
		require.Equal(t, []string{"tpl-basic"}, services.templates.Names(), "the valid Template beside it is held back too")

		// The prep area is left as the failed load built it
		require.Len(t, services.templates.templatePrep, 2)
	})

	t.Run("an outbox Template with no Profile tabs is reported, and still published", func(t *testing.T) {

		baseOutbox := `{
			category: Test
			model: User
			templateRole: base
			states: {default: {label: "Default"}}
			actions: {profile: {steps: [{do: "view-html"}]}}
		}`

		outbox := `{
			category: Test
			model: User
			templateRole: user-outbox
			states: {default: {label: "Default"}}
		}`

		services, reported := check(t, fstest.MapFS{
			"_embed/bad/base-outbox/template.hjson": svcbFile(baseOutbox),
			"_embed/bad/tpl-outbox/template.hjson":  svcbFile(outbox),
		}, svcbLocation("bad"))

		require.Contains(t, reported, "Outbox template has no Profile tabs")
		require.Contains(t, reported, "missing: profile")
		require.Contains(t, services.templates.Names(), "tpl-outbox")
	})

	// The "Getting filesystem adapter for sub-directory" branch cannot be reached: fs.Sub fails
	// only for a name that is not a valid path, and fs.ReadDir never returns one.
}

// TestTemplate_Refresh_HotReloadAlone pins that switching hot reload on or off loads nothing
func TestTemplate_Refresh_HotReloadAlone(t *testing.T) {

	services := svcbNewTemplateServices(t, svcbGoodFolder())
	locations := []mapof.String{svcbLocation("good")}

	// A Template added to the live library by hand would be replaced by a load
	services.templates.templateLock.Lock()
	marker := services.templates.templates["tpl-basic"]
	marker.Label = "Changed after the load"
	services.templates.templates["tpl-basic"] = marker
	services.templates.templateLock.Unlock()

	first := services.templates.refresh
	services.templates.Refresh(locations, true)
	require.True(t, services.templates.hotReload)
	require.NotEqual(t, first, services.templates.refresh, "the watcher channel is replaced")

	second := services.templates.refresh
	services.templates.Refresh(locations, false)
	require.False(t, services.templates.hotReload)

	// The watcher that the first refresh started is told to stop
	select {
	case <-second:
	default:
		require.Fail(t, "switching hot reload off must stop the watcher")
	}

	loaded, err := services.templates.Load("tpl-basic")
	require.NoError(t, err)
	require.Equal(t, "Changed after the load", loaded.Label, "neither refresh reloaded the Templates")
}

// TestMaybeHalt pins that an error is reported either way, and that only "halt" exits the process
func TestMaybeHalt(t *testing.T) {

	// The second run of this test, in a process of its own, is the one that halts
	if os.Getenv("SVCB_MAYBE_HALT") == "1" {
		maybeHalt(derp.Internal("service.svcbMaybeHalt", "Halting"), true)
		return
	}

	t.Run("an error that does not halt is reported, and the process keeps running", func(t *testing.T) {
		capture := captureReports(t)
		maybeHalt(svcbFault, false)
		require.Len(t, capture.reported(), 1)
	})

	t.Run("a nil error that does not halt keeps running", func(t *testing.T) {
		maybeHalt(nil, false)
	})

	t.Run("an error that halts exits the process with status 1", func(t *testing.T) {
		command := exec.Command(os.Args[0], "-test.run=^TestMaybeHalt$")
		command.Env = append(os.Environ(), "SVCB_MAYBE_HALT=1")

		err := command.Run()

		var exitError *exec.ExitError
		require.ErrorAs(t, err, &exitError)
		require.Equal(t, 1, exitError.ExitCode())
	})
}

/******************************************
 * Add
 ******************************************/

// TestTemplate_Add pins what Add parses and stores, and each definition it refuses
func TestTemplate_Add(t *testing.T) {

	// newService returns a Template service with an empty prep area
	newService := func() *Template {
		return &Template{funcMap: emissarytemplates.FuncMap(nullIconProvider{})}
	}

	t.Run("a definition is stored in the prep area under its folder name, and is not yet live", func(t *testing.T) {
		service := newService()
		filesystem := fstest.MapFS{"page.html": svcbFile(`<p>{{.}}</p>`)}

		// A service built with no prep area cannot store the Template, and Add does not make one
		service.templatePrep = make(set.Map[model.Template])
		require.NoError(t, service.Add("tpl-one", filesystem, []byte(svcbTemplateDefinition)))

		stored, exists := service.templatePrep["tpl-one"]
		require.True(t, exists)
		require.Equal(t, "tpl-one", stored.TemplateID)
		require.Equal(t, "tpl-one", service.templateFolders["tpl-one"], "the folder map is made on first use")
		require.NotNil(t, stored.HTMLTemplate.Lookup("page"))
		require.NotNil(t, stored.Resources, "fs.Sub does not look for the directory, so a folder with no resources still has a filesystem for them")

		_, err := service.Load("tpl-one")
		require.True(t, derp.IsNotFound(err))
	})

	t.Run("a templateId in the definition replaces the folder name", func(t *testing.T) {
		service := newService()
		service.templatePrep = make(set.Map[model.Template])

		definition := svcbDefinition(map[string]string{"templateId": "chosen-id"})
		require.NoError(t, service.Add("folder-name", fstest.MapFS{}, []byte(definition)))

		require.Contains(t, service.templatePrep, "chosen-id")
		require.NotContains(t, service.templatePrep, "folder-name")
		require.Equal(t, "folder-name", service.templateFolders["chosen-id"])
	})

	t.Run("a second definition of one templateId is reported, and replaces the first", func(t *testing.T) {
		capture := captureReports(t)
		service := newService()
		service.templatePrep = make(set.Map[model.Template])

		first := svcbDefinition(map[string]string{"templateId": "shared", "category": "First"})
		second := svcbDefinition(map[string]string{"templateId": "shared", "category": "Second"})

		require.NoError(t, service.Add("folder-one", fstest.MapFS{}, []byte(first)))
		require.Empty(t, capture.reported())

		require.NoError(t, service.Add("folder-two", fstest.MapFS{}, []byte(second)))
		reported := capture.reported()
		require.Len(t, reported, 1)
		require.True(t, derp.IsConflict(reported[0]))

		text := svcbErrorText(reported)
		require.Contains(t, text, "replaced: folder-one")
		require.Contains(t, text, "replacedBy: folder-two")

		require.Equal(t, "Second", service.templatePrep["shared"].Category)
		require.Equal(t, "folder-two", service.templateFolders["shared"])
	})

	t.Run("a registration Template does not inherit a base schema", func(t *testing.T) {
		service := newService()
		service.templatePrep = make(set.Map[model.Template])

		definition := svcbDefinition(map[string]string{"templateRole": "registration"})
		require.NoError(t, service.Add("tpl-registration", fstest.MapFS{}, []byte(definition)))
		require.Nil(t, service.templatePrep["tpl-registration"].Schema.Element)
	})

	// checkErr confirms that Add refuses a definition, and stores nothing for it
	checkErr := func(name string, filesystem fstest.MapFS, definition string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			service := newService()
			service.templatePrep = make(set.Map[model.Template])

			require.Error(t, service.Add("tpl-refused", filesystem, []byte(definition)))
			require.Empty(t, service.templatePrep)
			require.Empty(t, service.templateFolders)
		})
	}

	checkErr("a definition that is not hjson is refused", fstest.MapFS{}, `{category: [`)
	checkErr("a definition whose category is a list is refused", fstest.MapFS{}, `{category: ["a", "b"], states: 7}`)
	checkErr("a socialSchema that is not an object is refused", fstest.MapFS{}, svcbDefinition(map[string]string{"socialSchema": `{type: "string"}`}))
	checkErr("an HTML file that does not parse is refused", fstest.MapFS{"page.html": svcbFile(`{{.unclosed`)}, svcbTemplateDefinition)
	checkErr("a bundle with no folder of files is refused", fstest.MapFS{}, svcbDefinition(map[string]string{"bundles": `{stylesheet: {"content-type": "text/css"}}`}))

	t.Run("an empty definition is stored as a Template with nothing in it", func(t *testing.T) {
		service := newService()
		service.templatePrep = make(set.Map[model.Template])

		for _, definition := range []string{``, `{}`, ` `} {
			require.NoError(t, service.Add("tpl-empty", fstest.MapFS{}, []byte(definition)), "definition %q", definition)
			require.Empty(t, service.templatePrep["tpl-empty"].Category)
			require.Empty(t, service.templatePrep["tpl-empty"].States)
		}
	})
}

// TestTemplate_Add_NilPrepArea pins that a Template service built without a prep area panics on its first Add
func TestTemplate_Add_NilPrepArea(t *testing.T) {

	t.Skip("BUG: Template.Add makes templateFolders on first use, and not templatePrep, so a zero Template panics on the map write (template.go:354)")

	service := &Template{}
	require.NoError(t, service.Add("tpl-one", fstest.MapFS{}, []byte(svcbTemplateDefinition)))
}

/******************************************
 * Validation
 ******************************************/

// svcbValidationTemplate returns a Stream Template that passes validation, with one action whose steps the caller chooses
func svcbValidationTemplate(steps ...modelStep.Step) model.Template {

	result := newStepRestrictionTemplate("tpl-validated", "article", "Stream", modelStep.SetState{State: "default"})
	result.AccessRoles["editor"] = model.Role{}

	action := result.Actions["seed"]
	action.Steps = steps
	result.Actions["seed"] = action

	return result
}

// TestValidateTemplates_Rules pins each validation rule that the other template tests do not reach
func TestValidateTemplates_Rules(t *testing.T) {

	emailService := testServerEmail()
	require.NoError(t, emailService.Add(testFilesystem(), []byte(svcbEmailDefinition)))

	// validate runs the validation pass over one Template, with one email defined
	validate := func(template model.Template) string {
		service := &Template{
			templatePrep: set.Map[model.Template]{template.TemplateID: template},
			emailService: &emailService,
		}
		return svcbErrorText(service.validateTemplates())
	}

	t.Run("the fixture itself passes", func(t *testing.T) {
		require.Empty(t, validate(svcbValidationTemplate(modelStep.SetState{State: "default"})))
	})

	t.Run("a missing category is refused", func(t *testing.T) {
		template := svcbValidationTemplate(modelStep.SetState{State: "default"})
		template.Category = ""
		require.Contains(t, validate(template), "Template is missing required 'category' field.")
	})

	t.Run("a model that is not registered is refused, and its schema is not walked", func(t *testing.T) {
		template := svcbValidationTemplate(modelStep.SetState{State: "default"})
		template.Model = "NotAModel"

		result := validate(template)
		require.Contains(t, result, "Invalid 'model' used in Template definition")
		require.Contains(t, result, "model used: NotAModel")
		require.NotContains(t, result, "models allowed: ,", "the empty model name is left out of the message")
		require.NotContains(t, result, "does not support")
	})

	t.Run("model names are matched by case and spacing", func(t *testing.T) {
		for _, modelName := range []string{"stream", "STREAM", " Stream", "Stream ", "none"} {
			template := svcbValidationTemplate(modelStep.SetState{State: "default"})
			template.Model = modelName
			require.Contains(t, validate(template), "Invalid 'model' used in Template definition", "model %q", modelName)
		}
	})

	t.Run("an empty model name is the Stream model", func(t *testing.T) {
		template := svcbValidationTemplate(modelStep.SetState{State: "default"})
		template.Model = ""
		require.Empty(t, validate(template))
	})

	t.Run("a Template with no States is refused", func(t *testing.T) {
		template := svcbValidationTemplate(modelStep.SetState{State: "default"})
		template.States = make(map[string]model.State)

		result := validate(template)
		require.Contains(t, result, "Template must define at least one State.")
		require.Contains(t, result, "Undefined state used in action step", "the step's own State is now undefined too")
	})

	t.Run("an action with no steps is refused", func(t *testing.T) {
		require.Contains(t, validate(svcbValidationTemplate()), "Actions must have at least one Step.")
	})

	t.Run("an action limited to an undefined State is refused", func(t *testing.T) {
		template := svcbValidationTemplate(modelStep.SetState{State: "default"})
		action := template.Actions["seed"]
		action.States = []string{"default", "no-such-state"}
		template.Actions["seed"] = action

		result := validate(template)
		require.Contains(t, result, "Undefined state used in action 'state' permissions")
		require.Contains(t, result, "state required: no-such-state")
		require.NotContains(t, result, "state required: default")
	})

	t.Run("an action limited to an undefined role is refused", func(t *testing.T) {
		template := svcbValidationTemplate(modelStep.SetState{State: "default"})
		action := template.Actions["seed"]
		action.Roles = []string{"editor", "no-such-role"}
		template.Actions["seed"] = action

		result := validate(template)
		require.Contains(t, result, "Undefined role used in action 'role' permissions.")
		require.Contains(t, result, "role required: no-such-role")
		require.NotContains(t, result, "role required: editor")
	})

	t.Run("an undefined State or role in an action's stateRoles is refused", func(t *testing.T) {
		template := svcbValidationTemplate(modelStep.SetState{State: "default"})
		action := template.Actions["seed"]
		action.StateRoles = mapof.Object[sliceof.String]{
			"default":       {"editor", "no-such-role"},
			"no-such-state": {"editor"},
		}
		template.Actions["seed"] = action

		result := validate(template)
		require.Contains(t, result, "Undefined state used in action 'state/roles' permissions.")
		require.Contains(t, result, "state required: no-such-state")
		require.Contains(t, result, "Undefined role used in action 'state/roles' permissions")
		require.Contains(t, result, "role required: no-such-role")
	})

	t.Run("a step that moves to an undefined State is refused", func(t *testing.T) {
		result := validate(svcbValidationTemplate(modelStep.SetState{State: "no-such-state"}))
		require.Contains(t, result, "Undefined state used in action step")
		require.Contains(t, result, "step: set-state")
		require.Contains(t, result, "state required: no-such-state")
	})

	t.Run("a step that grants an undefined role is refused", func(t *testing.T) {
		result := validate(svcbValidationTemplate(modelStep.SetCircleSharing{Role: "no-such-role"}))
		require.Contains(t, result, "Undefined role used in action step")
		require.Contains(t, result, "role required: no-such-role")
	})

	t.Run("a step that sends an undefined email is refused, and the defined emails are listed", func(t *testing.T) {
		result := validate(svcbValidationTemplate(modelStep.SendEmail{Email: "no-such-email"}))
		require.Contains(t, result, "Undefined email used in action step")
		require.Contains(t, result, "email required: no-such-email")
		require.Contains(t, result, "emails defined: svcb-email")
	})

	t.Run("a step that omits a value its email needs is refused", func(t *testing.T) {
		result := validate(svcbValidationTemplate(modelStep.SendEmail{Email: "svcb-email"}))
		require.Contains(t, result, "Email requires a value that this step does not provide")
		require.Contains(t, result, "value required: recipient")
	})

	t.Run("a step that supplies every value its email needs passes", func(t *testing.T) {
		values := map[string]*texttemplate.Template{"recipient": texttemplate.Must(texttemplate.New("recipient").Parse("someone@example.com"))}
		require.Empty(t, validate(svcbValidationTemplate(modelStep.SendEmail{Email: "svcb-email", Values: values})))
	})

	t.Run("the two built-in emails need no definition", func(t *testing.T) {
		require.Empty(t, validate(svcbValidationTemplate(modelStep.SendEmail{Email: "welcome"}, modelStep.SendEmail{Email: "password-reset"})))
	})

	t.Run("a send-email step that names no email is not checked", func(t *testing.T) {
		require.Empty(t, validate(svcbValidationTemplate(modelStep.SendEmail{})))
	})

	t.Run("a form field that the schema does not declare is refused", func(t *testing.T) {
		step := modelStep.EditModelObject{Form: form.Element{Type: "layout-vertical", Children: []form.Element{{Type: "text", Path: "noSuchField"}}}}

		result := validate(svcbValidationTemplate(step))
		require.Contains(t, result, "Form references a field that is not in the schema")
		require.Contains(t, result, "step: edit")
	})

	t.Run("a form field in the base schema passes", func(t *testing.T) {
		step := modelStep.EditModelObject{Form: form.Element{Type: "layout-vertical", Children: []form.Element{{Type: "text", Path: "label"}}}}
		require.Empty(t, validate(svcbValidationTemplate(step)))
	})

	t.Run("every problem in one Template is reported", func(t *testing.T) {
		template := svcbValidationTemplate(modelStep.SetState{State: "no-such-state"}, modelStep.SendEmail{Email: "no-such-email"})
		template.Category = ""

		service := &Template{
			templatePrep: set.Map[model.Template]{template.TemplateID: template},
			emailService: &emailService,
		}

		require.Len(t, service.validateTemplates(), 3)
	})

	t.Run("an empty prep area has nothing to report", func(t *testing.T) {
		service := &Template{}
		require.Empty(t, service.validateTemplates())
	})
}

// TestValidateTemplates_SchemaRules pins the two rules that read a Template's own schema
func TestValidateTemplates_SchemaRules(t *testing.T) {

	// load adds one definition through Add, as the loader does, and validates it
	load := func(t *testing.T, definition string) string {
		t.Helper()
		emailService := testServerEmail()
		service := &Template{
			templatePrep: make(set.Map[model.Template]),
			funcMap:      emissarytemplates.FuncMap(nullIconProvider{}),
			emailService: &emailService,
		}
		require.NoError(t, service.Add("tpl-schema", fstest.MapFS{}, []byte(definition)))
		return svcbErrorText(service.validateTemplates())
	}

	t.Run("a property with no accessor on the model object is refused", func(t *testing.T) {
		definition := `{
			category: Test
			model: Stream
			templateRole: article
			states: {default: {}}
			schema: {type: "object", properties: {noSuchProperty: {type: "string"}}}
		}`

		result := load(t, definition)
		require.Contains(t, result, "Template schema declares a property that the model object does not support")
		require.Contains(t, result, "property: noSuchProperty")
	})

	t.Run("a format name that is not registered is refused", func(t *testing.T) {
		definition := `{
			category: Test
			model: Stream
			templateRole: article
			states: {default: {}}
			schema: {type: "object", properties: {data: {type: "object", properties: {title: {type: "string", format: "no-such-format"}}}}}
		}`

		require.Contains(t, load(t, definition), "Template schema uses an unrecognized format name")
	})

	t.Run("a data property with a registered format passes", func(t *testing.T) {
		definition := `{
			category: Test
			model: Stream
			templateRole: article
			states: {default: {}}
			schema: {type: "object", properties: {data: {type: "object", properties: {title: {type: "string", format: "text"}}}}}
		}`

		require.Empty(t, load(t, definition))
	})
}

/******************************************
 * Include Paths
 ******************************************/

// TestIncludePath pins the chain of includes found from one action back to a target
func TestIncludePath(t *testing.T) {

	template := newIncludeTemplate(map[string][]string{
		"a":       {"b"},
		"b":       {"c"},
		"c":       {"a"},
		"self":    {"self"},
		"leaf":    {},
		"dangle":  {"no-such-action"},
		"fork":    {"leaf", "a"},
		"island1": {"island2"},
		"island2": {"island1"},
		"visitor": {"island1"},
	})

	// check compares the path found from one action to a target
	check := func(name string, actionID string, targetID string, expected []string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, expected, includePath(&template, actionID, targetID, map[string]bool{}))
		})
	}

	check("an action that includes itself", "self", "self", []string{"self"})
	check("a cycle of three", "a", "a", []string{"b", "c", "a"})
	check("a path to another action", "a", "c", []string{"b", "c"})
	check("an action that includes nothing", "leaf", "leaf", nil)
	check("an include of an unknown action leads nowhere", "dangle", "dangle", nil)
	check("an unknown action leads nowhere", "no-such-action", "a", nil)
	check("the first include that leads nowhere is passed over", "fork", "c", []string{"a", "b", "c"})
	check("a cycle that does not pass through the target ends", "visitor", "visitor", nil)
	check("an empty action name leads nowhere", "", "", nil)

	t.Run("an action already visited is not walked again", func(t *testing.T) {
		require.Nil(t, includePath(&template, "a", "a", map[string]bool{"a": true}))
	})
}

/******************************************
 * Inheritance
 ******************************************/

// TestTemplate_CalculateInheritance pins how a Template takes on its parents, and what a missing parent costs
func TestTemplate_CalculateInheritance(t *testing.T) {

	// newTemplate returns a Template that extends the named parents, with one action of its own
	newTemplate := func(templateID string, extends ...string) model.Template {
		result := model.NewTemplate(templateID, nil)
		result.Extends = extends
		result.Actions[templateID+"-action"] = model.NewAction()
		return result
	}

	// newService returns a Template service whose prep area contains the provided Templates
	newService := func(templates ...model.Template) *Template {
		service := &Template{templatePrep: make(set.Map[model.Template])}
		for _, template := range templates {
			service.templatePrep[template.TemplateID] = template
		}
		return service
	}

	// actionIDs returns the sorted action names of a Template in the prep area
	actionIDs := func(service *Template, templateID string) []string {
		result := make([]string, 0)
		for actionID := range service.templatePrep[templateID].Actions {
			result = append(result, actionID)
		}
		slices.Sort(result)
		return result
	}

	t.Run("a Template with no parents is returned as it is, and is not written back", func(t *testing.T) {
		service := newService()
		orphan := newTemplate("alone")

		result, err := service.calculateInheritance(orphan)
		require.NoError(t, err)
		require.Equal(t, "alone", result.TemplateID)
		require.Empty(t, service.templatePrep)
	})

	t.Run("a child takes on the actions of its parent and grandparent", func(t *testing.T) {
		service := newService(newTemplate("grandparent"), newTemplate("parent", "grandparent"), newTemplate("child", "parent"))

		require.NoError(t, service.calculateAllInheritance())
		require.Equal(t, []string{"child-action", "grandparent-action", "parent-action"}, actionIDs(service, "child"))
		require.Equal(t, []string{"grandparent-action", "parent-action"}, actionIDs(service, "parent"))
		require.Equal(t, []string{"grandparent-action"}, actionIDs(service, "grandparent"))
	})

	t.Run("a child takes on the actions of each of its parents", func(t *testing.T) {
		service := newService(newTemplate("left"), newTemplate("right"), newTemplate("child", "left", "right"))

		require.NoError(t, service.calculateAllInheritance())
		require.Equal(t, []string{"child-action", "left-action", "right-action"}, actionIDs(service, "child"))
	})

	t.Run("a missing parent is an internal error that names both Templates", func(t *testing.T) {
		service := newService(newTemplate("child", "no-such-parent"))

		result, err := service.calculateInheritance(service.templatePrep["child"])
		require.True(t, derp.IsInternalServerError(err), "%v", err)
		require.Empty(t, result.TemplateID)

		text := svcbErrorText([]error{err})
		require.Contains(t, text, "templateId: child")
		require.Contains(t, text, "parentId: no-such-parent")
	})

	t.Run("a missing grandparent fails the child as well", func(t *testing.T) {
		service := newService(newTemplate("parent", "no-such-grandparent"), newTemplate("child", "parent"))

		_, err := service.calculateInheritance(service.templatePrep["child"])
		require.Error(t, err)
		require.Contains(t, svcbErrorText([]error{err}), "parentId: no-such-grandparent")

		require.Error(t, service.calculateAllInheritance())
	})

	t.Run("an empty prep area has nothing to calculate", func(t *testing.T) {
		require.NoError(t, (&Template{}).calculateAllInheritance())
	})
}

// TestTemplate_CalculateInheritance_Cycle pins that a Template that extends itself never finishes loading
func TestTemplate_CalculateInheritance_Cycle(t *testing.T) {

	t.Skip("BUG: Template.calculateInheritance has no visited set, so a Template that extends itself, or two that extend each other, recurse until the stack overflows (template.go:883)")

	looped := model.NewTemplate("looped", nil)
	looped.Extends = []string{"looped"}

	service := &Template{templatePrep: set.Map[model.Template]{"looped": looped}}
	require.Error(t, service.calculateAllInheritance())
}

// TestTemplate_CalculateAccessLists pins that every action in the prep area is given its access list
func TestTemplate_CalculateAccessLists(t *testing.T) {

	template := svcbValidationTemplate(modelStep.SetState{State: "default"})
	action := template.Actions["seed"]
	action.Roles = []string{"editor"}
	template.Actions["seed"] = action

	service := &Template{templatePrep: set.Map[model.Template]{template.TemplateID: template}}
	require.Empty(t, service.templatePrep[template.TemplateID].Actions["seed"].AccessList)

	service.calculateAccessLists()

	accessList := service.templatePrep[template.TemplateID].Actions["seed"].AccessList
	require.NotEmpty(t, accessList)
	require.Contains(t, accessList, "default")

	// An empty prep area is left alone
	empty := &Template{}
	empty.calculateAccessLists()
	require.Empty(t, empty.templatePrep)
}

/******************************************
 * Common Data Methods
 ******************************************/

// TestTemplate_Names pins that the live Templates are named in sorted order, and the prep area is not read
func TestTemplate_Names(t *testing.T) {

	service := svcbLibrary(model.NewTemplate("zebra", nil), model.NewTemplate("apple", nil), model.NewTemplate("Mango", nil))
	service.templatePrep = set.Map[model.Template]{"prepared": model.NewTemplate("prepared", nil)}

	require.Equal(t, []string{"Mango", "apple", "zebra"}, service.Names())
	require.Empty(t, (&Template{}).Names())
	require.NotNil(t, (&Template{}).Names())
}

// TestTemplate_Load pins that a Template is read from the live library alone
func TestTemplate_Load(t *testing.T) {

	service := svcbLibrary(svcbListed("article", "Article", "article", 0))
	service.templatePrep = set.Map[model.Template]{"prepared": model.NewTemplate("prepared", nil)}

	loaded, err := service.Load("article")
	require.NoError(t, err)
	require.Equal(t, "Article", loaded.Label)

	// checkMissing confirms that an ID is not found, and that an empty Template of that ID comes back with the error
	checkMissing := func(name string, templateID string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			missing, err := service.Load(templateID)
			require.True(t, derp.IsNotFound(err), "%v", err)
			require.Equal(t, templateID, missing.TemplateID)
			require.Empty(t, missing.Label)
		})
	}

	checkMissing("an unknown ID", "no-such-template")
	checkMissing("an empty ID", "")
	checkMissing("an ID in another case", "Article")
	checkMissing("an ID with a trailing space", "article ")
	checkMissing("a Template that is only in the prep area", "prepared")

	t.Run("a service with no library finds nothing", func(t *testing.T) {
		_, err := (&Template{}).Load("article")
		require.True(t, derp.IsNotFound(err))
	})
}

// TestTemplate_Load_Concurrent pins that the live library can be read while a load publishes into it
func TestTemplate_Load_Concurrent(t *testing.T) {

	services := svcbNewTemplateServices(t, svcbGoodFolder())

	var waitGroup sync.WaitGroup

	for range 4 {
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			for range 25 {
				_, _ = services.templates.Load("tpl-basic")
				_ = services.templates.Names()
				_ = services.templates.List(nil)
			}
		}()
	}

	for range 5 {
		services.templates.reloadLock.Lock()
		services.templates.loadTemplates(false)
		services.templates.reloadLock.Unlock()
	}

	waitGroup.Wait()
	require.Equal(t, []string{"tpl-basic"}, services.templates.Names())
}

// TestTemplate_OutboxTemplateID pins which Template an outbox uses for a new object of each type
func TestTemplate_OutboxTemplateID(t *testing.T) {

	outbox := model.NewTemplate("user-outbox", nil)
	outbox.OutboxMap = map[string]string{"Article": "stream-article", "Empty": ""}

	service := svcbLibrary(outbox, model.NewTemplate("plain-outbox", nil))

	// check compares the Template chosen for one outbox and object type
	check := func(name string, outboxTemplateID string, objectType string, expected string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, expected, service.OutboxTemplateID(outboxTemplateID, objectType))
		})
	}

	check("a mapped type uses its Template", "user-outbox", "Article", "stream-article")
	check("an unmapped type is a short post", "user-outbox", "Note", DefaultOutboxTemplateID)
	check("a type mapped to nothing is a short post", "user-outbox", "Empty", DefaultOutboxTemplateID)
	check("an empty type is a short post", "user-outbox", "", DefaultOutboxTemplateID)
	check("types are matched by case", "user-outbox", "article", DefaultOutboxTemplateID)
	check("an outbox with no map is a short post", "plain-outbox", "Article", DefaultOutboxTemplateID)
	check("an outbox Template that is not loaded is a short post", "no-such-outbox", "Article", DefaultOutboxTemplateID)
	check("an empty outbox Template is a short post", "", "Article", DefaultOutboxTemplateID)

	require.Equal(t, "outbox-message", DefaultOutboxTemplateID)
}

// TestTemplate_List pins the filter, the order, and the fields of the listed Templates
func TestTemplate_List(t *testing.T) {

	service := svcbLibrary(
		svcbListed("zebra", "Zebra", "article", 0, "folder"),
		svcbListed("apple", "Apple", "article", 0, "folder", "top"),
		svcbListed("first", "Last Label", "folder", -5, "top"),
		svcbListed("admin-users", "Users", "admin", 10, "admin"),
	)

	t.Run("no filter lists every Template, by sort and then by label", func(t *testing.T) {
		require.Equal(t, []string{"first", "apple", "zebra", "admin-users"}, svcbLookupValues(service.List(nil)))
	})

	t.Run("each entry includes the Template's label, description, icon, and category", func(t *testing.T) {
		codes := service.List(func(template *model.Template) bool { return template.TemplateID == "apple" })
		require.Equal(t, sliceof.Object[form.LookupCode]{{
			Value:       "apple",
			Label:       "Apple",
			Description: "Apple description",
			Icon:        "Apple-icon",
			Group:       "Category of Apple",
		}}, codes)
	})

	t.Run("a filter that refuses everything lists nothing", func(t *testing.T) {
		codes := service.List(func(*model.Template) bool { return false })
		require.NotNil(t, codes)
		require.Empty(t, codes)
	})

	t.Run("a service with no library lists nothing", func(t *testing.T) {
		require.Empty(t, (&Template{}).List(nil))
	})

	t.Run("a filter that changes its argument does not change the library", func(t *testing.T) {
		service.List(func(template *model.Template) bool {
			template.Label = "Changed"
			return true
		})

		loaded, err := service.Load("apple")
		require.NoError(t, err)
		require.Equal(t, "Apple", loaded.Label)
	})

	t.Run("ListByTemplateRole", func(t *testing.T) {
		require.Equal(t, []string{"apple", "zebra"}, svcbLookupValues(service.ListByTemplateRole("article")))
		require.Equal(t, []string{"admin-users"}, svcbLookupValues(service.ListByTemplateRole("admin")))
		require.Empty(t, service.ListByTemplateRole("no-such-role"))
		require.Empty(t, service.ListByTemplateRole(""))
		require.Empty(t, service.ListByTemplateRole("Article"), "roles are matched by case")
	})

	t.Run("ListByContainer", func(t *testing.T) {
		require.Equal(t, []string{"first", "apple"}, svcbLookupValues(service.ListByContainer("top")))
		require.Equal(t, []string{"apple", "zebra"}, svcbLookupValues(service.ListByContainer("folder")))
		require.Empty(t, service.ListByContainer("no-such-container"))
		require.Empty(t, service.ListByContainer(""))
	})

	t.Run("ListByContainerLimited", func(t *testing.T) {
		require.Equal(t, []string{"first", "apple"}, svcbLookupValues(service.ListByContainerLimited("top", nil)), "no limit allows every role")
		require.Equal(t, []string{"first", "apple"}, svcbLookupValues(service.ListByContainerLimited("top", sliceof.String{})))
		require.Equal(t, []string{"apple"}, svcbLookupValues(service.ListByContainerLimited("top", sliceof.String{"article"})))
		require.Equal(t, []string{"first", "apple"}, svcbLookupValues(service.ListByContainerLimited("top", sliceof.String{"article", "folder"})))
		require.Empty(t, service.ListByContainerLimited("top", sliceof.String{"admin"}))
		require.Empty(t, service.ListByContainerLimited("no-such-container", sliceof.String{"article"}))
		require.Empty(t, service.ListByContainerLimited("top", sliceof.String{""}), "an empty role in the limit matches no Template here")
	})
}

/******************************************
 * Admin Templates
 ******************************************/

// TestTemplate_LoadAdmin pins the prefix an admin Template is stored under, and the two rules it must pass
func TestTemplate_LoadAdmin(t *testing.T) {

	service := svcbLibrary(
		svcbListed("admin-users", "Users", "admin", 0, "admin"),
		svcbListed("admin-wrong-role", "Wrong Role", "article", 0, "admin"),
		svcbListed("admin-wrong-container", "Wrong Container", "admin", 0, "top"),
		svcbListed("admin-two-containers", "Two Containers", "admin", 0, "admin", "top"),
		svcbListed("admin-no-container", "No Container", "admin", 0),
		svcbListed("users", "Not Admin", "admin", 0, "admin"),
		svcbListed("admin-", "Empty Name", "admin", 0, "admin"),
	)

	t.Run("an admin Template is loaded by its name without the prefix", func(t *testing.T) {
		loaded, err := service.LoadAdmin("users")
		require.NoError(t, err)
		require.Equal(t, "admin-users", loaded.TemplateID)
		require.Equal(t, "Users", loaded.Label)
	})

	t.Run("an empty name loads the Template named by the prefix alone", func(t *testing.T) {
		loaded, err := service.LoadAdmin("")
		require.NoError(t, err)
		require.Equal(t, "admin-", loaded.TemplateID)
	})

	t.Run("a name that already has the prefix is given it again", func(t *testing.T) {
		missing, err := service.LoadAdmin("admin-users")
		require.True(t, derp.IsNotFound(err), "%v", err)
		require.Equal(t, "admin-admin-users", missing.TemplateID)
	})

	t.Run("an unknown name is not found", func(t *testing.T) {
		_, err := service.LoadAdmin("no-such-template")
		require.True(t, derp.IsNotFound(err), "%v", err)
	})

	// checkRefused confirms that a Template is refused as an internal error, and still returned with it
	checkRefused := func(name string, templateName string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			refused, err := service.LoadAdmin(templateName)
			require.True(t, derp.IsInternalServerError(err), "%v", err)
			require.Equal(t, "admin-"+templateName, refused.TemplateID)
		})
	}

	checkRefused("a Template with another role is refused", "wrong-role")
	checkRefused("a Template in another container is refused", "wrong-container")
	checkRefused("a Template in a second container is refused", "two-containers")
	checkRefused("a Template in no container is refused", "no-container")
}

/******************************************
 * Fuzz Tests
 ******************************************/

// FuzzTemplate_Add checks that any definition is either stored whole or refused, and never panics
func FuzzTemplate_Add(f *testing.F) {

	f.Add("tpl-basic", svcbTemplateDefinition, `<p>{{.}}</p>`)
	f.Add("", ``, ``)
	f.Add("tpl", `{category: [`, `{{.unclosed`)
	f.Add("tpl", `{templateId: "other", extends: ["a", "b"], actions: {view: {steps: [{do: "view-html"}]}}}`, ``)
	f.Add("tpl", `{actions: {view: {steps: [{do: "no-such-step"}]}}}`, `{{template "missing"}}`)
	f.Add("tpl", `{socialSchema: {type: "string"}}`, "\xff\xfe")
	f.Add("tpl", `{schema: {type: "object", properties: {x: {type: "no-such-type"}}}}`, ``)
	f.Add("tpl", `{bundles: {css: {"content-type": "text/css"}}}`, ``)
	f.Add("tpl", `null`, ``)
	f.Add("tpl", `[]`, ``)

	funcMap := emissarytemplates.FuncMap(nullIconProvider{})

	f.Fuzz(func(t *testing.T, templateID string, definition string, html string) {

		captureReports(t)

		service := &Template{
			templatePrep: make(set.Map[model.Template]),
			funcMap:      funcMap,
		}

		err := service.Add(templateID, fstest.MapFS{"page.html": svcbFile(html)}, []byte(definition))

		if err != nil {
			require.Empty(t, service.templatePrep)
			return
		}

		require.Len(t, service.templatePrep, 1)

		for storedID, stored := range service.templatePrep {
			require.Equal(t, storedID, stored.TemplateID)
			require.Equal(t, templateID, service.templateFolders[storedID])
		}

		// Whatever Add accepts, the validation pass must be able to read
		emailService := testServerEmail()
		service.emailService = &emailService
		_ = service.validateTemplates()
	})
}

// FuzzTemplate_LoadAdmin checks that any name is looked up under the admin prefix, without a panic
func FuzzTemplate_LoadAdmin(f *testing.F) {

	f.Add("users")
	f.Add("")
	f.Add("admin-users")
	f.Add("../users")
	f.Add("\xff\xfe")

	service := svcbLibrary(svcbListed("admin-users", "Users", "admin", 0, "admin"))

	f.Fuzz(func(t *testing.T, templateName string) {

		loaded, err := service.LoadAdmin(templateName)
		require.Equal(t, "admin-"+templateName, loaded.TemplateID)

		if templateName == "users" {
			require.NoError(t, err)
			return
		}

		require.True(t, derp.IsNotFound(err), "%v", err)
	})
}

// FuzzTemplate_OutboxTemplateID checks that every outbox and type resolves to some Template
func FuzzTemplate_OutboxTemplateID(f *testing.F) {

	f.Add("user-outbox", "Article")
	f.Add("user-outbox", "")
	f.Add("", "")
	f.Add("\xff", "\xfe")

	outbox := model.NewTemplate("user-outbox", nil)
	outbox.OutboxMap = map[string]string{"Article": "stream-article"}
	service := svcbLibrary(outbox)

	f.Fuzz(func(t *testing.T, outboxTemplateID string, objectType string) {

		result := service.OutboxTemplateID(outboxTemplateID, objectType)

		if (outboxTemplateID == "user-outbox") && (objectType == "Article") {
			require.Equal(t, "stream-article", result)
			return
		}

		require.Equal(t, DefaultOutboxTemplateID, result)
	})
}

// FuzzIncludePath checks that a walk over any small graph of includes ends, and that a path found ends at its target
func FuzzIncludePath(f *testing.F) {

	f.Add("a>b,b>c,c>a", "a", "a")
	f.Add("a>a", "a", "a")
	f.Add("a>b,b>a,c>a", "c", "c")
	f.Add("", "", "")
	f.Add("a>,>a,>", "a", "")
	f.Add("a>b,a>c,a>d,b>c,c>d,d>b", "a", "d")

	f.Fuzz(func(t *testing.T, edges string, actionID string, targetID string) {

		if len(edges) > 256 {
			return
		}

		// Build the graph from "from>to" pairs
		includes := make(map[string][]string)

		for _, edge := range strings.Split(edges, ",") {
			from, to, found := strings.Cut(edge, ">")
			if !found {
				continue
			}
			includes[from] = append(includes[from], to)
		}

		template := newIncludeTemplate(includes)
		path := includePath(&template, actionID, targetID, map[string]bool{})

		if len(path) == 0 {
			return
		}

		require.Equal(t, targetID, path[len(path)-1])
		require.LessOrEqual(t, len(path), len(template.Actions)+1)
		_ = includeCycles(&template)
	})
}

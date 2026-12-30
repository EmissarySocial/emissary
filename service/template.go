package service

import (
	"html/template"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/EmissarySocial/emissary/model"
	modelStep "github.com/EmissarySocial/emissary/model/step"
	"github.com/EmissarySocial/emissary/tools/set"
	"github.com/benpate/derp"
	"github.com/benpate/form"
	"github.com/benpate/rosetta/channel"
	"github.com/benpate/rosetta/mapof"
	rosettamaps "github.com/benpate/rosetta/maps"
	"github.com/benpate/rosetta/ranges"
	"github.com/benpate/rosetta/schema"
	"github.com/benpate/rosetta/slice"
	"github.com/benpate/rosetta/sliceof"
	"github.com/hjson/hjson-go/v4"
	"github.com/rs/zerolog/log"
)

// Template service manages all of the templates in the system, and merges them with data to form fully populated HTML pages.
type Template struct {
	templates           set.Map[model.Template]      // map of all templates available within this domain
	templatePrep        set.Map[model.Template]      // temporary map of templates that are being prepared
	templateFolders     map[string]string            // folder each prepared template was loaded from, keyed by templateId
	locations           sliceof.Object[mapof.String] // Configuration for template directory
	filesystemService   Filesystem                   // Filesystem service
	registrationService *Registration                // Registration Service
	emailService        *ServerEmail                 // Email Service
	themeService        *Theme                       // Theme Service
	widgetService       *Widget                      // Widget Service
	funcMap             template.FuncMap             // Map of functions to use in golang templates
	templateLock        sync.RWMutex                 // Guards the live "templates" map: readers take RLock, a finished load takes Lock to publish
	reloadLock          sync.Mutex                   // Lets one whole load run at a time, since a file change and a config reload can both start one
	refresh             chan channel.Done            // Closed to stop the current filesystem watcher
	hotReload           bool                         // When TRUE, watch the template locations and reload on every change
}

// NewTemplate returns a fully initialized Template service.
func NewTemplate(filesystemService Filesystem, registrationService *Registration, emailService *ServerEmail, themeService *Theme, widgetService *Widget, funcMap template.FuncMap, locations []mapof.String) *Template {

	service := &Template{
		templates:           make(set.Map[model.Template]),
		templatePrep:        make(set.Map[model.Template]),
		templateFolders:     make(map[string]string),
		locations:           make(sliceof.Object[mapof.String], 0),
		filesystemService:   filesystemService,
		registrationService: registrationService,
		emailService:        emailService,
		themeService:        themeService,
		widgetService:       widgetService,
		funcMap:             funcMap,
		refresh:             make(chan channel.Done),
	}

	// Hot reload stays off until the factory refreshes with the server configuration
	service.Refresh(locations, false)

	return service
}

/******************************************
 * Lifecycle Methods
 ******************************************/

// Refresh updates this service with the latest configuration values.  When hotReload is
// TRUE, it also watches the template locations and reloads on every change.
func (service *Template) Refresh(locations sliceof.Object[mapof.String], hotReload bool) {

	// RULE: If no locations are configured, then don't try to load
	if len(locations) == 0 {
		return
	}

	// RULE: If nothing has changed since the last time we refreshed, then we're done.
	// The flag counts as a change, or toggling it would wait for a new location.
	locationsChanged := !slicesAreEqual(locations, service.locations)

	if !locationsChanged && (hotReload == service.hotReload) {
		return
	}

	// RULE: Stop the old watcher only now that something has really changed.  Stopping it
	// before the checks above let every no-op reload kill it, with nothing to restart it (BUG-180)
	close(service.refresh)
	done := make(chan channel.Done)
	service.refresh = done

	// RULE: The old watcher may still be partway through a load of its own, so wait for it.
	// Everything a load reads, including the locations, changes only under this lock (BUG-180)
	service.reloadLock.Lock()
	defer service.reloadLock.Unlock()

	// Add configuration to the service
	service.locations = locations
	service.hotReload = hotReload

	// Load all templates from the filesystem.  While no Templates are live, any load error
	// exits the process, because there is nothing to serve.  Once they are live, errors are
	// reported and the live Templates keep serving.  Toggling hotReload alone needs no load.
	if locationsChanged {
		haltOnError := len(service.templates) == 0
		service.loadTemplates(haltOnError)
	}

	// RULE: Watch the template locations only when hot reload is on (development machines)
	if hotReload {
		go service.watch(locations, done)
	}
}

/******************************************
 * Real-Time Updates
 ******************************************/

// watch must be run as a goroutine.  It watches every location for changes and reloads
// all templates on each one, until "done" is closed.
func (service *Template) watch(locations sliceof.Object[mapof.String], done chan channel.Done) {

	// RULE: never close this channel.  A filesystem watcher may be sending on it at the moment we
	// stop, and a send on a closed channel panics (BUG-180).  The watchers give up on "done" instead.
	changes := make(chan bool)

	// Start new watchers.  Locations and "done" arrive as arguments, not fields,
	// because Refresh replaces both fields while this runs.
	for _, folder := range locations {
		if err := service.filesystemService.Watch(folder, changes, done); err != nil {
			derp.Report(derp.Wrap(err, "service.template.Watch", "Watching filesystem", folderLabel(folder)))
		}
	}

	// All Watchers Started.  Now Listen for Changes
	for {
		select {

		case <-changes:
			// Reload without halting, because the live Templates are still serving.  reloadLock
			// keeps this load from overlapping one that Refresh starts (BUG-180)
			service.reloadLock.Lock()
			service.loadTemplates(false)
			service.reloadLock.Unlock()

		case <-done:
			return
		}
	}
}

// loadTemplates reads every definition in the configured locations, and publishes the
// Templates if all of them pass validation.  The caller must hold reloadLock.
func (service *Template) loadTemplates(haltOnError bool) {

	const location = "service.Template.loadTemplates"

	// Each failure is reported and skipped, or exits the process when haltOnError is set.
	// Nothing returns an error, because nothing abandons the load partway (BUG-180)

	service.templatePrep = make(set.Map[model.Template])
	service.templateFolders = make(map[string]string)

	// For each configured file location...
	for _, fileLocation := range service.locations {

		// Get a valid filesystem adapter
		filesystem, err := service.filesystemService.GetFS(fileLocation)

		if err != nil {
			maybeHalt(derp.Wrap(err, location, "Getting filesystem adapter", folderLabel(fileLocation)), haltOnError)
			continue
		}

		directories, err := fs.ReadDir(filesystem, ".")

		if err != nil {
			maybeHalt(derp.Wrap(err, location, "Reading directory", folderLabel(fileLocation)), haltOnError)
			continue
		}

		for _, directory := range directories {

			if !directory.IsDir() {
				continue
			}

			directoryName := directory.Name()

			// Skip "hidden" directories
			if strings.HasPrefix(directoryName, ".") {
				continue
			}

			subdirectory, err := fs.Sub(filesystem, directoryName)

			if err != nil {
				maybeHalt(derp.Wrap(err, location, "Getting filesystem adapter for sub-directory", folderLabel(fileLocation)), haltOnError)
				continue
			}

			definitionType, file := findDefinition(subdirectory) // nolint:scopeguard (readability)

			switch definitionType {

			case DefinitionEmail:
				if err := service.emailService.Add(subdirectory, file); err != nil {
					maybeHalt(derp.Wrap(err, location, "Adding email", directoryName), haltOnError)
				}

			case DefinitionTheme:
				if err := service.themeService.Add(directoryName, subdirectory, file); err != nil {
					maybeHalt(derp.Wrap(err, location, "Adding theme"), haltOnError)
				}

			case DefinitionTemplate:
				if err := service.Add(directoryName, subdirectory, file); err != nil {
					maybeHalt(derp.Wrap(err, location, "Adding template"), haltOnError)
				}

			case DefinitionRegistration:
				if err := service.registrationService.Add(directoryName, subdirectory, file); err != nil {
					maybeHalt(derp.Wrap(err, location, "Adding registration"), haltOnError)
				}

			case DefinitionWidget:
				if err := service.widgetService.Add(directoryName, subdirectory, file); err != nil {
					maybeHalt(derp.Wrap(err, location, "Adding widget"), haltOnError)
				}

			default:
				log.Debug().Str("folder", folderLabel(fileLocation)).Str("directory", directoryName).Msg("No definition file found. Skipping directory.")
			}
		}
	}

	// Calculate inheritance for Templates
	inheritanceErr := service.calculateAllInheritance()

	if inheritanceErr != nil {
		maybeHalt(derp.Wrap(inheritanceErr, location, "Calculating Template inheritance"), haltOnError)
	}

	// Report outboxes without the Profile tabs.  This never halts, unlike validateTemplates
	for _, err := range service.missingProfileTabs() {
		derp.Report(err)
	}

	// Calculate inheritance for Themes, then publish them.  Themes do not wait for
	// Template validation below, because a Template failure has never held them back
	service.themeService.Publish()

	// RULE: A Template that could not inherit its parent is half-built, so none are published,
	// as a failed validation does below, and the Templates already live keep serving (BUG-180)
	if inheritanceErr != nil {
		return
	}

	// Validate required fields for all Templates.  Any failure publishes none of them,
	// so the Templates already live keep serving (BUG-180)
	if errs := service.validateTemplates(); len(errs) > 0 {

		errorLength := strconv.Itoa(len(errs))

		log.Error().Msg(errorLength + " errors validating templates.")
		for _, error := range errs {
			maybeHalt(error, haltOnError)
		}
		log.Error().Msg("Finished reporting " + errorLength + " template errors.  Some templates may not function properly.")

		return
	}

	// Calculate access lists for all Templates
	service.calculateAccessLists()

	// Assign the prep area to live
	service.templateLock.Lock()
	defer service.templateLock.Unlock()

	maps.Copy(service.templates, service.templatePrep)

	// Clear out the existing prep area
	service.templatePrep = make(set.Map[model.Template])
	service.templateFolders = make(map[string]string)
	log.Debug().Msg("Template Service: Added/Updated " + strconv.Itoa(len(service.templates)) + " templates")
}

// maybeHalt reports an error, and exits the process if the caller asked it to be fatal
func maybeHalt(err error, halt bool) {
	derp.Report(err)

	if halt {
		os.Exit(1)
	}
}

// Add parses a template definition and registers it under the provided templateID
func (service *Template) Add(templateID string, filesystem fs.FS, definition []byte) error {

	const location = "service.Template.Add"

	log.Debug().Msg("Template Service: adding " + templateID)

	result := model.NewTemplate(templateID, service.funcMap)

	// Unmarshal the file into the schema.
	if err := hjson.Unmarshal(definition, &result); err != nil {
		return derp.Wrap(err, location, "Loading Schema", templateID)
	}

	// RULE: A socialSchema describes a whole document, so it must be an object
	if !result.SocialSchemaIsValid() {
		return derp.Validation("socialSchema must be an object", location, templateID)
	}

	// All template schemas (except kludged registrations) also inherit the base schema of the model object they build
	if result.TemplateRole != "registration" {
		result.Schema.Inherit(schema.New(result.BaseSchema()))
	}

	// Load all HTML templates from the filesystem
	if err := loadHTMLTemplateFromFilesystem(filesystem, result.HTMLTemplate, service.funcMap); err != nil {
		return derp.Wrap(err, location, "Loading Template", templateID)
	}

	// Load all Bundles from the filesystem
	if err := populateBundles(result.Bundles, filesystem); err != nil {
		return derp.Wrap(err, location, "Loading Bundles", templateID)
	}

	// Keep a pointer to the filesystem resources (if present)
	if resources, err := fs.Sub(filesystem, "resources"); err == nil {
		result.Resources = resources
	}

	// Handle post-processing steps for the Template
	result.AfterUnmarshal()

	// RULE: A second definition of one templateId replaces the first, so report it but never refuse it
	if service.templateFolders == nil {
		service.templateFolders = make(map[string]string)
	}

	if previousFolder, exists := service.templateFolders[result.TemplateID]; exists {
		derp.Report(derp.Conflict(
			location,
			"Template is defined more than once. The later definition replaces the earlier one",
			"templateId: "+result.TemplateID,
			"replaced: "+previousFolder,
			"replacedBy: "+templateID,
		))
	}

	// Add the template into the prep library
	if service.templatePrep == nil {
		service.templatePrep = make(set.Map[model.Template])
	}

	service.templateFolders[result.TemplateID] = templateID
	service.templatePrep[result.TemplateID] = result

	return nil
}

// validateTemplates checks every registered Template against the model registry, and collects the problems it finds
func (service *Template) validateTemplates() sliceof.Object[derp.Error] {

	log.Debug().Msg("Template Service: Validating templates...")

	errors := make(sliceof.Object[derp.Error], 0)

	// The canonical list of model names is derived from model.TemplateModelNames() so it
	// can never drift from the BaseSchema()/NewObject() registry that actually builds them.
	allowedModels := sliceof.String(model.TemplateModelNames())

	// displayModelNames is the same list with the empty-string entry (a valid "unset"
	// value) removed, for use in human-readable error messages.
	displayModelNames := make(sliceof.String, 0, len(allowedModels))
	for _, name := range allowedModels {
		if name != "" {
			displayModelNames = append(displayModelNames, name)
		}
	}

	// Scan all Templates in the prep area
	for templateID, template := range service.templatePrep {

		if template.Category == "" {
			errors.Append(derp.Validation(
				"Template is missing required 'category' field.",
				"template: "+templateID,
			))
		}

		if !allowedModels.Contains(template.Model) {
			errors.Append(derp.Validation(
				"Invalid 'model' used in Template definition",
				"template: "+templateID,
				"models allowed: "+strings.Join(displayModelNames, ", "),
				"model used: "+template.Model,
			))
		} else {

			// RULE: Every schema property must resolve to an accessor on the model object.
			// An orphaned property passes this load but fails the object's first save,
			// because Normalize walks every property.
			for _, path := range template.UnsupportedSchemaProperties() {
				errors.Append(derp.Validation(
					"Template schema declares a property that the model object does not support",
					"template: "+templateID,
					"model: "+template.Model,
					"property: "+path,
				))
			}
		}

		// RULE: Every format name in the schema must be registered.  String validation skips
		// an unknown format (degrading to the no-html default), so a typo would otherwise
		// ship with no validation at all.
		if err := template.Schema.ValidateFormats(); err != nil {
			errors.Append(derp.Validation(
				"Template schema uses an unrecognized format name",
				"template: "+templateID,
				err.Error(),
			))
		}

		// RULE: Templates MUST have at least one State, or else permissions won't work
		if template.States.IsEmpty() {
			errors.Append(derp.Validation(
				"Template must define at least one State. Use 'default' if no other states are required.",
				"template: "+templateID,
			))
		}

		// RULE: Every default child must be one that can be created, or every new User or Stream of this Template fails to save
		errors.Append(service.invalidDefaultChildren(&template)...)

		// RULE: Only a Stream can be sent to followers, so the flag on any other Template would silently do nothing
		errors.Append(invalidOutboxStates(&template)...)

		// RULE: No action may include itself, directly or through others, or its first request overflows the stack
		errors.Append(includeCycles(&template)...)

		// Scan all Actions in the Template
		for actionID, action := range template.Actions {

			// Scan all States in the Action
			for _, stateID := range action.States {

				// RULE: States used in action.states must be defined
				if !template.IsValidState(stateID) {
					errors.Append(derp.Validation(
						"Undefined state used in action 'state' permissions",
						"template: "+templateID,
						"action: "+actionID,
						"state required: "+stateID,
						"states defined: "+strings.Join(template.States.Keys(), ", "),
					))
				}
			}

			// Scan all Roles in the Action
			for _, roleID := range action.Roles {

				// RULE: Roles used in action.roles must be defined i have a favorite child and her name is abby
				if !template.IsValidRole(roleID) {
					errors.Append(derp.Validation(
						"Undefined role used in action 'role' permissions.",
						"template: "+templateID,
						"action: "+actionID,
						"role required: "+roleID,
						"roles defined: "+strings.Join(template.AccessRoles.Keys(), ", "),
					))
				}
			}

			// Scan all StateRoles in the Action
			for stateID, roles := range action.StateRoles {

				// RULE: States used in action.stateRoles must be defined
				if !template.IsValidState(stateID) {
					errors.Append(derp.Validation(
						"Undefined state used in action 'state/roles' permissions.",
						"template: "+templateID,
						"action: "+actionID,
						"state required: "+stateID,
						"states defined: "+strings.Join(template.States.Keys(), ", "),
					))
				}

				for _, roleID := range roles {

					// RULE: Roles used in action.stateRoles must be defined
					if !template.IsValidRole(roleID) {
						errors.Append(derp.Validation(
							"Undefined role used in action 'state/roles' permissions",
							"template: "+templateID,
							"action: "+actionID,
							"role required: "+roleID,
							"roles defined: "+strings.Join(template.AccessRoles.Keys(), ", "),
						))
					}
				}
			}

			// RULE: Actions must have at least one step
			if len(action.Steps) == 0 {
				errors.Append(derp.Validation(
					"Actions must have at least one Step.",
					"template: "+templateID,
					"action: "+actionID,
				))
			}

			// Scan all Steps in the Action
			for _, step := range action.Steps {

				// RULE: If the step requires a specific model object, then
				// verify the correct model object is defined in the Template
				if requiredModel := step.RequiredModel(); requiredModel != "" {
					if template.Model != requiredModel {
						errors.Append(derp.Validation(
							"Step can only be used in specific Templates",
							"template: "+templateID,
							"action: "+actionID,
							"step: "+step.Name(),
							"model required by step: "+requiredModel,
							"model defined in template: "+template.Model,
						))
					}
				}

				// RULE: A step restricted to specific template roles needs a Template that declares
				// one.  RequiredModel is not enough: several Templates build the same model in
				// different roles, so an admin console step would otherwise work on a public page.
				if requirer, ok := step.(modelStep.TemplateRoleRequirer); ok {
					if requiredRoles := requirer.RequiredTemplateRoles(); len(requiredRoles) > 0 {
						if !slices.Contains(requiredRoles, template.TemplateRole) {
							errors.Append(derp.Validation(
								"Step can only be used in Templates with a specific templateRole",
								"template: "+templateID,
								"action: "+actionID,
								"step: "+step.Name(),
								"templateRoles required by step: "+strings.Join(requiredRoles, ", "),
								"templateRole defined in template: "+template.TemplateRole,
							))
						}
					}
				}

				// RULE: A send-email step must name an email that exists, and supply every key in its
				// RequiredKeys.  This can only run after every location has loaded, because the
				// directory walk does not guarantee that emails load before Templates.
				if emailStep, ok := step.(modelStep.SendEmail); ok {

					if emailID := emailStep.EmailID(); emailID != "" {

						if !service.emailService.Exists(emailID) {
							errors.Append(derp.Validation(
								"Undefined email used in action step",
								"template: "+templateID,
								"action: "+actionID,
								"step: "+step.Name(),
								"email required: "+emailID,
								"emails defined: "+strings.Join(service.emailService.Names(), ", "),
							))
						} else {
							for _, key := range service.emailService.RequiredKeys(emailID) {
								if _, exists := emailStep.Values[key]; !exists {
									errors.Append(derp.Validation(
										"Email requires a value that this step does not provide",
										"template: "+templateID,
										"action: "+actionID,
										"step: "+step.Name(),
										"email: "+emailID,
										"value required: "+key,
									))
								}
							}
						}
					}
				}

				// RULE: States used in action steps must be defined
				for _, state := range step.RequiredStates() {
					if !template.IsValidState(state) {
						errors.Append(derp.Validation(
							"Undefined state used in action step",
							"template: "+templateID,
							"action: "+actionID,
							"step: "+step.Name(),
							"state required: "+state,
							"states defined: "+strings.Join(template.States.Keys(), ", "),
						))
					}
				}

				// RULE: Roles used in action steps must be defined
				for _, role := range step.RequiredRoles() {
					if !template.IsValidRole(role) {
						errors.Append(derp.Validation(
							"Undefined role used in action step",
							"template: "+templateID,
							"action: "+actionID,
							"step: "+step.Name(),
							"role required: "+role,
							"roles defined: "+strings.Join(template.AccessRoles.Keys(), ", "),
						))
					}
				}

				// RULE: Forms rendered by a step must only reference fields in the schema.
				// TableEditor is excluded because its form fields are relative to a sub-path,
				// not to the schema root.
				if formGetter, ok := step.(modelStep.FormGetter); ok {
					if _, isTable := step.(modelStep.TableEditor); !isTable {
						stepForm := form.New(template.Schema, formGetter.GetForm())
						if err := stepForm.Validate(); err != nil {
							errors.Append(derp.Validation(
								"Form references a field that is not in the schema",
								"template: "+templateID,
								"action: "+actionID,
								"step: "+step.Name(),
								derp.WithWrappedValue(err),
							))
						}
					}
				}
			}
		}
	}

	// Phew.  Hopefully everything is valid.
	return errors
}

// includeCycles returns one error for each action in a Template that reaches itself through include steps
func includeCycles(template *model.Template) []derp.Error {

	result := make([]derp.Error, 0)

	// Check the actions in name order, so the same Template always reports the same errors
	actionIDs := make([]string, 0, len(template.Actions))

	for actionID := range template.Actions {
		actionIDs = append(actionIDs, actionID)
	}

	slices.Sort(actionIDs)

	for _, actionID := range actionIDs {
		if path := includePath(template, actionID, actionID, map[string]bool{}); len(path) > 0 {
			result = append(result, derp.Validation(
				"Template action includes itself, which would never finish",
				"template: "+template.TemplateID,
				"action: "+actionID,
				"path: "+actionID+" > "+strings.Join(path, " > "),
			))
		}
	}

	return result
}

// includePath returns the chain of includes that leads from one action back to the target, or nil when none does
func includePath(template *model.Template, actionID string, targetID string, visited map[string]bool) []string {

	// Each action is walked once, so a cycle that does not pass through the target cannot loop here
	if visited[actionID] {
		return nil
	}

	visited[actionID] = true

	// An include that names an unknown action runs nothing, so it leads nowhere
	action, exists := template.Actions[actionID]

	if !exists {
		return nil
	}

	for _, includedID := range modelStep.IncludedActions(action.Steps) {

		if includedID == targetID {
			return []string{includedID}
		}

		if path := includePath(template, includedID, targetID, visited); len(path) > 0 {
			return append([]string{includedID}, path...)
		}
	}

	return nil
}

// invalidDefaultChildren returns one error for each "defaultChildren" entry in a Template that the
// Stream service could not create.  Run it after inheritance has been calculated.
func (service *Template) invalidDefaultChildren(template *model.Template) []derp.Error {

	result := make([]derp.Error, 0)

	if len(template.DefaultChildren) == 0 {
		return result
	}

	// RULE: Only an outbox's and a Stream's children are created, so anywhere else they would silently do nothing
	containerRole, isContainer := defaultChildrenRole(template)

	if !isContainer {
		return append(result, derp.Validation(
			"Only an outbox or a Stream Template can declare 'defaultChildren'",
			"template: "+template.TemplateID,
			"model: "+template.Model,
		))
	}

	for index, entry := range template.DefaultChildren {

		// RULE: Each entry must name a Template that can be placed beneath this one
		childID := entry.GetString("templateId")
		child, exists := service.templatePrep[childID]

		if !exists {
			result = append(result, derp.Validation(
				"Default child names a Template that is not defined",
				"template: "+template.TemplateID,
				"index: "+strconv.Itoa(index),
				"templateId: "+childID,
			))
			continue
		}

		if !child.CanBeContainedBy(containerRole) {
			result = append(result, derp.Validation(
				"Default child names a Template that cannot be placed beneath this one",
				"template: "+template.TemplateID,
				"index: "+strconv.Itoa(index),
				"templateId: "+childID,
				"containedBy needs: "+containerRole,
			))
			continue
		}

		// RULE: Each value must pass the child Template's schema, which is how the Stream service applies it
		stream := model.NewStream()

		if err := child.Schema.SetAll(&stream, entry); err != nil {
			result = append(result, derp.Validation(
				"Default child sets a value that its Template's schema refuses",
				"template: "+template.TemplateID,
				"index: "+strconv.Itoa(index),
				"templateId: "+childID,
				derp.WithWrappedValue(err),
			))
		}
	}

	return result
}

// invalidOutboxStates returns one error for each State that sets "outbox" in a Template that does not
// build a Stream, ordered by StateID.
func invalidOutboxStates(template *model.Template) []derp.Error {

	result := make([]derp.Error, 0)

	// A Stream Template may send any of its States to followers
	if _, isStream := template.NewObject().(*model.Stream); isStream {
		return result
	}

	// Sort the States, so that the errors read the same on every load
	stateIDs := template.States.Keys()
	slices.Sort(stateIDs)

	for _, stateID := range stateIDs {

		if !template.States[stateID].IsOutbox {
			continue
		}

		result = append(result, derp.Validation(
			"Only a Stream Template can set 'outbox' on a State",
			"template: "+template.TemplateID,
			"model: "+template.Model,
			"state: "+stateID,
		))
	}

	return result
}

// defaultChildrenRole returns the role that a Template's default children are placed beneath, and
// FALSE when nothing creates default children for that Template
func defaultChildrenRole(template *model.Template) (string, bool) {

	// An outbox's children sit in its User's outbox
	if template.TemplateRole == "user-outbox" {
		return "outbox", true
	}

	// A Stream's children sit beneath its own Template's role
	if _, isStream := template.NewObject().(*model.Stream); isStream {
		return template.TemplateRole, true
	}

	return "", false
}

// profileTabsTemplateID names the base Template that every outbox Template extends for its Profile tabs
const profileTabsTemplateID = "base-outbox"

// missingProfileTabs returns one error for each outbox Template in the prep area that lacks
// an action defined by base-outbox.  Run it after inheritance has been calculated.
func (service *Template) missingProfileTabs() []error {

	const location = "service.Template.missingProfileTabs"

	baseOutbox, exists := service.templatePrep[profileTabsTemplateID]

	if !exists {
		return nil
	}

	result := make([]error, 0)

	for templateID, template := range service.templatePrep {

		if template.TemplateRole != "user-outbox" {
			continue
		}

		// Collect every base-outbox action that this outbox does not have
		missing := make([]string, 0)

		for actionID := range baseOutbox.Actions {
			if _, exists := template.Actions[actionID]; !exists {
				missing = append(missing, actionID)
			}
		}

		if len(missing) > 0 {
			slices.Sort(missing)
			result = append(result, derp.Internal(
				location,
				"Outbox template has no Profile tabs. Add base-outbox to its extends",
				"templateId: "+templateID,
				"missing: "+strings.Join(missing, ", "),
			))
		}
	}

	return result
}

// calculateAllInheritance calls calculateInheritance for each Template in the prep area
func (service *Template) calculateAllInheritance() error {
	for _, template := range service.templatePrep {
		if _, err := service.calculateInheritance(template); err != nil {
			return derp.Wrap(err, "service.template.calculateAllInheritance", "Calculating inheritance", template.TemplateID)
		}
	}

	return nil
}

// calculateInheritance recursively calculates the inheritance for a template in the prep area
func (service *Template) calculateInheritance(template model.Template) (model.Template, error) {
	return service.calculateInheritanceFrom(template, nil)
}

// calculateInheritanceFrom calculates the inheritance for a template, where path names the
// child Templates that are already waiting on it
func (service *Template) calculateInheritanceFrom(template model.Template, path []string) (model.Template, error) {

	const location = "service.Template.calculateInheritanceFrom"

	// RULE: A Template cannot extend itself, directly or through its parents
	if slices.Contains(path, template.TemplateID) {
		return model.Template{}, derp.Internal(location, "Template inheritance loops back on itself", strings.Join(append(path, template.TemplateID), " -> "))
	}

	if len(template.Extends) == 0 {
		return template, nil
	}

	// Siblings run one after another, so sharing path's backing array between them is safe
	path = append(path, template.TemplateID)

	for _, parentID := range template.Extends {
		parent, exists := service.templatePrep[parentID]

		if !exists {
			return model.Template{}, derp.Internal(
				location,
				"Parent template is not defined",
				"templateId: "+template.TemplateID,
				"parentId: "+parentID,
			)
		}

		parent, err := service.calculateInheritanceFrom(parent, path)

		if err != nil {
			return model.Template{}, derp.Wrap(err, location, "Calculating inheritance", template.TemplateID, parentID)
		}

		template.Inherit(&parent)
	}

	service.templatePrep[template.TemplateID] = template

	return template, nil
}

// calculateAccessLists calculates the access lists for every Template in the prep area
func (service *Template) calculateAccessLists() {

	// For every template in the prep area...
	for _, template := range service.templatePrep {

		// For every action in the Template
		for actionID, action := range template.Actions {

			// Calculate the AccessLists for this Action
			action.CalcAccessList(&template)

			// Apply changes back into the Action set
			template.Actions[actionID] = action
		}

		// Apply changes back to the Template prep area
		service.templatePrep[template.TemplateID] = template
	}
}

/******************************************
 * Common Data Methods
 ******************************************/

// Names returns the ID of every registered Template, sorted
func (service *Template) Names() []string {

	service.templateLock.RLock()
	defer service.templateLock.RUnlock()

	result := rosettamaps.Keys(service.templates)
	slices.Sort(result)
	return result
}

// List returns all templates that match the provided criteria
func (service *Template) List(filter func(*model.Template) bool) sliceof.Object[form.LookupCode] {

	// Default filter is "allow all"
	if filter == nil {
		filter = func(_ *model.Template) bool { return true }
	}

	// Lock the live map until the iterator below has been read into a slice
	service.templateLock.RLock()
	defer service.templateLock.RUnlock()

	// Retrieve and filter all templates, then cast into a slice
	iterator := maps.Values(service.templates)
	iterator = ranges.FilterPointer(iterator, filter)
	templates := ranges.Slice(iterator)

	// Sort templates (by "sort", then "name")
	slices.SortFunc(templates, model.CompareTemplate)

	// Map templates into LookupCodes
	result := slice.Map(templates, func(template model.Template) form.LookupCode {
		return form.LookupCode{
			Value:       template.TemplateID,
			Label:       template.Label,
			Description: template.Description,
			Icon:        template.Icon,
			Group:       template.Category,
		}
	})

	return result
}

// Load retrieves a Template from the live, in-memory library
func (service *Template) Load(templateID string) (model.Template, error) {

	// READ Mutex to make multi-threaded access safe.
	service.templateLock.RLock()
	defer service.templateLock.RUnlock()

	// Look in the live library
	if template, ok := service.templates[templateID]; ok {
		return template, nil
	}

	return model.NewTemplate(templateID, nil), derp.NotFound("sevice.Template.Load", "Template not found", templateID)
}

// DefaultOutboxTemplateID is the Template used for new objects that an outbox Template does not map
const DefaultOutboxTemplateID = "outbox-message"

// OutboxTemplateID returns the ID of the Template that an outbox Template uses for new objects of the given ActivityPub type
func (service *Template) OutboxTemplateID(outboxTemplateID string, objectType string) string {

	// Look up the type in the outbox Template's map. A missing outbox Template maps nothing.
	if outboxTemplate, err := service.Load(outboxTemplateID); err == nil {
		if templateID := outboxTemplate.OutboxMap[objectType]; templateID != "" {
			return templateID
		}
	}

	// Everything else becomes a plain short post
	return DefaultOutboxTemplateID
}

/******************************************
 * Custom Queries
 ******************************************/

// ListByTemplateRole returns all model.Templates that match the provided "TemplateRole" value
func (service *Template) ListByTemplateRole(templateRole string) []form.LookupCode {

	filter := func(t *model.Template) bool {
		return t.TemplateRole == templateRole
	}

	return service.List(filter)
}

// ListByContainer returns all model.Templates that match the provided "containedByRole" value
func (service *Template) ListByContainer(containedByRole string) []form.LookupCode {

	filter := func(t *model.Template) bool {
		return t.ContainedBy.Contains(containedByRole)
	}

	return service.List(filter)
}

// ListByContainerLimited returns all model.Templates that match the provided "containedByRole" value
// and whose TemplateRole is in "limitRoles".  An empty "limitRoles" allows every TemplateRole.
func (service *Template) ListByContainerLimited(containedByRole string, limitRoles sliceof.String) sliceof.Object[form.LookupCode] {

	filter := func(t *model.Template) bool {

		// RULE: If the template is not contained by the specified role, then do not include it in the results
		if t.ContainedBy.NotContains(containedByRole) {
			return false
		}

		// RULE: If the role does not appear in "limitRoles", then do not include it in the results.
		if limitRoles.NotEmpty() {
			if limitRoles.NotContains(t.TemplateRole) {
				return false
			}
		}

		return true
	}

	return service.List(filter)
}

/******************************************
 * Admin Templates
 ******************************************/

// LoadAdmin retrieves an admin Template, which is stored under an "admin-" prefix
func (service *Template) LoadAdmin(templateID string) (model.Template, error) {

	const location = "service.Template.LoadAdmin"

	templateID = "admin-" + templateID

	// Try to load the template
	template, err := service.Load(templateID)

	if err != nil {
		return template, derp.Wrap(err, location, "Loading admin template", templateID)
	}

	// RULE: Admin templates must have the "admin" TemplateRole
	if template.TemplateRole != "admin" {
		return template, derp.Internal(location, "Template must have 'admin' role.", template.TemplateID, template.TemplateRole)
	}

	// RULE: Admin templates must be contained only by "admin"
	if !template.ContainedBy.Equal([]string{"admin"}) {
		return template, derp.Internal(location, "Template must be contained by 'admin'", template.TemplateID, template.ContainedBy)
	}

	// Success!
	return template, nil
}

# _embed/templates — Notes for AI Agents

Comment conventions are in the `html-templates` skill. Nearly every rule below fails silently.

## Loading and parsing

- **The minifier runs before `template.Parse` and does not know Go template syntax.** An action inside a tag's attribute region is lowercased or has its string arguments mangled (`eq $w "MEDIUM"` becomes `"medium"`), and an action inside `<select>` is deleted. Put actions outside the tag, and use backticks for strings inside attribute values.
- **A folder contains one definition.** `findDefinition` ([service/utilities.go](../../service/utilities.go)) takes the first of theme, template, widget, registration, and email and ignores the rest, so a Stream Template's email goes in a sibling folder.
- **A misspelled top-level key in `template.hjson` is ignored.** Check each key against the tags in [model/template.go](../../model/template.go) (BUG-233).
- **`TestEmbeddedTemplates_HTMLParses` parses only the directories in its `dirs` list.** Add each new directory that parses standalone. `TestEmbeddedTemplates_Validate` covers every hjson, which makes a missing directory look covered.
- **A struct builder that renders `includes-head` without embedding `build.Common` must implement `IsIndexable() bool`.** A missing field on a struct dot is a 500; on a map dot it is nil.

## Steps and schemas

- **The `if` step's second branch is `else`.** `otherwise:` parses and is dropped, so a false condition answers 200 with an empty body.
- **A journal note is `comment:` on a `save` step, written as a fixed phrase.** `message:` is not stored, and `{{.Author}}` is the Stream's `AttributedTo`, not the person saving, and renders the whole record (BUG-345).
- **Every `type: array` in `schema` or `socialSchema` needs a `maxLength`.** Rosetta bounds a list's length only through the schema.
- **A form element's `options:{...}` template renders against the edited object, not the Builder.** Write `{{.ID}}`: Builder methods do not exist there, and `.StreamID` prints as `ObjectID("...")`. Only `edit-model-object` and `add-model-object` render against a model object (`TestEmbeddedForms_NoOtherOptionTemplates`); a new model needs a case in `optionTemplateObject`.
- **An option template uses only IDs and values that cannot contain a quote.** `benpate/form` concatenates it into a single-quoted hyperscript string, so pipe a user-editable field through `urlquery`.
- **A `layout-tabs` tab with one textarea takes no `label:`.** The tab heading names it; keep the `description:`.

## Linked only by a test

Extend each test's reach rather than working around it.

- **A create seed and its schema default** (`TestLayoutControls_CreateSeedsMatchWidthDefault`). `data.width` is an ordered enum defaulting to `FULL`, and the seeds live in other files.
- **An `html-remote` loader and its `edit-attachments` action** (`TestUploadMultiple_WidgetAndStepAgree`). The `url` names the action: `/{{.ID}}/photos` on an edit form, `/{{.ParentID.Hex}}/add?action=photos` on a create form (plus `&templateId={{.TemplateID}}` for a chooser add). The `create` action must reach that action through an `include` with `method: "post"`, or staged files are dropped and pre-Save requests answer 400 (`TestIncludes_LoaderActionsRunOnPostOnly`, BUG-344).
- **A `tagPaths` entry and its schema element** (`TestTagPaths_AreStrings`). Each entry names a `schema.String`; an undeclared path falls to the `data` wildcard, stores a `[]string`, and the save clears the tags.
- **The states that send to followers** (`tests/outboxStates_test.go`).
- **A registration form's field and the key that `service.Registration.setUserData` reads** (`TestRegistration_AddToGroup_SavesWhereRegistrationReads`). A form that saves the setting under another name saves without error, and registration ignores it (BUG-006145).

## htmx and clicks

- **`hx-swap`, `hx-target`, and `hx-push-url` inherit.** A container with `hx-swap="none"`, such as a sort form, makes every boosted link inside it fetch and discard the response. Add `hx-disinherit="hx-swap hx-push-url"` to the container.
- **htmx reads `elt.name`, so a form-associated custom element without a `name` property is dropped.** Put the name on a real input inside it.
- **A lazy-list placeholder uses `hx-trigger="load"` and `class="reveal-after-delay"`, not a hyperscript `init`.** Hyperscript runs no `init` until every hyperscript script has downloaded (BUG-006084).
- **An admin list puts `intersect once` on each page's own `<tbody>`, not on an empty sentinel after it.** The next page loads as soon as the current one scrolls into view, one page ahead of the reader, so the first view requests two pages on purpose (`admin-users`, `admin-groups`, `admin-rules`).
- **A scroll sentinel uses `intersect once`, not `revealed`.** `revealed` re-checks only on a window scroll, and `main` is the scroller on `.app` pages and in Qwertylicious. `revealed` also fires at once on a `display:none` element (BUG-006056).
- **A page opens at most one `sse-connect`.** Each EventSource takes one of the browser's six HTTP/1.1 connections per host, so extra streams across tabs starve htmx and fragment loads hang.
- **`turboclick` on a container is intentional.** It clicks the element pressed, not the `.turboclick` ancestor. Keep its `.folder-handle` bail for drag handles and its left-button, no-modifier test.
- **Do not put `turboclick` on a link that leaves a page whose editor saves on `blur`.** It clicks on mousedown, before focus moves, so navigation starts before the save.
- **A search box triggers on `input delay:`, not `keyup throttle:`.** htmx 1.9 throttle sends the first keystroke and drops the rest of its window with no trailing request, so results lag the typed text. Add `hx-sync="this:replace"` so a slow earlier search cannot land last.
- **A click on an icon inside a button targets the icon.** Test with `event.target.closest(…)`, limited to the behavior's own element.
- **A button inside a form declares its `type`.** A bare `<button>` submits the form, and a `script=` that only sends `closeModal` does not stop it, so a Cancel signed visitors up (BUG-006202). Use `type="button"`, or `type="submit"` for the button that submits; `TestFormButtons_DeclareType` checks every template location.

## Hyperscript

- **An unset `:var` is `undefined`, and `is nil` compares only against `null`.** Use `exists`, `does not exist`, or `no`.
- **A behavior that declares parameters is installed with parentheses, even empty ones: `install select()`.** Without them it throws before its first line.
- **A behavior builds elements with `make` and sets properties or `textContent`, not an HTML string through `put`.** `colorpicker._hs` still interpolates, which is safe only while every colorpicker uses `Format: "color"`.
- **Navigate with `set window.location to my @data-href`, never `go to url`.** Its URL is a naked string that ends at the first space, which a valid URL may contain, and html/template filters `data-href` as a URL (`TestTemplates_NoGoToURL`).
- **A field that sets a new password installs the validator with `validator:"/.validate/password", validator-method:"query"`.** Without a method, `validator` sends the value in the URL, and a URL reaches proxy and load-balancer logs. The route answers only QUERY (`TestValidatorURLsAreRouted`).
- **Under jsdom, `on load` does not fire and `install` does not run `init`.** Run a trivial control handler first, and dispatch a custom event in place of `load`.

## Remote and user values

- **Hyperscript source holds only local values: IDs, indexes, booleans, and a `token`-format slug.** The browser decodes HTML escaping before hyperscript parses a `script` attribute or inline block, and quoting does not help: a quote ends a string, a space ends a naked string, and `${…}`, `<…/>`, `#id`, and `.class` are code (BUG-299). Pass anything else in a `data-` attribute read with `my @data-…`; `TestTemplates_OnlyLocalValuesInHyperscript` lists the allowed expressions.
- **No remote or user-edited value goes into `hx-vals`.** htmx parses it as JSON after the browser decodes the escaping. Use a `urlquery` link parameter; `TestTemplates_NoFederatedValueInHxVals` checks the federated folders.
- **A `<select>` whose options come from data uses the `select` behavior (`data-options`, `data-value`, `data-prefix`), not `{{range}}`.** The minifier deletes actions inside `<select>`.
- **Every `target="_blank"` has `rel="noopener noreferrer"`, appended to any existing `rel`.** `rel="me"` in `user-outbox/sidebar.html` is the rel-me identity claim.
- **Every `<img>` has an `alt`, and a remote image's is `.AltText`, never `.Summary`.** hannibal's `AltText` reads `name`, where Mastodon and Emissary put the description, then `summary`. Use `alt=""` for an avatar beside its name or an image beside its link's text; without `alt`, a screen reader may read the file name. An image that is a link's only content needs a real `alt`.
- **An email body reads only values Go always supplies.** A missing key passed to a typed helper such as `htmlMinimal` stops the render, and the send is not retried (BUG-372). Wrap optional parts in `{{with}}`.

## Outbox and Profile

- **Every outbox lists `base-outbox` in its own `extends`.** It supplies the Profile tabs and four actions that Go or WebFinger links to (`feed`, `follow-email-sent`, `follower-confirm`, `follower-unsubscribe`), which otherwise answer 400 (BUG-005903). `missingProfileTabs` reports a gap on load but does not halt.
- **Do not ship a package that names `base-outbox` before the Emissary release that defines it.** An unknown `extends` halts first boot.
- **The Follow modal belongs in `base-outbox`, not `base-intent`.** Stream templates extend `base-intent` and lack the Outbox builder methods its views call.
- **Customize Profile through the outbox, not by reusing the ID `user-settings`.** The last definition of an ID wins for every user on the server.
- **A Profile tab is an `hx-get` into `#profile-settings` with `hx-push-url="false"`, and neither sets `hx-swap`.** An explicit swap turns off the inherited view transition, and a pushed URL reloads as a bare fragment.
- **`settings-general` switches on `?tab=`, so a tab bar highlights by `?tab=`, not `.IsAction`.** The tab bar's names and the switch's cases must agree; an outbox that overrides the action repeats the stock cases.
- **An outbox's schema adds only its `data` String rules to profile validation.** Other fields keep `UserSchema`'s rules, and an invalid value is dropped and logged, not refused.

## Hashtags

- **A `tagUrl` names a page that the template's own theme creates, or stays blank.** Blank extracts hashtags without linking them; a page no theme creates sends every hashtag to a 404 (BUG-004382). Core templates are blank, because the default theme has no search page.
- **A child cannot blank an inherited `tagUrl`.** `Template.Inherit` fills a blank value from the parent, so an outbox that extends `user-outbox` sets its own.
- **A post's links come from the post's Template, and a profile's from its outbox Template through `User.TagURL`.** A post Template that every theme uses, such as `outbox-message`, can name no page.
- **A changed `tagUrl` does not reach stored post HTML.** `Linkify` skips a `#tag` already inside a link, so a stored link changes only when its HTML is rebuilt from the source, as `edit-content` does. Index all users refreshes each profile's copy.

## Outbox states

- **A state's `outbox: true` decides what followers receive; steps do not.** `save-and-publish`, `unpublish`, and `delete` ignore an `outbox` attribute, and any save in a flagged state can send an Update.
- **A state that redeclares its parent's takes none of the parent's flags.**
- **A state that `anonymous` may view is a published state.** A page that is on the site but not sent has no flag and `.IsPublished` false, so do not gate what it needs on `.IsPublished`.
- **Editing a flag moves no existing Stream** until its state next changes.

## Phone layout

- **Choose a phone layout by width, with `mobile-hide` and `mobile-show` (below 640px), never `.IsMobile` or `.IsDesktop`.** A User-Agent check gives iPad Safari and "Request desktop site" the desktop layout on a small screen, and `VaryHTML` does not list User-Agent (BUG-003219).
- **The four helpers in `theme-global/stylesheet/10-responsive.css` carry `!important`.** An id rule such as `#menu-bar a` sets `display` and would otherwise show what they hide.
- **A section with a sidebar menu also has a `mobile` action that draws that menu as a full page.** Every page in the section renders its sidebar with `mobile-hide` and a back arrow to `mobile` with `mobile-show`, and each theme's phone navigation opens the `mobile` page first. Newsfeed, Notifications, Settings, and Server Admin follow it; Conversations does the same inside its own app.
- **A Profile is the exception: on a phone it hides its sidebar and draws `mobile-header` above the posts instead of a menu page.** The header carries no microformat classes (`p-name`, `u-photo`, `u-url`), because the hidden sidebar stays in the page and already carries them, and a second copy would give the h-card two names.

## Resources and bundles

- **`theme-global/resources/` keeps legacy folders on purpose.** Database-stored themes cannot be scanned. A theme that loads a legacy hyperscript cannot parse the shared bundle, so every behavior stops installing.
- **A bundle whose markup contract changes gets a new folder.** Resources are cached for 30 days without an `ETag`; `TestEmbeddedTemplates_LoadVersionedCamperJS` refuses `resources/camperjs/`.
- **Raise the shared `?v=` in each theme's `includes-head.html` and `includes-foot.html` when anything under `theme-global/stylesheet`, `javascript`, or `hyperscript` changes.** The setup console, the registration pages, and `handler/intent_*.go` repeat the number, so search for `?v=` and raise them together. The bundles are cached for an hour, and a rolling deploy mixes versions. Themes in other repositories have their own number.
- **Vendored editors make their own requests.** EasyMDE fetches FontAwesome unless `autoDownloadFontAwesome: false`.
- **`stream-article-editorjs` registers the color picker as `ColorPickerKeepingBreaks`.** It adds `br` to the paste rules; the plain picker drops pasted line breaks (BUG-326).
- **EditorJS and its tools load from `theme-global/resources/editorjs-<core version>/`, never from a CDN.** A `@latest` tool once changed the saved list format under the server's renderer (BUG-005910). A changed file gets a new name, since resources are cached for 30 days, and the folder's README records each version.
- **An EditorJS article seeds one empty paragraph and sets `placeholder`.** Do not seed the hint as text, because it would be published.

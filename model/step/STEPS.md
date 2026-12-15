# Step Reference

---

## add

Displays a form for a **new** model object on `GET`, then creates and saves it on `POST`. The form is a plain `<form>`; wrap the step in [`as-modal`](#as-modal) to show it in a modal. The `defaults` pipeline runs against the new object before the form is shown, which is how you preset values the user does not edit. Works with any model.

**Attributes**

| Attribute | Description |
| --- | --- |
| form | **Required.** Form definition, parsed by `benpate/form` and validated against the Template schema. A malformed `form` is a load-time error |
| defaults | Sub-pipeline applied to the new object before the form is rendered |

<br>

**Example**

```hjson
{
	do: "add"
	form: {
		type: "layout-vertical"
		children: [
			{
				type: "text"
				path: "label"
				label: "Name"
			}
		]
	}
	defaults: [
		{
			do: "set-data"
			values: {rank: "0"}
		}
	]
}
```

---

## add-event

Attaches an HX-Trigger event with the fixed value `"true"` to the response. Unlike [`trigger-event`](#trigger-event), it can fire on `GET`.

**Attributes**

| Attribute | Description |
| --- | --- |
| event | **Required.** Name of the client event to fire |
| method | `get` fires on GET only, `post` on POST only, `both` on either. Defaults to `post` |

<br>

**Example**

```hjson
{
	do: "add-event"
	event: "closeModal"
	method: "post"
}
```

---

## add-stream

Creates a new Stream. `style` decides how the user picks a Template: `chooser` shows a picker, `modal` opens a create dialog, `inline` embeds the widget in the page. Setting `template` fixes the Template that `POST` creates; the `inline` widget offers only that Template, but the `chooser` still draws every eligible Template and `POST` replaces the visitor's pick with `template`.

**Attributes**

| Attribute | Description |
| --- | --- |
| style | `chooser`, `modal`, or `inline`. Defaults to `chooser` |
| title | Heading on the create modal. Defaults to `+ Add a Page` |
| location | `top`, `child`, or `outbox`. Anything else falls back to `top`. The struct comment in [addStream.go](addStream.go) claims `child`, but `val.Enum` returns the first enum value |
| state | Initial state of the new Stream. Defaults to `default`, and must be defined in the Template's `states` |
| template | Template to create. Limits the `inline` widget to this Template; the `chooser` still lists every eligible Template |
| roles | Acceptable template roles when `template` is empty. An empty list allows every Template valid for this container |
| with&#8209;data | Map of values (each a template) preset on the new Stream |
| redirect&#8209;to | Template URL to send the user to after creation. When empty, the pipeline continues normally |

<br>

**Example**

```hjson
{
	do: "add-stream"
	style: "inline"
	location: "child"
	template: "article"
	with-data: {label: "Untitled"}
	redirect-to: "/{{.StreamID}}/edit"
}
```

The `redirect-to` property navigates exactly like the [`redirect-to`](#redirect-to) step, including its safety check and its off-site handling, but its template is evaluated against the **new** Stream so that `{{.StreamID}}` names the record that was just created.

Once the new Stream's `create` action has saved it, `add-stream` creates the Streams that its Template lists in `defaultChildren`, beneath it and in the same transaction. A `create` that halts before its `save` gets none. The children get no default children of their own.

---

## as-confirmation

Shows a confirmation dialog on `GET`. The rest of the pipeline runs only after the user confirms.

**Attributes**

| Attribute | Description |
| --- | --- |
| title | **Required.** Dialog heading |
| message | **Required.** Body text explaining what is about to happen |
| icon | Icon name displayed beside the title |
| submit | Label on the confirm button. Defaults to `Continue` |

<br>

**Example**

```hjson
{
	do: "as-confirmation"
	icon: "warning"
	title: "Publish now?"
	message: "This will notify your followers."
	submit: "Publish"
}
```

---

## as-modal

Wraps the sub-pipeline's output in a modal window. On a partial (HTMX) request — the common case — only the modal is built, and it is retargeted into the page's `<aside>`. A full-page request needs `background-url` or `background` to know what page to draw underneath; without either, opening the route directly is a `400`. The sub-pipeline's `POST` fires a `closeModal` event when it finishes.

`background-url` draws another object's page behind the modal, such as the profile a photo's gallery sits on, which `background` cannot, because it names an action of the same builder. It is a local path, `/@{user}` or `/{stream}`, each with an optional `/{action}` and a query string, and it is built with the visitor's own session, so it checks permissions as if the visitor had opened it. When it cannot be drawn (the visitor cannot see it, it redirects, or it names anything else), `background` is drawn instead. A page drawn as a background cannot open a modal of its own.

`replace-url` gives the modal a shareable address. On a partial request, the address bar shows it while the modal is open (`HX-Replace-Url`), and the global theme's `modal-url.js` puts the page's own address back when the modal closes. A modal opened directly over a `background-url` carries that URL in `data-return-url`, which closing the modal restores.

`head` steps render into the full page's `<head>`, so a shared link previews the modal and not its background. When their output holds a `<title>`, it replaces the page's own.

**Attributes**

| Attribute | Description |
| --- | --- |
| steps | **Required.** Sub-pipeline rendered inside the modal |
| options | Modal options, each evaluated as a template. The wrapper reads only `class:`, which sets the class on `#modal-window` |
| background | Name of the action to render behind the modal on a full-page request |
| background-url | Local URL of a page to render behind the modal on a full-page request, evaluated as a template. Tried before `background` |
| replace-url | Local URL to show in the address bar while the modal is open, evaluated as a template |
| head | Sub-pipeline rendered into the full page's `<head>` |

<br>

**Example**

```hjson
{
	do: "as-modal"
	background: "view"
	options: ["class:large"]
	steps: [
		{
			do: "view-html"
			file: "settings"
		}
	]
}
```

A photo whose own URL opens over its gallery, on its owner's profile:

```hjson
{
	do: "as-modal"
	options: ["class:large"]
	background-url: "/@{{(.Parent `view`).ParentID}}?tab={{.ParentID}}"
	background: "page"
	replace-url: "/{{.StreamID}}"
	head: [{do:"view-html", file:"head"}]
	steps: [{do:"view-html", file:"modal"}]
}
```

---

## as-tooltip

The same wrapper as [`as-modal`](#as-modal), rendered as a tooltip instead.

**Attributes**

| Attribute | Description |
| --- | --- |
| steps | **Required.** Sub-pipeline rendered inside the tooltip |

<br>

**Example**

```hjson
{
	do: "as-tooltip"
	steps: [
		{
			do: "view-html"
			file: "preview"
		}
	]
}
```

---

## cache-url

Adds `ETag` and `Cache-Control` headers to a `GET` response, and short-circuits with `304 Not Modified` when the browser's `If-None-Match` matches the object's ETag. Does nothing on `POST`.

This step does nothing at all for a signed-in User or a guest Identity — no `304`, and no headers. The ETag tracks the object's revision, not the viewer, so it cannot distinguish a public page from the privileged rendering those callers were served, and `public` must never label such a response. They fall through to the `Cache-Control` that [`view-html`](#view-html) sets, which defaults to `private, no-cache`.

**Attributes**

| Attribute | Description |
| --- | --- |
| private | Emit `private` instead of `public` in the `Cache-Control` header. Defaults to `false` |
| max&#8209;age | Cache lifetime in seconds. Defaults to `3600` |

<br>

**Example**

```hjson
{
	do: "cache-url"
	max-age: 86400
}
```

---

## delete

Shows a confirmation dialog on `GET` and deletes the object on `POST`.

**Attributes**

| Attribute | Description |
| --- | --- |
| title | Template heading. Defaults to `Delete '{{.Label}}'?`. Max 128 characters, enforced at load time |
| message | Template body text. Defaults to `Are you sure you want to delete {{.Label}}? There is NO UNDO.` Max 512 characters |
| submit | Label on the delete button. Defaults to `Delete`. Max 32 characters |
| cancel | Label on the cancel button. Defaults to `Cancel` |
| method | `get`, `post`, or `both`. Defaults to `both` |

<br>

**Example**

```hjson
{
	do: "delete"
	title: "Delete this post?"
	message: "This cannot be undone."
}
```

---

## delete-archive

Removes a cached Stream archive on `POST`. Requires the `Stream` model.

**Attributes**

| Attribute | Description |
| --- | --- |
| token | Names the archive variant to delete. An empty token addresses the default archive |

<br>

**Example**

```hjson
{
	do: "delete-archive"
	token: "full"
}
```

---

## delete-attachments

Removes attachments from the current object. The `attachmentId` query parameter, when present, narrows the selection to that one attachment, and a value that is not an AttachmentID halts with a 400 rather than widening the delete. With none of the three selecting attributes set, the step deletes only the attachment that `attachmentId` names, and without one it deletes no files.

**Attributes**

| Attribute | Description |
| --- | --- |
| all | Delete every attachment on this object |
| field | Delete only the attachment whose AttachmentID is in this property, and clear the property. A value that is not an AttachmentID, such as an attachment URL, deletes no files and leaves the property unchanged |
| category | Delete every attachment in this category |
| minimum | Fewest attachments the category may be left holding. A delete that would leave fewer halts with a 400 and deletes nothing. Ignored with `field`. Defaults to `0` |

<br>

**Example**

```hjson
{
	do: "delete-attachments"
	category: "cover"
}
```

---

## dump

Writes the object — or the evaluated `value` — to the server console with `spew.Dump`, then continues. Runs in both phases. Debugging only.

**Attributes**

| Attribute | Description |
| --- | --- |
| value | Template expression to dump. When empty, dumps the whole object |

<br>

**Example**

```hjson
{do: "dump"}
```

---

## edit

Form for an **existing** object: renders a plain `<form>` on `GET`, and on `POST` copies the submitted values onto the object without saving it, so a later [`save`](#save) step writes the change. Wrap the step in [`as-modal`](#as-modal) to show it in a modal. A step names its form, or sets `theme-form: true` to edit with the current Theme's form; a step with neither, or both, fails at Template load.

**Attributes**

| Attribute | Description |
| --- | --- |
| form | **Required** unless `theme-form` is set. Form definition, validated against the Template schema at load time |
| theme&#8209;form | `true` edits with the current Theme's property form (the startup form on the `admin-startup` Template) instead of `form`. Allowed only on a Template with `model: Domain`, enforced at load time |
| options | Form options such as `endpoint:`, `cancel-button:`, or `delete:`, each evaluated as a template. `delete:` options are dropped on a new object |

<br>

**Example**

```hjson
{
	do: "edit"
	form: {
		type: "layout-vertical"
		children: [
			{
				type: "text"
				path: "label"
				label: "Label"
			}
			{
				type: "textarea"
				path: "summary"
				label: "Summary"
			}
		]
	}
}
```

---

## edit-attachments

Draws the multi-file zone that an `html-remote` form element loads, and uploads, deletes, and sorts the files in one category in place. The element is a plain loader: it draws an empty shell that fills itself from the action this step runs on, which its `url` names (`/{{.ID}}/photos` on an edit form), so the step holds the category's whole configuration, including the field name the files post under. A `create` action runs the same action inline with `include`, on the POST alone (`method: "post"`) because the element's own request draws the zone, so the files a new object's form posts are stored under its ID.

On GET it writes the zone for a saved object, the grid the theme's behavior and styles find: the tile row with the limits as `data-` attributes and the multipart encoding its uploads need, then the plus that adds one file, the hidden single-file input named by `fieldname`, and the status line. With `?readonly=true`, which the widget's read-only view sends, it writes the tiles alone with no controls and the row marked `data-readonly`, so the browser behavior leaves it be. On POST it applies one change and writes the row alone again, so the plus and the input stay in place while the row swaps. `?attachmentId=` deletes that one file, and is refused with a 400 when the ID is not one of the category's files on this object, or with an inline error when the category would fall below `minimum`. Otherwise the files posted under `fieldname` are sniffed against `accept-type`, and any `{fieldname}.order` value naming a file the signed-in User staged through this step is adopted into the category, with the stored type checked against `accept-type`. The posted and staged files are stored and adopted after the category's highest rank, and then the order values re-rank the category's files in the order posted. This is how a create form's files reach the new object: the widget stages each one as it is dropped, and the Save posts their IDs. The step never deletes more than one file, and reads the files and the order from the body alone.

The limits apply differently to the two kinds of POST. On a new object, the POST is the create form's Save: the files past `maximum` are dropped, the posted ones kept before the staged ones and each in the order posted, and a dropped staged file stays staged until the purge removes it; the Save is then refused inline when the category would hold fewer than `minimum`. On a saved object, the POST is one change from the widget: an upload is refused as a batch when it would pass `maximum`, while a sort, or an upload that leaves the category short of `minimum`, goes through, so a category outside its limits can still be sorted and filled.

**Before the object exists.** A new object has no route of its own, so its create form's element reaches this step through the parent's `add`, with the action named in the query: `url: "/{{.ParentID.Hex}}/add?action=photos"`, plus `&templateId={{.TemplateID}}` when the add's step names no template. `add-stream` mints the child as it does for the form, runs the named action on it, and answers with that action's result alone. The action must be one the child's `create` action runs through `include`, at any depth, or `add-stream` refuses the request with a 400, because the Save finishes that action's work and any other action could save a child that `create` never shaped; the action's own roles apply, with the signed-in User as the child's author. The step tells that request from the form's Save by where it sits: when the current action holds the step, the request is the widget's own, and when another action reached it through `include`, the request is the Save. On a new object the widget's GET draws an empty row wired to post each file back through the same route, then the plus, the file input, and the status line, and the Save's GET draws nothing. The widget's POST stores the one file posted under `fieldname` in the `upload-staging` category of the signed-in User, sniffed against `accept-type` so the form hears a wrong type at once, and answers with its tile alone, which the widget appends to its row; the tile's `{fieldname}.order` input carries the staged file's ID, so the Save posts IDs and no file. `?attachmentId=` deletes that one staged file and writes nothing, so the tile removes itself; an ID that is not one of the User's own staged files is refused with a 400, a body with no file or more than one with a 400, and a request with no signed-in User with a 401. Each of the widget's answers on a new object halts the action, so a `save` or any other step after this one in the widget's action runs only for a saved object; the Save through `include` continues as usual. A staged file that no Save adopts within a day is deleted by the `PurgeStagedUploads` task.

**Attributes**

| Attribute | Description |
| --- | --- |
| category | **Required.** Category of the files this step manages |
| fieldname | Form field holding the files, and the prefix of the `.order` field holding their order. Defaults to the category |
| accept&#8209;type | MIME type filter, e.g. `image/*`, enforced by sniffing each file |
| minimum | Fewest files the category may hold. A delete that would leave fewer, or a create form's Save that would, is refused. Defaults to `0`, and cannot exceed `maximum` |
| maximum | Most files the category may hold. An upload to a saved object that would pass it is refused whole; a create form's Save keeps the files that fit. Defaults to `1`, and can never be lower |
| rules.height | Fixed height for all downloads |
| rules.width | Fixed width for all downloads |
| rules.types | Allowed extensions. The first value is the default |

<br>

**Example**

```hjson
{
	do: "edit-attachments"
	category: "photo"
	fieldname: "photos"
	accept-type: "image/*"
	minimum: 1
	maximum: 64
	rules: {
		types: ["webp"]
	}
}
```

---

## edit-connection

Admin modal that configures a connection to an external provider, identified by the `providerId` query parameter. Requires the `Domain` model, a Domain builder, and a provider that implements `ManualProvider`.

**Attributes**

*No attributes.*

<br>

**Example**

```hjson
{do: "edit-connection"}
```

---

## edit-content

The long-form content editor. On GET it renders `file`, and on POST it reads the submitted content into `field`. A step that only saves, after another step has drawn the editor, sets `method: "post"` and needs no `file`. `max-length` counts **characters** (runes), like a schema `maxLength`; it defaults to 65,536 and is clamped to the 1,048,576-character storage ceiling, so an over-large value is capped and logged rather than rejected.

**Attributes**

| Attribute | Description |
| --- | --- |
| format | **Required.** `EDITORJS`, `HTML`, `MARKDOWN`, or `TEXT`. Enforced at load time by schema validation, which makes the `editorjs` fallback in [editContent.go](editContent.go) unreachable |
| file | **Required** unless `method` is `post`. Template file used to render the editor, enforced at load time |
| method | `get`, `post`, or `both`. Defaults to `both`; an unrecognized value fails at Template load |
| field | Schema path to edit. Defaults to `content` |
| max&#8209;length | Maximum content length in characters. Defaults to `65536`, clamped to `1048576` |
| require&#8209;content | Halt with an error when the submission is empty. Defaults to `false` |

<br>

**Example**

```hjson
{
	do: "edit-content"
	file: "editor"
	format: "EDITORJS"
	max-length: 131072
	require-content: true
}
```

---

## edit-registration

Admin modal that picks the domain's new-user signup method. Requires the `Domain` model and a Domain builder.

**Attributes**

*No attributes.*

<br>

**Example**

```hjson
{do: "edit-registration"}
```

---

## edit-table

Renders an editable table for an array inside the object's schema. Form fields are relative to `path`, not to the schema root.

**Attributes**

| Attribute | Description |
| --- | --- |
| form | **Required.** Form definition for one row. A malformed `form` is a load-time error |
| path | **Required.** Schema path of the array being edited |

<br>

**Example**

```hjson
{
	do: "edit-table"
	path: "links"
	form: {
		type: "layout-vertical"
		children: [
			{
				type: "text"
				path: "name"
				label: "Name"
			}
			{
				type: "text"
				path: "url"
				label: "URL"
			}
		]
	}
}
```

---

## edit-widget

Opens the settings form for the Widget named by the request, using that Widget definition's own schema and form. Renders the form on `GET`. On `POST` it writes the submitted values into the Widget on the in-memory Stream and fires `closeModal`; a later [`save`](#save) step stores the change.

**Attributes**

*No attributes.*

<br>

**Example**

```hjson
{do: "edit-widget"}
```

---

## forward-to

Sends the visitor somewhere else because they are finished with this page — after a save, a delete, or a checkout. Inside an htmx request this is the `Hx-Redirect` header, which moves the whole browser and closes any open modal; outside one it is an HTTP `303 See Other`, because `Hx-Redirect` means nothing to a browser following a plain link. Either way the visitor's whole document navigates.

Use [`redirect-to`](#redirect-to) instead when the *content* lives at another URL and an htmx caller should swap the new fragment into the page rather than reload it.

The target is validated with `uri.IsSafeRedirectURL`, so a `javascript:` or protocol-relative URL built from remote data is rejected rather than followed.

**Attributes**

| Attribute | Description |
| --- | --- |
| url | **Required.** Template URL to forward to |
| method | `get`, `post`, or `both`. Defaults to `post`; an unrecognized value fails at Template load. Think before widening this one — a pipeline that renders a form on `GET` keeps running past the form, so a `forward-to` set to `both` navigates away before the visitor ever sees it. |

<br>

**Example**

```hjson
{
	do: "forward-to"
	url: "/{{.StreamID}}"
}
```

---

## get-archive

Downloads a Stream archive on `GET`, queueing a `MakeStreamArchive` task first if the file is not already cached. Requires the `Stream` model.

**Attributes**

| Attribute | Description |
| --- | --- |
| token | Names this archive variant, so one Stream can carry several archives with different settings |
| depth | How many levels of child Streams to include |
| json | Include JSON-LD alongside the HTML |
| attachments | Include attachment files |
| metadata | List of `translate` pipelines that generate archive metadata. Parsed and validated at load time |

<br>

**Example**

```hjson
{
	do: "get-archive"
	token: "full"
	depth: 10
	json: true
	attachments: true
}
```

---

## halt

Stops the pipeline immediately, in both phases.

**Attributes**

*No attributes.*

<br>

**Example**

```hjson
{do: "halt"}
```

---

## if

Evaluates `condition` as a template and runs either `then` or `else`. Both branches' state and role requirements are rolled into this step's own, so the Template must define everything either branch needs.

**Attributes**

| Attribute | Description |
| --- | --- |
| condition | **Required.** Template expression. An empty condition evaluates false and always takes the `else` branch |
| then | Sub-pipeline run when the condition is true |
| else | Sub-pipeline run when the condition is false |

<br>

**Example**

```hjson
{
	do: "if"
	condition: "{{.IsAuthenticated}}"
	then: [
		{
			do: "view-html"
			file: "detail"
		}
	]
	else: [
		{
			do: "view-html"
			file: "teaser"
		}
	]
}
```

---

## include

Looks up another action on the current Template and runs its pipeline inline, in the current phase. The included steps run on the caller's builder, so `.Action` in any file they render still names the caller. A `view-html` or `view-css` in the included action renders its own action's file unless it names another.

**Attributes**

| Attribute | Description |
| --- | --- |
| action | **Required.** Name of the action to run. An unknown name halts with a `400` at request time |
| method | `get`, `post`, or `both`. Defaults to `both`. A form's GET runs on past the form, so an include that only saves needs `post`, or it runs again when the form opens |

<br>

**Example**

```hjson
{
	do: "include"
	action: "view"
}
```

---

## inline-error

Writes an error message into a form without navigating away. Typically used inside a [`save`](#save) step's `on-error` pipeline. On `POST` it retargets the response to `#htmx-response-message` and halts the pipeline; `GET` does no work.

**Attributes**

| Attribute | Description |
| --- | --- |
| message | **Required.** Template message |

<br>

**Example**

```hjson
{
	do: "inline-error"
	message: "That name is already taken."
}
```

---

## inline-save-button

Re-renders a form's save button, which is how a form signals its own state — saving, saved, disabled — without a page reload. On `POST` it replaces the element named by `id` and halts the pipeline; `GET` does no work.

**Attributes**

| Attribute | Description |
| --- | --- |
| id | Template element ID. Defaults to `inline-save-button` |
| class | CSS class on the button. Defaults to `primary` |
| label | Template button label. Defaults to `Save Changes` |
| form | ID of the form the button submits, written as its `form` attribute. Needed when the button sits outside its form, such as in a menu bar |

<br>

**Example**

```hjson
{
	do: "inline-save-button"
	label: "Publish"
	class: "primary"
}
```

---

## inline-success

Writes a success message into a form without navigating away. On `POST` it retargets the response to `#htmx-response-message` and halts the pipeline; `GET` does no work.

**Attributes**

| Attribute | Description |
| --- | --- |
| message | **Required.** Template message |
| href | Template URL that turns the message into a link |

<br>

**Example**

```hjson
{
	do: "inline-success"
	message: "Saved."
	href: "/{{.StreamID}}"
}
```

---

## make-archive

Queues a `MakeStreamArchive` background task on `POST`. Requires the `Stream` model. Use [`get-archive`](#get-archive) to serve the result.

**Attributes**

| Attribute | Description |
| --- | --- |
| token | Names this archive variant |
| depth | How many levels of child Streams to include |
| json | Include JSON-LD alongside the HTML |
| attachments | Include attachment files |
| metadata | List of `translate` pipelines that generate archive metadata. Parsed and validated at load time |

<br>

**Example**

```hjson
{
	do: "make-archive"
	token: "full"
	depth: 10
	json: true
	attachments: true
}
```

---

## mark-folder-read

Marks every unread item in the folder named by the `folderId` query parameter as read, on `POST`. Requires an authenticated user. A missing or invalid `folderId` — the all-folders "News Feed" view — is a no-op, not an error.

**Attributes**

*No attributes.*

<br>

**Example**

```hjson
{do: "mark-folder-read"}
```

---

## mark-notifications-read

Marks the current User's notifications as read, on a POST. A GET does no work. An anonymous request halts with a 401. It reads two query parameters:

- `notificationId` marks that one notification and no other. A notification that is already read, purged, or owned by someone else is left alone, and a value that is not a valid ID halts with a 400.
- `type` marks every notification in that tab (`MENTION`, `QUOTE`, `ANNOUNCE`, `LIKE`, `FOLLOW`), when no `notificationId` is given. `ALL`, or no `type`, marks every notification.

**Attributes**

*No attributes.*

<br>

**Example**

```hjson
{do: "mark-notifications-read"}
```

---

## process-content

Reformats a Stream's content: converts between formats, optionally strips HTML, and optionally linkifies bare URLs. Requires the `Stream` model.

**Attributes**

| Attribute | Description |
| --- | --- |
| format | `MARKDOWN`, `EDITORJS`, or `HTML`. Any other value is a load-time error; an empty value leaves the format alone |
| hard&#8209;wraps | A template, executed against the builder. When it gives `true`, every line break in the content becomes a `<br>`; anything else, and the default `false`, keeps standard Markdown, where a line ends with `\` or two spaces to break. Requires `format: "MARKDOWN"`; beside any other format it is a load-time error. Write `true`, or read the choice from the Stream: `"{{.Data \`hardWraps\`}}"` |
| remove&#8209;html | Remove `<a>` tags, keeping their text, from the rendered `content.html`. Other tags and the source `content.raw` are unchanged |
| add&#8209;links | Convert bare URLs into links |
| add&#8209;tags | **Deprecated and ignored.** Logs a warning when the Template loads |
| tag&#8209;path | **Deprecated and ignored.** Logs a warning when the Template loads |

<br>

**Example**

```hjson
{
	do: "process-content"
	format: "MARKDOWN"
	add-links: true
}
```

---

## process-tags

**Deprecated.** Hashtags are extracted automatically when a Stream or User is saved, driven by the Template's `tagPaths`, so this step does nothing and logs a warning when the Template loads. It is retained only so older Templates keep loading — remove it.

**Attributes**

| Attribute | Description |
| --- | --- |
| paths | Comma-separated list of schema paths. Parsed, then ignored |

---

## promote-draft

Copies a StreamDraft's content over its live Stream and moves the Stream into `state`. Requires the `Stream` model.

Eleven properties are copied: `url`, `token`, `label`, `summary`, `content`, `iconUrl`, `icon`, `widgets`, `data`, `attributedTo`, and `inReplyTo`. The step also resets the journal's `deleteDate` to 0, and deletes the draft once the Stream is saved. Everything else on the Stream — sharing, tree position, publish dates, response counts, the rest of the journal — is left alone, because a draft's copy of those goes stale the moment anything changes them outside the draft.

`omit` names properties to leave alone as well. It exists for a Stream whose value is written by something other than the author: a draft is a snapshot taken when it was created, so promoting one reverts every change made since. The case this was built for is [article-remote](../../_embed/templates/stream-article-remote/), whose body belongs to a `StreamSource` — and where the revert is permanent, because the source's `ContentHash` still matches what it last wrote, so the next synchronization stops before fetching and **Sync Now** does nothing.

Only the eleven names above are accepted, and nested paths (`data.tags`) are not. Anything else fails the Template at load, because a name that is merely ignored would leave the property copied — the exact mistake `omit` is there to prevent, and one that reports nothing when it happens.

**Attributes**

| Attribute | Description |
| --- | --- |
| state | State to move into. Defaults to `published`, and must be defined in the Template's `states` |
| omit | Names of properties NOT to copy from the draft, leaving the live Stream's values in place |

<br>

**Example**

```hjson
{
	do: "promote-draft"
	state: "published"
}
```

Promote everything except the body, which some other process owns:

```hjson
{
	do: "promote-draft"
	omit: ["content"]
}
```

---

## read-form

Reads named fields from a form POST into the Builder's temporary data scope, where later steps read them with `.GetString`. Visitor input never reaches the object being built — for a Stream, that is the page record itself.

Values come from the request **body** only. Unlike most steps, `read-form` ignores the URL query string, so a crafted link cannot supply or append to a field.

Does nothing on `GET`.

**Attributes**

| Attribute | Description |
| --- | --- |
| schema | **Required.** A JSON-Schema object describing every field this step accepts |

<br>

The schema is an allowlist, not a suggestion: a field the template did not declare is never read, and a declared field that fails validation halts the pipeline. A value longer than its `maxLength` is **rejected**, not shortened — the same rule [`edit-content`](#edit-content) uses, and for the same reason. `maxLength` counts characters, not bytes.

**Example**

```hjson
{
	do: "read-form"
	schema: {
		type: "object"
		properties: {
			name: {type:"string", maxLength:128, required:true}
			email: {type:"string", format:"email", maxLength:255, required:true}
			message: {type:"string", maxLength:4096, required:true}
		}
	}
}
```

---

## redirect-to

Sends the visitor to a new URL because the content they asked for lives there. This is a real HTTP redirect, which means an htmx caller follows it inside its own request and swaps the result into the page — a same-site `redirect-to` does not reload the browser, and that is usually what you want for a `view` action that normalizes its own URL.

An **off-site** target is the exception, and it is handled automatically: htmx cannot read a cross-origin response, so the step emits `Hx-Redirect` instead and lets htmx navigate the whole browser. A Redirect stream therefore behaves the same whether a visitor opens it through a plain `<a href>` or through an `hx-get`, with no branch in the Template.

Use [`forward-to`](#forward-to) instead when the visitor is finished with this page rather than being sent to the rest of it.

The target is validated with `uri.IsSafeRedirectURL`, so a `javascript:` or protocol-relative URL built from remote data is rejected rather than followed.

**Attributes**

| Attribute | Description |
| --- | --- |
| url | **Required.** Template URL to redirect to |
| method | `get`, `post`, or `both`. Defaults to `both`; an unrecognized value fails at Template load |
| status | HTTP status code. Defaults to `307`. Ignored on the off-site path, where htmx acts on the header instead |

<br>

**Example**

```hjson
{
	do: "redirect-to"
	url: "/signin"
	status: 302
}
```

---

## refresh-page

Fires the `closeModal` and `refreshPage` client events on `POST`. Use this after a modal save, when the underlying page needs to pick up the change.

**Attributes**

*No attributes.*

<br>

**Example**

```hjson
{do: "refresh-page"}
```

---

## reload-page

Forces a full browser reload with `HX-Refresh: true` on `POST`. Heavier than [`refresh-page`](#refresh-page); use it when the page chrome itself has changed.

**Attributes**

*No attributes.*

<br>

**Example**

```hjson
{do: "reload-page"}
```

---

## remove-event

Strips an HX-Trigger event that an earlier step added. Runs in both phases.

**Attributes**

| Attribute | Description |
| --- | --- |
| event | **Required.** Name of the event to remove |

<br>

**Example**

```hjson
{
	do: "remove-event"
	event: "refreshPage"
}
```

---

## require

Evaluates `condition` as a template, and halts the pipeline with a `400 Bad Request` error unless it renders exactly `true`. Runs in both phases. It reads the condition the same way [`if`](#if) does, so `{do: "require", condition: "X"}` refuses exactly the requests that `{do: "if", condition: "X", else: [{do: "halt"}]}` would stop, with an error in place of a silent halt. A condition that fails to render halts with a server error instead.

**Attributes**

| Attribute | Description |
| --- | --- |
| condition | **Required.** Template expression that must render `true`. An empty condition is a load-time error |

<br>

**Example**

```hjson
{
	do: "require"
	condition: "{{eq (.Data `layout`) `notes`}}"
}
```

---

## require-password

Interposes a password-confirmation dialog before a sensitive action. The `title` and `message` defaults are inherited from the delete dialog, so set both explicitly.

**Attributes**

| Attribute | Description |
| --- | --- |
| title | Template heading. Defaults to `Delete '{{.Label}}'?`. Max 128 characters, enforced at load time |
| message | Template body text. Defaults to `Are you sure you want to delete {{.Label}}? There is NO UNDO.` Max 256 characters |
| submit | Label on the confirm button. Defaults to `Confirm`. Max 32 characters |
| submitClass | CSS class on the confirm button. Defaults to `warning` |
| cancel | Label on the cancel button. Defaults to `Cancel`. Max 32 characters |
| method | `get`, `post`, or `both`. Defaults to `both`. With `post`, the step draws no dialog and checks the `confirm_password` field that the form before it posted |

<br>

**Example**

```hjson
{
	do: "require-password"
	title: "Confirm Your Identity"
	message: "Enter your password to continue."
	submit: "Verify"
}
```

A form that asks for the password itself puts `require-password` after its `edit` step with `method: "post"`, and gives the form a `{type:"password", path:"confirm_password"}` field; the step then runs only on the POST, and halts it when the password is wrong.

---

## save

Saves the current object to the database. On a Stream, it first runs each Widget's `saveSteps` pipeline, so the Widgets can derive their stored values. The optional `on-error` pipeline runs when the save fails, which is how a form reports a validation failure inline instead of blowing up the request.

**Attributes**

| Attribute | Description |
| --- | --- |
| comment | Template audit comment stored with the save. Max 1024 characters, enforced at load time |
| method | `get`, `post`, or `both`. Defaults to `post` |
| on&#8209;error | Sub-pipeline run when the save fails |

<br>

**Example**

```hjson
{
	do: "save"
	comment: "Updated by {{.UserName}}"
	on-error: [
		{
			do: "inline-error"
			message: "Could not save your changes."
		}
	]
}
```

---

## save-and-publish

Makes the signed-in User the author, moves the Stream into `state`, and saves it on `POST`. When the move enters a state with the `outbox` flag, the save sets the publish date if the Stream has none, and a task that runs after the save commits sends the Stream to followers and syndication targets. Requires a signed-in User (401 otherwise) and a Stream builder; the Template is not checked at load, so on any other builder the `POST` fails with a 500.

**Attributes**

| Attribute | Description |
| --- | --- |
| state | State to move into. Defaults to `published`, and must be defined in the Template's `states` |
| republish | Send this Stream to every syndication target again, even when nothing changed |

<br>

**Example**

```hjson
{
	do: "save-and-publish"
	state: "published"
}
```

---

## schedule-delete

Schedules the Stream's deletion on `POST`: it removes any delete already queued for this Stream, then queues a `DeleteStream` task, after commit, delayed by the sum of the four values. The Stream itself is unchanged, and `GET` does no work. All four values are templates, so the delay can be computed from the object. Requires the `Stream` model.

**Attributes**

| Attribute | Description |
| --- | --- |
| days | Template number of days to wait |
| hours | Template number of hours to wait |
| minutes | Template number of minutes to wait |
| seconds | Template number of seconds to wait |

A total of zero queues no task, so it cancels a delete that is already scheduled.

<br>

**Example**

```hjson
{
	do: "schedule-delete"
	days: "30"
}
```

---

## search-index

Queues a task, after commit, that synchronizes the object's search record on `POST`. When `if` evaluates false it queues a removal instead, which hard-deletes every search record for the object; this is how unpublished or private content drops out of search. `GET` does no work.

**Attributes**

| Attribute | Description |
| --- | --- |
| if | Template condition. Defaults to `true` |

<br>

**Example**

```hjson
{
	do: "search-index"
	if: "{{.IsPublished}}"
}
```

---

## send-email

Sends one of the domain's named emails. The email definition names its own recipient, subject, headers, and the model object its data describes; this step only names the email and supplies the values it interpolates.

A failed send halts the pipeline. `welcome` and `password-reset` are special: each mints a password-reset credential before it sends, so they route through the User service and ignore `values`. They require a User builder, and halt with a 500 on any other. They write their outcome into the response: "Email sent." in green on success, after which the pipeline continues, or a fixed failure message in red, after which it halts without an error. A failed send is also logged. Like `inline-success` and `inline-error`, the message goes to the first `#htmx-response-message` element on the page.

**Attributes**

| Attribute | Description |
| --- | --- |
| email | **Required.** Name of the email definition to send |
| values | Key/value pairs passed into the email's data. Each value is compiled as a template. |

<br>

Every key that the email's `to`, `subject`, and `headers` templates interpolate must appear in `values`, except `Domain_Owner`, `Domain_URL`, `Domain_Name`, and `Domain_Icon`, which the send supplies — those templates reject a missing key outright, and the check runs when Templates are loaded, not when the email is sent.

**Example**

```hjson
{
	do: "send-email"
	email: "stream-contact-form"
	values: {
		To: "{{.Data `emailAddress`}}"
		ReplyEmail: "{{.GetString `email`}}"
	}
}
```

---

## set-args

Sets values into the **Builder's** render data rather than the object, which is how state passes between steps and into templates. Runs in both phases.

**Attributes**

Every property except `do` is treated as a key, and every value is compiled as a template.

| Attribute | Description |
| --- | --- |
| *arbitrary* | Each key/value pair is written into the Builder's render data |

<br>

**Example**

```hjson
{
	do: "set-args"
	tab: "settings"
	returnUrl: "{{.Permalink}}"
}
```

---

## set-circle-sharing

The richer sharing dialog, sharing with named Circles and purchased Products. Requires the `Stream` model.

It offers three choices, in this order: Everyone, Not Shared, and These Circles Only. Not Shared grants the role to no Group, so only the author keeps access, and a Stream that is neither public nor shared with Circles opens with it checked. A form saved with nothing checked is shared with Everyone.

**Attributes**

| Attribute | Description |
| --- | --- |
| role | **Required.** Role granted to the audience, enforced at load time. Must be defined in the Template's `roles` |
| method | `get`, `post`, or `both`. Defaults to `both` |
| title | Dialog heading. Defaults to `Sharing Settings` |
| message | Body text. Defaults to `Public Settings` |
| button | Label on the submit button. Defaults to `Save Changes` |

A menu that names the current sharing should read the Stream builder's `CircleSharingStatus`, which uses these terms (Everyone, a Circle's name, a count of Circles, or "Not Shared"), rather than `SharingStatus`, which mirrors `set-simple-sharing`.

<br>

**Example**

```hjson
{
	do: "set-circle-sharing"
	role: "viewer"
	title: "Share With…"
	button: "Update Sharing"
}
```

---

## set-data

Writes values into the current object. The four sources are applied independently, so a single step can pull IDs off the URL, accept a whitelist of form fields, force some values from templates, and backfill others only when empty.

**Attributes**

| Attribute | Description |
| --- | --- |
| from&#8209;url | Schema paths to populate from query-string parameters |
| from&#8209;form | Schema paths to populate from the form POST |
| values | Map of schema path to template, written unconditionally |
| defaults | Map of schema path to value, written only when the target is currently empty |

<br>

**Example**

```hjson
{
	do: "set-data"
	from-url: ["parentId"]
	from-form: ["label", "summary"]
	values: {
		token: "{{.StreamID}}"
	}
	defaults: {
		rank: 0
	}
}
```

---

## set-frame-policy

Lets other websites show this page in a frame, such as an embeddable player. By default every page may be framed only by its own site (`X-Frame-Options: SAMEORIGIN` and `Content-Security-Policy: frame-ancestors 'self'`). This step replaces the page's `Content-Security-Policy` with `frame-ancestors *` and removes `X-Frame-Options`. It runs on GET and POST, and does not change `X-Content-Type-Options` or `Referrer-Policy`.

Use it only on pages that are safe for any website to show, which are usually open to anonymous visitors. A framed page on another website loads without the visitor's session cookie, so it renders as if they were signed out.

**Attributes**

| Attribute | Description |
| --- | --- |
| allow | **Required.** `all`, the only accepted value, lets any website frame the page |

<br>

**Example**

```hjson
embed: {
	roles: ["anonymous"]
	steps: [
		{do: "set-frame-policy", allow: "all"}
		{do: "view-html", as-full-page: true}
	]
}
```

---

## set-header

Sets a raw HTTP response header. A value that renders empty removes the header, including one Emissary sets by default.

**Attributes**

| Attribute | Description |
| --- | --- |
| name | **Required.** Header name |
| value | **Required.** Template header value |
| method | `get`, `post`, or `both`. Defaults to `both` |

<br>

**Example**

```hjson
{
	do: "set-header"
	name: "X-Robots-Tag"
	value: "noindex"
}
```

---

## set-password

Reads `new_password` — and optionally `confirm_password` — from the form POST and updates the User's password. An empty `new_password` is a silent no-op; a mismatched confirmation halts with an inline validation error. The new password must pass the server's password policy. When the User already has a password, the form must also post it as `current_password`, or the step halts with an inline error.

The step sets the password on the User the page holds and saves that User, so a `save` before or after it keeps the new password. It works only on a page that holds a User, such as a profile or the settings pages, and refuses a User other than the one signed in, a domain owner included. Place it before `save` when the same form changes other fields, so a refused password halts the action before anything is written.

**Attributes**

*No attributes.*

<br>

**Example**

```hjson
{do: "set-password"}
```

---

## set-privileges

Product and circle privilege editor for a Stream, driven by the author's merchant accounts. Displays an empty-state prompt when the author has no merchant account configured, or has merchant accounts but no Circles and no Products. Requires the `Stream` model.

**Attributes**

| Attribute | Description |
| --- | --- |
| title | Parsed, with a default of `Product Settings`, but not drawn; the editor shows no heading |

<br>

**Example**

```hjson
{do: "set-privileges"}
```

---

## set-query-param

Rewrites the **request's** query string in place, so later steps and templates see the new values. Runs in both phases.

**Attributes**

Every property except `do` is treated as a key, and every value is compiled as a template.

| Attribute | Description |
| --- | --- |
| *arbitrary* | Each key/value pair is set on the request's query string |

<br>

**Example**

```hjson
{
	do: "set-query-param"
	folderId: "{{.FolderID}}"
}
```

---

## set-response

Creates, updates, or removes the authenticated User's Response — like, dislike, announce — to the current object, based on the posted transaction. Requires an authenticated user.

**Attributes**

*No attributes.*

<br>

**Example**

```hjson
{do: "set-response"}
```

---

## set-sharing

Forces the Stream's sharing settings for a role to a fixed magic Group on `POST`, replacing whatever was there — no dialog, no user input. Does nothing on `GET`. Requires the `Stream` model.

**Attributes**

| Attribute | Description |
| --- | --- |
| role | **Required.** Role granted to the audience, enforced at load time. Must be defined in the Template's `roles` |
| group | **Required.** Magic Group to share with: `anonymous`, `authenticated`, or `owner`. Enforced at load time |

<br>

**Example**

```hjson
{
	do: "set-sharing"
	role: "viewer"
	group: "anonymous"
}
```

---

## set-simple-sharing

The plain sharing dialog, which grants `role` to one audience: Everyone, Signed-In Users Only, Domain Owners, or a chosen set of Groups. An empty choice saves as Domain Owners. Requires the `Stream` model.

**Attributes**

| Attribute | Description |
| --- | --- |
| role | **Required.** Role granted to the audience, enforced at load time. Must be defined in the Template's `roles` |
| title | Dialog heading. Defaults to `Sharing Settings` |
| message | Body text. Empty by default |

<br>

**Example**

```hjson
{
	do: "set-simple-sharing"
	role: "viewer"
	title: "Who can see this?"
}
```

---

## set-state

Moves the object into a new state.

**Attributes**

| Attribute | Description |
| --- | --- |
| state | **Required.** State to move into, enforced at load time. Must be defined in the Template's `states` |

<br>

**Example**

```hjson
{
	do: "set-state"
	state: "published"
}
```

---

## set-thumbnail

Scans the object's attachments in rank order and writes the first image into `path` — as a bare AttachmentID for `User` objects, and as a permalink URL for everything else. When no image is found, `path` is cleared.

**Attributes**

| Attribute | Description |
| --- | --- |
| path | **Required.** Schema path that receives the thumbnail. An invalid path halts the pipeline |
| category | Consider only attachments in this category. Defaults to every category |

<br>

**Example**

```hjson
{
	do: "set-thumbnail"
	path: "imageUrl"
}
```

---

## share-reply-policy

Copies the current Stream's `replyPolicy` onto every Stream in its User's outbox that uses `template`, on `POST`. It is how a collection that does not hold its items passes its policy on, such as a Notes collection passing it to the User's notes. A collection's own children get its policy through the Template's `shareWithChildren` instead. Requires the `Stream` model. It does no work for a Stream that is not in an outbox, and it halts when the signed-in User does not own that outbox. Only the Streams whose policy differs are saved. Each save queues the outbox task, which sends followers an `Update` for a published Stream whose `interactionPolicy` the change alters.

**Attributes**

| Attribute | Description |
| --- | --- |
| template | **Required.** The TemplateID of the outbox Streams to update |

<br>

**Example**

```hjson
{do: "share-reply-policy", template: "outbox-message"}
```

---

## sleep

Pauses the pipeline in both phases. Debugging only.

**Attributes**

| Attribute | Description |
| --- | --- |
| duration | Time to sleep, in **milliseconds**. Defaults to `0` |

<br>

**Example**

```hjson
{
	do: "sleep"
	duration: 2000
}
```

---

## sort

Re-ranks a set of records from a form POST containing a `keys` array of ObjectIDs, in the order posted, and saves only the records whose rank changed. Responds with `HX-Reswap: none` so the page does not reload.

With `direction: "asc"`, the posted records are numbered 1, 2, 3, and so on. With `direction: "desc"`, they are numbered down from the highest rank among them, so the first record keeps the top rank. That lets a list shown highest-rank-first post only its loaded pages, as an infinite scroll does, without moving the records below them.

The step sorts only records that belong to the page it runs on. On a Stream it sorts that Stream's children, on the admin navigation page it sorts the top-level Streams, on a User's profile it sorts that User's top-level Streams and only for that User, and for Folders it sorts the signed-in User's own. A posted key outside that set halts the step with a 404 before anything is saved, and any other model is refused.

**Attributes**

| Attribute | Description |
| --- | --- |
| model | Named model service to sort. Defaults to the builder's own service |
| keys | Property matched against each posted key. Defaults to `_id` |
| values | Property that receives the new rank. Defaults to `rank` |
| direction | `asc` (the default) or `desc`, matching the order the list is shown in |
| message | Audit comment recorded with each save |

<br>

**Example**

```hjson
{
	do: "sort"
	model: "Folder"
	message: "Reordered folders"
}
```

---

## sort-widgets

Re-ranks a Stream's widgets and re-assigns them to the Template's widget locations from a form POST. Stream builders only. Each posted location is a comma-separated list: a widget ID moves that widget there, and a widget type name creates a new widget of that type. A posted location drops every widget it does not list, while a location the form does not post is unchanged. Unless a widget was created, the response sends `HX-Reswap: none` so the browser keeps its current layout.

**Attributes**

*No attributes.*

<br>

**Example**

```hjson
{do: "sort-widgets"}
```

---

## startup-complete

Ends the startup wizard, moving the Domain out of its `STARTUP` state and into production, on `POST`. Requires the `Domain` model **and** a Template whose `templateRole` is `admin` — ending setup opens the whole Domain to the public, so `Domain` alone would still admit a public-facing Template. A Domain that is already live is left alone, so a double submit does not fail the surrounding action.

**Attributes**

*No attributes.*

<br>

**Example**

```hjson
{do: "startup-complete"}
```

---

## startup-create-groups

Seeds a Domain that has no Groups with the Groups its Theme declares in `startupGroups`, on `POST`. Requires the `Domain` model **and** a Template whose `templateRole` is `admin`. A Domain that already has Groups is left as it is, so running the step again is safe.

**Attributes**

*No attributes.* The Theme is the only input.

<br>

**Example**

```hjson
{do: "startup-create-groups"}
```

---

## startup-create-streams

Seeds an empty Domain with every Stream its Theme declares in `startupStreams`, on `POST`, then sets the Domain's three start pages from the Theme's `startupDefaultPages`. Requires the `Domain` model **and** a Template whose `templateRole` is `admin`. A Domain that already has Streams is left as it is: no Stream is created, and no start page is changed.

An entry with `parentToken` is created as a sub-page of the entry with that token, which must come before it in the list and whose Template role must be in the sub-page's `containedBy`. Every other entry is created at the top level.

An entry starts in its Template's `default` State with no sharing, so an article it creates is a draft that only an owner can open. To make the page public, name its State with `stateId` and the role that anonymous visitors hold with `anonymous`, which takes one role or a list: `{templateId:"article-editorjs", token:"home", label:"Home", stateId:"published", anonymous:"viewer"}`. `anonymous` grants whatever role it names, so `anonymous:"editor"` makes the page publicly editable. A `stateId` or an `anonymous` role that the Template does not define, including a built-in role such as `owner`, fails the step.

A start page is stored only when it is a path on this website, such as `/home`. A page the Theme leaves out keeps the Domain's own value.

**Attributes**

*No attributes.* The Theme is the only input.

<br>

**Example**

```hjson
{do: "startup-create-streams"}
```

---

## startup-save-task

Records one completed startup-wizard task on the Domain, so the wizard can tell which of its Theme's tasks the owner has already worked through. Writes on `POST` only, and every guard is a silent no-op.

**Attributes**

| Attribute | Description |
| --- | --- |
| value | **Required.** Name of the completed task. 1–32 characters, enforced at load time to match the `startupTasks` property in `model.DomainSchema()` |

<br>

**Example**

```hjson
{
	do: "startup-save-task"
	value: "profile"
}
```

---

## switch

Renders `expression` as a template, then runs the case whose key equals the result, in the current phase. When no key matches, it runs `default`, or nothing if there is no `default`. Matching is exact and case-sensitive, after trimming whitespace from both ends of the rendered value. A case that matches but holds an empty list runs nothing; it does not fall through to `default`. The state and role requirements of every case and the default are rolled into this step's own, as with [`if`](#if).

**Attributes**

| Attribute | Description |
| --- | --- |
| expression | **Required.** Template expression whose rendered value picks the case. An expression that fails to render halts the pipeline with an error |
| cases | **Required.** Map of values to sub-pipelines, with at least one entry. Each sub-pipeline is a single step or a list of steps |
| default | Sub-pipeline run when no case matches: a single step or a list of steps |

<br>

**Example**

```hjson
{
	do: "switch"
	expression: "{{.Data `layout`}}"
	cases: {
		podcast: [
			{do: "view-html", file: "edit-podcast"}
			{do: "save", comment: "Podcast updated"}
		]
		gallery: {do: "view-html", file: "edit-gallery"}
	}
	default: [
		{do: "view-html", file: "edit-articles"}
	]
}
```

---

## trigger-event

Fires one named HX-Trigger event with a template-evaluated value, on `POST`. Use [`add-event`](#add-event) when the event needs to fire on `GET`.

**Attributes**

| Attribute | Description |
| --- | --- |
| event | **Required.** Name of the client event to fire |
| value | Template value sent with the event |

<br>

**Example**

```hjson
{
	do: "trigger-event"
	event: "streamUpdated"
	value: "{{.StreamID}}"
}
```

---

## unpublish

Moves a Stream into `state`, ends its publication, and saves it. The inverse of [`save-and-publish`](#save-and-publish). Followers and syndication targets are told the Stream is gone when that state has no `outbox` flag, by a task that runs after the save commits. Whatever the new state, the step also queues the Stream's removal from the search index. Requires the `Stream` model and a signed-in User; an anonymous `POST` halts with a 401.

**Attributes**

| Attribute | Description |
| --- | --- |
| state | State to return to. Defaults to `default`, and must be defined in the Template's `states` |

<br>

**Example**

```hjson
{
	do: "unpublish"
	state: "default"
}
```

---

## upload-attachments

Accepts file uploads and attaches them to the current object. The optional `*-path` attributes write the resulting AttachmentID, download URL, and original filename back into the object's schema, which is how a single-file upload becomes an `iconId` or a `coverImage`.

Every posted file is checked against `accept-type` before any is stored, so a refused file leaves nothing behind. New files take ranks after the ones the category already holds, in the order posted, and `replace` starts them again at 1.

**Attributes**

| Attribute | Description |
| --- | --- |
| action | `append` deletes the oldest attachments in the category to make room beneath `maximum`, `replace` deletes them all, and `fill` deletes none, so it accepts only as many new files as fit. Anything else is treated as `append` |
| fieldname | Form field holding the file data. Defaults to `file` |
| attachment&#8209;path | Schema path that receives the AttachmentID |
| download&#8209;path | Schema path that receives the download URL |
| filename&#8209;path | Schema path that receives the original filename |
| accept&#8209;type | MIME type filter, e.g. `image/*` |
| category | Category applied to each Attachment |
| maximum | Maximum number of uploads. Defaults to `1`, and can never be lower |
| minimum | Fewest attachments the category may hold once the upload is done. A post that would leave fewer, including one with no file at all, halts with a 422, which an htmx request shows as an inline error. Defaults to `0`, and cannot exceed `maximum` |
| json&#8209;result | Return an EditorJS-style JSON structure for the first stored file instead of HTML, and store no other file. The limits and room-making still use `maximum`, so set `maximum: 1` with it |
| label | Literal value for `attachment.label` |
| label&#8209;fieldname | Form field that supplies the label |
| description | Literal value for `attachment.description` |
| description&#8209;fieldname | Form field that supplies the description |
| rules.height | Fixed height for all downloads |
| rules.width | Fixed width for all downloads |
| rules.types | Allowed extensions. The first value is the default |

<br>

**Example**

```hjson
{
	do: "upload-attachments"
	action: "replace"
	accept-type: "image/*"
	category: "avatar"
	download-path: "iconUrl"
	rules: {
		width: 400
		height: 400
		types: ["webp"]
	}
}
```

---

## view-attachment

Serves the attachment named by the `attachmentId` query parameter, or without one the first attachment in `category`, transcoded to match the rules configured here. The `format`, `width`, `height`, and `bitrate` query parameters pick among the allowed values, and a missing or unlisted value uses the first one listed. Stream builders only. Honors `If-None-Match` and answers `304 Not Modified`. `POST` halts with a 400.

**Attributes**

| Attribute | Description |
| --- | --- |
| format | **Required.** Allowed output types. At least one, enforced at load time |
| category | Attachment must belong to one of these categories to be reachable. Not checked at load, but with no category every request answers 404 |
| width | Allowed widths, for images and video |
| height | Allowed heights, for images and video |
| bitrate | Allowed bitrates, for audio and video |
| metadata | `translate` pipeline used to generate metadata. Parsed at load time |
| cache | Cache the transcoded result. Defaults to `true` |

<br>

**Example**

```hjson
{
	do: "view-attachment"
	category: ["cover"]
	format: ["webp", "jpg"]
	width: [1200, 600]
}
```

---

## view-css

Renders a template file and serves it as a stylesheet.

**Attributes**

| Attribute | Description |
| --- | --- |
| file | Name of the file in the Template directory. Defaults to the name of the action that declares the step, even when another action reaches it through `include` |

<br>

**Example**

```hjson
{
	do: "view-css"
	file: "stylesheet"
}
```

---

## view-feed

Renders the Stream's children — or a search query — as RSS, Atom, or JSONFeed. The format comes from the `format` query parameter (`json`, `atom`, `rss`), falling back to `Accept` header negotiation. Child Streams are filtered by the *viewer's* permissions, so gated content is never leaked through a feed. On a profile (the `Outbox` builder) it lists the User's public outbox instead: every post the User sent to followers that anyone may view, at any depth, the same for every viewer.

**Attributes**

| Attribute | Description |
| --- | --- |
| search&#8209;types | When present, the feed is built from search results of these types instead of child Streams. A search feed is RSS or Atom only; `format=json` returns RSS |

<br>

**Example**

```hjson
{do: "view-feed"}
```

---

## view-html

Renders one of the Template's HTML files. The workhorse of nearly every `view` action. Publishes `ETag` and `Last-Modified`, but deliberately does not act on `If-None-Match` — an index page goes stale as soon as a child changes, and nothing invalidates the parent.

**Attributes**

| Attribute | Description |
| --- | --- |
| file | Name of the `.html` file in the Template directory. Defaults to the name of the action that declares the step, even when another action reaches it through `include` |
| method | `get`, `post`, or `both`. Defaults to `get` |
| cache&#8209;control | Overrides the default `Cache-Control` policy, which lives in [/build](../../build/) beside the headers it guards |
| as&#8209;full&#8209;page | Send the rendered file as the whole response, without wrapping it in the theme's page chrome |

<br>

**Example**

```hjson
{
	do: "view-html"
	file: "detail"
	as-full-page: true
}
```

---

## view-json

Writes a JSON document on `GET`, as the whole response, from either a template expression (`value`) or a `translate` pipeline (`rules`) applied to the current object through its schema. A step names one of the two, and naming both or neither fails at load time. The `value` is wrapped in `{{ … | json}}` internally, so write the bare expression without the braces. `POST` writes no output.

**Attributes**

| Attribute | Description |
| --- | --- |
| value | Template expression, without the surrounding `{{ }}`. Use this or `rules` |
| rules | `translate` pipeline that builds the document from the object. Parsed at load time. Use this or `value` |
| schema | Object schema that `rules` write through. Every array in it needs a `maxLength`, checked at load time. Properties it does not declare are allowed unless it sets its own wildcard. Used only with `rules` |
| jsonp | Callback name that wraps the result as JSONP. Used only with `value` |
| content&#8209;type | `Content-Type` of the response. Defaults to `application/json` |

<br>

**Example**

```hjson
{
	do: "view-json"
	value: ".Search.Top120.ByCreateDate.Reverse.Slice"
}
```

---

## with-annotation

Switches to the Annotation named by the request and runs `steps` against its Builder.

**Attributes**

| Attribute | Description |
| --- | --- |
| steps | **Required.** Sub-pipeline run against the Annotation Builder |

<br>

**Example**

```hjson
{
	do: "with-annotation"
	steps: [
		{do: "edit", form: {type: "layout-vertical", children: [{type: "textarea", path: "content", label: "Note"}]}}
		{do: "save"}
	]
}
```

---

## with-attachment

Switches to the Attachment named by the request and runs `steps` against its Builder.

**Attributes**

| Attribute | Description |
| --- | --- |
| steps | **Required.** Sub-pipeline run against the Attachment Builder |

<br>

**Example**

```hjson
{
	do: "with-attachment"
	steps: [
		{do: "delete"}
	]
}
```

---

## with-children

Runs `steps` against **each** child Stream in turn, on `POST` only — the only `with-*` step that iterates. `GET` does no work. Requires the `Stream` model.

**Attributes**

| Attribute | Description |
| --- | --- |
| steps | **Required.** Sub-pipeline run once per child Stream |

<br>

**Example**

```hjson
{
	do: "with-children"
	steps: [
		{
			do: "set-state"
			state: "archived"
		}
		{do: "save"}
	]
}
```

---

## with-circle

Switches to the Circle named by the request and runs `steps` against its Builder. Requires an authenticated user.

**Attributes**

| Attribute | Description |
| --- | --- |
| steps | **Required.** Sub-pipeline run against the Circle Builder |

<br>

**Example**

```hjson
{
	do: "with-circle"
	steps: [
		{do: "edit", form: {type: "layout-vertical", children: [{type: "text", path: "name", label: "Name"}]}}
		{do: "save"}
	]
}
```

---

## with-collection-item

Switches to one CollectionItem that the signed-in User owns, and runs `steps` against its Builder. The `collectionItemId` query parameter names the item. The User's own item of any other collection type is reported as not found. On `GET`, an item owned by anyone else is also reported as not found. On `POST`, an ID that the signed-in User has no item for is passed on as an empty item of `type` with that ID, so that deleting it twice still succeeds.

Deleting a `Quotes` item rejects that quote: it revokes the FEP-044f `QuoteAuthorization`, removes the author's QUOTE notification, and queues a `Delete` of the authorization for the quoting actor and the author's followers. No other collection type has delete side effects yet.

**Attributes**

| Attribute | Description |
| --- | --- |
| type | **Required.** The one collection type this step works on, such as `Quotes` |
| steps | **Required.** Sub-pipeline run against the CollectionItem Builder |

<br>

**Example**

```hjson
{
	do: "with-collection-item"
	type: "Quotes"
	steps: [
		{do: "delete", method: "post"}
	]
}
```

---

## with-draft

Switches to the current Stream's draft and runs `steps` against its Builder. Requires the `Stream` model. This is the only `with-*` step that propagates its sub-steps' state requirements, since a draft shares its Stream's state machine.

**Attributes**

| Attribute | Description |
| --- | --- |
| steps | **Required.** Sub-pipeline run against the StreamDraft Builder |

<br>

**Example**

```hjson
{
	do: "with-draft"
	steps: [
		{
			do: "edit-content"
			file: "editor"
			format: "EDITORJS"
		}
		{do: "save"}
	]
}
```

---

## with-folder

Switches to the Folder named by the request and runs `steps` against its Builder. Requires an authenticated user.

**Attributes**

| Attribute | Description |
| --- | --- |
| steps | **Required.** Sub-pipeline run against the Folder Builder |

<br>

**Example**

```hjson
{
	do: "with-folder"
	steps: [
		{do: "edit", form: {type: "layout-vertical", children: [{type: "text", path: "label", label: "Label"}]}}
		{do: "save"}
	]
}
```

---

## with-follower

Switches to the Follower named by the request and runs `steps` against its Builder.

The `followerId` query parameter names the Follower. Without one, the step starts a new Follower. Which Followers it can reach depends on the route:

- **Admin routes** reach only subscribers of the domain-wide search index, by ID.
- **A signed-in User** reaches only their own Followers, by ID or profile URL.
- **A `secret` query parameter** reaches the one email Follower it was issued for, from a confirmation or unsubscribe link.

**Attributes**

| Attribute | Description |
| --- | --- |
| steps | **Required.** Sub-pipeline run against the Follower Builder |

<br>

**Example**

```hjson
{
	do: "with-follower"
	steps: [
		{do: "delete"}
	]
}
```

---

## with-following

Switches to the Following named by the request and runs `steps` against its Builder. Requires an authenticated user.

**Attributes**

| Attribute | Description |
| --- | --- |
| steps | **Required.** Sub-pipeline run against the Following Builder |

<br>

**Example**

```hjson
{
	do: "with-following"
	steps: [
		{do: "edit", form: {type: "layout-vertical", children: [{type: "text", path: "label", label: "Label"}]}}
		{do: "save"}
	]
}
```

---

## with-import

Switches to the Import named by the request and runs `steps` against its Builder. Requires an authenticated user.

**Attributes**

| Attribute | Description |
| --- | --- |
| steps | **Required.** Sub-pipeline run against the Import Builder |

<br>

**Example**

```hjson
{
	do: "with-import"
	steps: [
		{
			do: "view-html"
			file: "status"
		}
	]
}
```

---

## with-keypackage

Switches to the KeyPackage named by the request and runs `steps` against its Builder. Requires the `Settings` model and an authenticated user.

**Attributes**

| Attribute | Description |
| --- | --- |
| steps | **Required.** Sub-pipeline run against the KeyPackage Builder |

<br>

**Example**

```hjson
{
	do: "with-keypackage"
	steps: [
		{do: "delete"}
	]
}
```

---

## with-merchant-account

Switches to the MerchantAccount named by the request and runs `steps` against its Builder. Requires an authenticated user.

**Attributes**

| Attribute | Description |
| --- | --- |
| steps | **Required.** Sub-pipeline run against the MerchantAccount Builder |

<br>

**Example**

```hjson
{
	do: "with-merchant-account"
	steps: [
		{do: "edit", form: {type: "layout-vertical", children: [{type: "text", path: "name", label: "Name"}]}}
		{do: "save"}
	]
}
```

---

## with-message

Switches to the Message named by the request and runs `steps` against its Builder. Requires an authenticated user.

**Attributes**

| Attribute | Description |
| --- | --- |
| steps | **Required.** Sub-pipeline run against the Message Builder |

<br>

**Example**

```hjson
{
	do: "with-message"
	steps: [
		{
			do: "set-data"
			values: {readDate: "0"}
		}
		{do: "save"}
	]
}
```

---

## with-next-sibling

Switches to the next sibling of the current Stream and runs `steps` against its Builder. After the last sibling it wraps around to the first, and a Stream with no siblings finds itself. Requires the `Stream` model.

**Attributes**

| Attribute | Description |
| --- | --- |
| steps | **Required.** Sub-pipeline run against the sibling Stream Builder |

<br>

**Example**

```hjson
{
	do: "with-next-sibling"
	steps: [
		{
			do: "view-html"
			file: "nav-link"
		}
	]
}
```

---

## with-notification

Switches to the Notification named by the request and runs `steps` against its Builder. Requires an authenticated user.

**Attributes**

| Attribute | Description |
| --- | --- |
| steps | **Required.** Sub-pipeline run against the Notification Builder |

<br>

**Example**

```hjson
{
	do: "with-notification"
	steps: [
		{do: "delete"}
	]
}
```

---

## with-oauth-token

Switches to the OAuth user token named by the request and runs `steps` against its Builder. Requires an authenticated user.

**Attributes**

| Attribute | Description |
| --- | --- |
| steps | **Required.** Sub-pipeline run against the OAuthUserToken Builder |

<br>

**Example**

```hjson
{
	do: "with-oauth-token"
	steps: [
		{do: "delete"}
	]
}
```

---

## with-parent

Switches to the parent of the current Stream and runs `steps` against its Builder, on `POST` only; `GET` does no work. When the parent is the author's User, the sub-steps run against that User's outbox (profile) Builder instead of a Stream Builder. Requires the `Stream` model.

**Attributes**

| Attribute | Description |
| --- | --- |
| steps | **Required.** Sub-pipeline run against the parent Stream Builder, or the User's outbox Builder |

<br>

**Example**

```hjson
{
	do: "with-parent"
	steps: [
		{
			do: "forward-to"
			url: "/{{.StreamID}}"
		}
	]
}
```

---

## with-prev-sibling

Switches to the previous sibling of the current Stream and runs `steps` against its Builder. Before the first sibling it wraps around to the last, and a Stream with no siblings finds itself. Requires the `Stream` model.

**Attributes**

| Attribute | Description |
| --- | --- |
| steps | **Required.** Sub-pipeline run against the sibling Stream Builder |

<br>

**Example**

```hjson
{
	do: "with-prev-sibling"
	steps: [
		{
			do: "view-html"
			file: "nav-link"
		}
	]
}
```

---

## with-privilege

Switches to the Privilege named by the request and runs `steps` against its Builder. Requires an authenticated user.

**Attributes**

| Attribute | Description |
| --- | --- |
| steps | **Required.** Sub-pipeline run against the Privilege Builder |

<br>

**Example**

```hjson
{
	do: "with-privilege"
	steps: [
		{do: "delete"}
	]
}
```

---

## with-response

Switches to the Response named by the request and runs `steps` against its Builder. Requires an authenticated user.

**Attributes**

| Attribute | Description |
| --- | --- |
| steps | **Required.** Sub-pipeline run against the Response Builder |

<br>

**Example**

```hjson
{
	do: "with-response"
	steps: [
		{do: "delete"}
	]
}
```

---

## with-rule

Switches to the Rule named by the request and runs `steps` against its Builder. Requires an authenticated user.

**Attributes**

| Attribute | Description |
| --- | --- |
| steps | **Required.** Sub-pipeline run against the Rule Builder |

<br>

**Example**

```hjson
{
	do: "with-rule"
	steps: [
		{do: "edit", form: {type: "layout-vertical", children: [{type: "text", path: "label", label: "Label"}]}}
		{do: "save"}
	]
}
```

---

## with-stream-source

Switches to the `StreamSource` record attached to this Stream — creating one in memory when the Stream has none yet — and runs `steps` against it. This is how a Template creates, configures, and removes a remote content source: `StreamSource` is its own collection, so `set-data` and `save` on the Stream cannot reach it. Requires the `Stream` model.

`save` also queues a synchronization with the remote file — every time, because nothing polls and a repeat costs one conditional GET that answers `304`. A **Sync Now** button is therefore just a `save` with nothing else in the pipeline.

**Attributes**

| Attribute | Description |
| --- | --- |
| steps | **Required.** Sub-pipeline run against the `StreamSource` Builder |

<br>

**Example**

```hjson
edit-source: [{do: "as-modal", steps: [
	{do: "with-stream-source", steps: [
		{do: "edit", form: {
			type: layout-vertical
			label: Remote Content Source
			children: [
				{type: text, path: url, label: "Markdown File URL"}
				{type: text, path: "config.webhookToken", label: "Webhook Token"}
			]
		}}
		{do: "save"}
	]}
]}]

// No refresh-page: `save` already sends an SSE update that the settings screen listens for,
// and a second trigger redraws the screen twice
sync-source: [{do: "with-stream-source", steps: [
	{do: "save"}
]}]

delete-source: [{do: "with-stream-source", steps: [
	{do: "delete", title: "Stop syncing this article?"}
	{do: "refresh-page"}
]}]
```

---

## with-user-connection

Switches to one of the signed-in User's connections to an external service, such as Mailchimp, and runs `steps` against it. The connection is found by `?userConnectionId=`, or by `?type=` when the User has not connected that service yet, in which case a new one is created in memory. Every lookup is scoped to the signed-in User, and an anonymous request is refused.

**Attributes**

| Attribute | Description |
| --- | --- |
| steps | **Required.** Sub-pipeline run against the `UserConnection` Builder |

<br>

**Example**

```hjson
{do: "with-user-connection", steps: [
	{do: "edit", form: {
		type: layout-vertical
		children: [
			{type: text, path: "vault.apiKey", label: "API Key"}
			{type: toggle, path: isActive}
		]
	}}
	{do: "save"}
]}
```

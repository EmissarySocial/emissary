# build — Notes for AI Agents

Builders wrap model objects for templates; steps here are the execute side of the pipeline. See [README.md](README.md) and [STEPS.md](../model/step/STEPS.md).

## Pipeline steps

- **A new or renamed step touches four places plus STEPS.md.** The model/step struct and `New…()` constructor, its case in the `do:` switch in [step.go](../model/step/step.go), the `Step{Name}` struct here, and its case in [step_.go](step_.go). A missing build case fails only at request time, as [StepError](step_Error.go) "Unrecognized Pipeline Step".
- **Build step structs stay field-for-field identical to their model/step twins.** `ExecutableStep` uses a plain type conversion, and `step.Nested` reflects over exported step fields. Keep the deprecated `AddTags`/`TagPath` in [step_ProcessContent.go](step_ProcessContent.go).
- **File and type names drift from the `do:` name** (`edit-table` is `StepTableEditor`). Search the two switches, not filenames.
- **`nil` from `Get`/`Post` means Continue.** Chain modifiers from `Continue()` or `Halt()`: `WithContentType` does not nil-check its receiver and panics on a bare nil.
- **A step must not write into its own parsed fields.** They are the Template's cached copy, shared by every request (BUG-204).
- **All database work uses `builder.session()`,** so the whole action shares one transaction.
- **Step-argument templates are `text/template` on purpose.** Validate the result instead, as `navigationURL` does with `uri.IsSafeRedirectURL`. `html/template` would turn `&` into `&amp;` in a `Location` header.
- **Return headers and status through the `PipelineResult`, not `builder.response()`.** Writing headers directly commits the response and drops earlier steps' Content-Type and `HX-Trigger` events.
- **A step's `method` does not stop the pipeline.** `as-modal` and `edit` let a GET run through every later step, which skip themselves by `method`. `forward-to` defaults to `post`, and an `include` after a form needs `method: post`. `parseMethod` rejects values other than `get`/`post`/`both`, which keeps the build-side allow-list and deny-list guards equivalent.
- **`require-password` with `method: post` checks the posted `confirm_password` and draws no dialog;** without `method` it draws its dialog on every GET.
- **An `include` cycle is refused at Template load (`includeCycles`); an unknown action name fails only at request time.**
- **`defaultViewFiles` writes each view's default file at load.** Do not give an include its own action ID at run time: `reachedThroughInclude` reads the running action, and many steps type-assert the concrete builder.
- **An admin Template with `model: Domain` loses the URL's object ID** (`buildAdmin_GetBuilder`), so its `with-*` steps name the record in the query: `with-follower` reads `?followerId=`, and on an admin route loads only search index subscribers (BUG-004385).
- **A `with-*` step hands its sub-steps a different builder, and `.View` keeps it.** Close it before rendering a page written for another builder. A new `with-*` step needs a row in `withStepBuilders` ([builderDots_test.go](builderDots_test.go)).
- **[navigation.go](navigation.go) owns `redirect-to` vs. `forward-to`.** Templates do not branch on `.IsPartialRequest`; see the root [AGENTS.md](../AGENTS.md) and [README.md](README.md#navigation-redirect-to-vs-forward-to).
- **Per-widget behavior goes in the widget's `saveSteps`, not a Go step.** The `widget` action is shared by every widget type.

## Forms and request data

- **Read form fields with `formdata.ParseBody` and control parameters with `QueryParam`.** `formdata.Parse` appends the query string, so a crafted link can add values to a save (BUG-006019). A form that posts back to a `?field=` URL also sends that field twice, which a Boolean or number refuses (BUG-006248).
- **Request data reaches a model object only through `builder.schema()`.** It is the only validation gate.
- **A message for the visitor is the root of a 422 chain: raise `derp.Validation` at the source, don't wrap the cause.** `inlineErrorMessage` shows a 422's root message and any other error's outermost one, so a misplaced message shows "Executing steps for child".
- **`Common`'s `Client*` accessors are a closed set; never add a general request-header accessor.** Cookie and Authorization are headers too, and `send-email` renders whatever a Template asks for (`TestCommon_ClientHeadersCannotReachCredentials`).
- **A field the form shows but the schema does not declare is dropped silently.** `SetURLValues` skips it so a later step can read it, such as a password or an upload. Code that turns an outside `form.Form` into an editor calls `form.Form.Validate` first, as `providerSettingsForm` does.
- **A hidden element is not written, nor is anything inside it.** This covers `ReadOnly`, a failing `show-if`, `show-if-option` not TRUE, and `hide-if-option` TRUE. A value that must always save goes outside the conditional container or in the provider's `BeforeSave`. A visible field absent from the POST is written as empty.
- **`edit` saves through the same options it draws with (`getOptions`).** Other `SetURLValues` callers build forms without options and need the same before using `show-if-option` (BUG-334).
- **`edit` halts on the first field the schema refuses, with a 422 that names it by label.** It skips a field the request leaves out and a blank optional number (form's `isReportable`). `set-data` `from-form` returns 422 for validation errors and 400 otherwise.
- **Validation errors on htmx POSTs answer 200 with the message, because `WrapForm` uses `hx-swap="none"`, which discards a 422.** Keep the explicit `text/html` Content-Type.
- **A step that refuses a form returns an `InlineError`; it does not write one.** `AsHTML` turns a validation error into an `InlineError`, and `handler.runInTransaction` writes it after the transaction rolls back. A step that writes the message itself and returns no error commits what the earlier steps wrote. `WrapInlineError` is only for a handler that has written nothing.
- **Do not partially redeclare a `content` field in a Template schema.** rosetta's `String.Inherit` is a no-op, so it replaces the global field and drops its `format` and `MaxLength`.
- **Post content is bounded; do not re-flag it.** `edit-content` rejects oversize posts; `model.ContentMaxLength` truncates on ingest.

## Builders

- **Builders are value types.** State set on a value receiver (the `_user`/`_identity` caches in `getUser`/`getIdentity`) does not persist; only the shared `arguments` map does.
- **A step that changes the builder's record changes `builder.object()`, not a copy it loads.** `save` replaces the whole document and erases the copy's change (BUG-006126).
- **`set-password` refuses a User other than the signed-in one, even for a domain owner.** `UserCan` passes owners through `self`.
- **A Domain builder uses a `model.WritableDomain` from `Domain.Load`, not the `Domain.Cached()` pointer.** Another builder that writes the Domain does `Load` → edit → re-check → `Save`. See [model/AGENTS.md](../model/AGENTS.md).
- **`NewStream` checks `UserCan(actionID)`, and `View()`/`clone()` re-run it.** Build Stream builders only through it.
- **Use `RelativeURL()` for form actions and htmx targets,** and `URL()`/`Host()` only for canonical links, og tags, and email.
- **A handler-rendered page uses [Theme](builder_theme.go) or a builder that embeds it.** See [handler/AGENTS.md](../handler/AGENTS.md).
- **Keep `reset-password`, `reset-error`, and `reset-confirm` off `PasswordReset`.** `reset-confirm` renders for found and unknown accounts, so the User in reach would be an account-existence oracle. `IsInvitation` is TRUE only with the User's valid code, and both refusal pages use one wording.
- **Builders expose only what their templates call.** Do not copy methods between the Inbox and notifications builders. `notificationTabTypes` and `notificationTypeFilter` are defined once, in [builder_user_notifications.go](builder_user_notifications.go).
- **Search every inbox template before removing an `Inbox` method.** qwertylicious' `qwerty-inbox` renders through it.
- **A page that acts on an account loads it with `ActivityStreamActor`.** A block or mute hides the actor from `ActivityStream`. Do not use it to show the account's posts.
- **A builder method that returns cached documents binds each one to the viewer's client,** as `Inbox.QueryByContext` does with `ActivityStream.UserClient`. Otherwise names and avatars render empty.
- **`QueryBuilder` and `benpate/table` methods return a copy.** Chain them or assign the result; an unchained call has no effect.
- **A `QueryBuilder` filter names the bson field, in its stored case.** A wrong name matches no documents and raises no error. exp-builder uses the URL parameter's name as the field unless `WithAlias` renames it, so `?groupId=` on Users needs `WithAlias("groupIds")` (BUG-004106). `CaseInsensitive` is a collation on values, not field names.

## Individual steps

- **An empty value in `PipelineResult.Headers` deletes the header (`WithoutHeader`).** That is how `set-frame-policy` removes the `X-Frame-Options` that `middleware.SecurityHeaders` set before the pipeline ran. It also replaces the whole `Content-Security-Policy`, so a future script policy must be merged into it (BUG-002968).
- **[StepViewHTML](step_ViewHTML.go) sends ETag/Last-Modified but does not answer 304.** A parent page goes stale when a child changes.
- **`sort` loads each key inside the owner's scope.** A model or page with no rule in `sortScope` is refused; a new one needs a rule and a `TestSortScope` row. A profile (`Outbox`) sorts its User's top-level Streams for that User alone, because a domain owner passes every role check (BUG-006154).
- **`sort-widgets` treats an absent location field as "unchanged" and `""` as "empty".** This keeps a form without placement data from deleting every widget.
- **`upload-attachments` enforces `accept-type` by sniffing the bytes.** An empty `accept-type` allows anything.
- **`edit-attachments` deletes one file or none.** The ID comes from `?attachmentId=` and must belong to this object's category. Files and order come from `ParseBody`. Row URLs come from `BasePath()` and `actionID()`, not `RelativeURL()`. The row sets `hx-encoding="multipart/form-data"` itself.
- **`edit-attachments` tells the Save from the widget's request by `IsNew()`.** A new object's POST through `include` is a create Save (`limitSave`); a saved object's POST is the widget (`limitChange`). Do not include the step in an `edit` action.
- **A new object's widget requests reach `edit-attachments` through `add-stream`'s `?action=` (`subAction`).** It runs only actions that `create` includes. `reachedThroughInclude` uses `Pipeline.EditsAttachments`. Staging answers halt the action, and staged files are loaded scoped to the User and the staging category.
- **`as-modal`'s `background-url` accepts only `/@{user}` and `/{stream}` with one optional action.** It refuses a background that redirects and halts on a request already marked as a background. `replace-url` deletes `WrapModal`'s `HX-Push-Url: false` rather than overriding it.
- **`add-stream` is the only step that creates `defaultChildren`, after `create` finishes.** See [service/AGENTS.md](../service/AGENTS.md).
- **Stream dates are stored and shown as typed, in UTC.** Do not add a zone conversion on one side only.

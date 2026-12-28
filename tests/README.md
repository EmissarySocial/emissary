# tests

Regression tests that pin what every form POST in every template does to the object it edits. They cover the whole chain at once: the template definitions, Emissary's model objects, and the `form`, `schema`, `mapof`, and `sliceof` packages beneath them. A change anywhere in that chain that alters a stored value fails a test here, even when every package's own tests still pass.

## Running

```sh
go test ./tests                                  # compare against the golden files
go test ./tests -update                          # rewrite the golden files from current behavior
go test ./tests -run '^$' -fuzz FuzzFormPosts    # post arbitrary text into every pinned form
go test ./tests -run '^$' -fuzz FuzzSetData      # the same, through every set-data step
```

Run `-update` only on purpose, and review the diff of `testdata/` as part of the change that caused it.

## What is pinned

Each **template group** is one deployment: Emissary's own templates, plus one package. A package that is not checked out beside `emissary` is skipped.

| Group | Locations, in load order |
| --- | --- |
| `emissary` | `_embed/templates` |
| `atlas`, `bandwagon`, `qwertylicious` | `_embed/templates`, then `../<package>` |

Each group is loaded by the production `service.Template`, `Theme`, `Widget`, and `Registration` services, wired the way `server/factory_core.go` wires them, so inheritance and overrides match a running server.

Every step that applies POSTed values through the form or schema packages becomes a **case**:

| Step | Applies the POST with |
| --- | --- |
| `edit` | `form.SetURLValues` on the builder's object |
| `add` | `schema.Set` of every key, as a `[]string` |
| `edit-table` | `schema.Set` of each column, for `?edit=` rows 0 to 16, `-1`, and `first` |
| `read-form` | `schema.Set` into a new `mapof.Any`, then `Validate` |
| `edit-widget` | `form.SetURLValues` on each widget definition's data |
| `edit-registration` | `schema.SetURLValues` on each registration's data, a stand-in `secret` when none was posted, then `Validate` |

Each case runs inside the object and schema its builder would provide: the template's schema for Stream templates, the model's schema for every other builder, and each visible theme in turn for Domain templates. Steps nested in `as-modal`, `if`, `with-draft`, and the model `with-*` steps run in their sub-builder's context.

Each case posts four **scenarios**: `typical` values, `empty` strings, `hostile` input (markup, bad formats, over-long text), and `absent` (nothing posted). A `typical` value is what the field's own widget would post: a `date` or `datetime` widget posts a date whatever its schema type, and an enum posts its first value. A `typical` error is therefore a form its visitors cannot save, with one known exception: a `multiselect` fed by a lookup provider (`productIds`) posts a made-up value, because the suite has no provider. For each, the golden file records the error, every stored value that changed (read through BSON, as `type value`), and the Go type left at each posted path.

## Files

| File | Holds |
| --- | --- |
| `loader_test.go` | Template groups and the production loader |
| `contexts_test.go` | The object and schema each builder provides |
| `cases_test.go` | The step walker, and one reproduction per step kind |
| `values_test.go` | The four scenarios |
| `snapshot_test.go` | Results: BSON snapshots, diffs, and types |
| `formposts_test.go` | `TestFormPosts` and the golden files |
| `setdata_test.go` | `TestSetData`, which pins every `set-data` step |
| `emulation_test.go` | `TestEmulatedSources`, which detects changes to the reproduced code |
| `uploadmultiple_test.go` | `TestUploadMultiple_WidgetAndStepAgree`, which, in every template holding an `edit-attachments` step, links each `html-remote` element's `url` to an action on that template holding the step, and checks that a create form's URL is the parent's add naming an action its `create` includes, which is what lets the element reach the step before the Save and what adopts the staged files at the Save |
| `tagpaths_test.go` | `TestTagPaths_AreStrings`, which holds every `tagPaths` entry of every template to a string element of the schema its builder edits with, because a form value posted to a path the template does not declare is stored as a one-element array that reads back empty, and an entry that names no element is dead |
| `formbuttons_test.go` | `TestFormButtons_DeclareType`, which fails on any clickable `<button>` inside a `<form>` that declares no `type`, in `_embed/setup` and every template location that is checked out, because such a button submits the form |
| `fuzz_test.go` | `FuzzFormPosts` and `FuzzSetData` |
| `testdata/*.golden.json` | Form POSTs, one file per group, plus the source fingerprints |
| `testdata/*.setdata.golden.json` | `set-data` steps, one file per group |

Each golden file also has an `inventory`: every POST-reading step that is not pinned, and why.

## set-data

`TestSetData` pins every `set-data` step: in template actions, registration actions, `add` defaults, and widget `saveSteps` (in the Widget builder's context). Each step runs under `GET` (its `from-url`, `values`, and `defaults`) and `POST` (adding `from-form`), in five scenarios:

| Scenario | Request | `values` templates render as |
| --- | --- | --- |
| `literal` | nothing | the template run with no data |
| `typical`, `empty`, `hostile` | as for form POSTs | the same kind of text |
| `prefilled` | nothing | the template run with no data, against an object that already holds a value at every path the step writes |

`prefilled` is what shows whether `defaults` keep an existing value.

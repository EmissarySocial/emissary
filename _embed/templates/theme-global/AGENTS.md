# theme-global — Agent Notes

See [README.md](README.md) for what each stylesheet covers. Every rule here fails silently.

## Colors

- **Every dark-mode gray in [01-colors.css](stylesheet/01-colors.css) keeps green equal to blue (`G == B`).** The dark ramp is IBM warm gray, hue 0; a one-digit slip reads as a dirty background beside the next step, and no test checks it. Light mode is IBM neutral gray, which is intended.
- **`--white` and `--black` do not flip in dark mode.** Use them only on something that keeps its color in both schemes; page surfaces and their text use `--gray00` and `--gray100`.
- **`--button-primary-color` stays a literal `#ffffff`.** Some outside themes still redefine `--white` per scheme.
- **[01-more-colors.css](stylesheet/01-more-colors.css) is a second, neutral ramp.** Do not mix `--color-gray-*` and `--gray*` on one surface.
- **The reduced-motion reset in `02-accessibility.css` uses `0s`, not a tiny duration.** A non-zero `transition-duration` on `*` transitions every property of every element, which left stale colors on iOS Safari.

## JavaScript bundle

- **Every file in `javascript/` ends with a semicolon.** The bundle joins files with no separator, so `})()` followed by `(function` becomes a call that throws and stops every later script. `service/theme_javascript_bundle_test.go` checks it.

## Hyperscript

- **A `js` block in a `._hs` file ends at the first bare `end` token.** Hyperscript's tokenizer reads `/* */` as code, so use only `//` comments there, and do not name a variable or property `end`.
- **Every function in a top-level `js` block is global to the whole bundle.** Prefix it with its behavior's name (`listWidget…`); `showIf._hs` already declares `parse` and `split`.
- **A `def` that contains `wait` is async, and an `on` handler that calls it queues every later event behind it.** 0.9.93 cannot detach the wait, so `highlight._hs` does not wait at all.
- **`wait for animationend or 3s` parses but does not time out.** The timeout works only with an argument list: `wait for animationend(animationName) or 3s`.
- **`TabContainer` focuses the panel only on a click or key (`moveFocus`), not on `init` or a tap.** A modal keeps its own focus, and a tap does not open the keyboard. The flag is not named `focus`, which is a command.

## The `validator` behavior

- **`validatorCheck` never rejects, and only a 2xx JSON answer with `valid: true` draws a check mark.** Any other answer draws an X, so a stale check mark never survives a failed request. Only a JSON `message` or a Dome block sets the field's validation message, which stops the form submitting; a server error or a dropped request does not.
- **A validator that counts guesses is installed with `checkOn:'change'`** (BUG-006150). Without it the behavior checks on every keyup, and a typist would reach the Dome's block before finishing the word.

## The `list` widget

- **`list._hs` marks a repeat by `toLowerCase()`, matching `cleanList` in benpate/form.** Change both together.
- **The widget checks `minLength` in the browser.** On a short Array, `SetURLValues` logs at debug level and drops the field.
- **A list inside a hidden tab must not use `required`, `minLength`, or an item `pattern`.** The browser cannot focus an invalid control in a hidden panel, so Save fails with no message.
- **Rows are found from `me`, not by a document-wide query.** `listWidgetRowOf` refuses a row from a table around the widget.

## The `a11y` extension

- **`a11y.js` makes an element focusable and clicks it on Enter when it has `role="button"`, `role="link"`, or `role="tab"`, or when a click sends its htmx request.** Space clicks all of them but links. It asks htmx's own `getTriggerSpecs`, so `load`, `intersect`, and `click from:` elements are left out.
- **It never clicks a native `<button>` or `<a href>`, or an element with any other role.** The browser clicks the first two, and a `menuitem` gets its Enter from the `Menu` behavior, so a second click sends the request twice.
- **The key listener acts only on the focused element and only when `defaultPrevented` is false.** Enter in a field inside a clickable row does not open the row, and a widget with its own key handler calls `preventDefault` or `halt the event`.
- **An explicit `tabindex` is kept**, so `tabindex="-1"` takes a clickable element out of the tab order.
- **Prefer `<button type="button" class="button-plain">` to `role="button"`.** The listener sits on `document`, so an element inside a `popUp`, which stops `keydown` from bubbling, never gets its Enter. Keep the role only where a button is not allowed, such as a table row or a card that contains links.
- **Put the role on the element that sends the request, not on its wrapper.** A click on the wrapper does not reach its children, so the wrapper becomes a tab stop that does nothing. A wrapper that needs the hover color takes `.clickable`.

## Buttons inside widgets

- **The `list` and `upload-multiple` X and every `.split-button` part set their colors with `!important`.** qwerty-theme nests `&:hover` under a selector list that includes `#menu-bar button`, so its hover applies to every button with an ID's weight. The split button also holds its margins, joined corners, and padding, which theme-default's `#menu-bar button` sets.
- **The `upload-multiple` X is `.hover-show`, so it sets no `display`.** The utility's `display: initial` on hover would win; the `<i>` centers the glyph. The tile shows its X on `:focus-within`, and a browser test hovers the tile before clicking the X.

## `upload-multiple`

- **Every X is held (disabled) while any request from its zone is in flight.** The row and its Xs use `hx-sync="closest .upload-multiple:queue all"`, and htmx drops a queued request whose element the response removed. A release enables only buttons the script disabled.
- **The Save does not wait for an upload.** The queue is the zone's, not the form's.
- **`guardSubmit` stops the Save only when the count of saved tiles is outside the limits.** It shows its message in the status line and in `#htmx-response-message`, since the zone may sit in a hidden tab. Its wording copies `minimumMessage` and `maximumMessage` in `build/`; change both.
- **A staged tile's X does not lock at the minimum, and the widget's own requests ignore the limits.** The create form's Save enforces them.
- **`onAfterRequest` calls `applyLimits` after a delete.** A staged delete swaps in no content, so no `onLoad` runs.
- **Only the form's own request marks its zones busy, on `htmx:beforeSend`.** A request cancelled at `beforeRequest` fires no `afterRequest`, so a mark set there would stay.
- **A cancel triggers `htmx:abort` on the zone.** htmx keeps the `xhr` on the `hx-sync` element and aborts only the one on the element the event reaches.
- **The zone is the grid, and `.upload-multiple > .upload-multiple-tiles` is `display: contents`.** The step replaces the row on every change, and the plus tile after it must flow in after the last tile.
- **The plus needs its own `[hidden]` rule.** Its `display: flex` outranks normalize's.
- **A browser test waits for `data-upload-multiple-ready`.** The zone arrives with its row and is wired only after the swap settles.
- **An empty status line is `position: absolute`, not `display: none`.** A live region that is not rendered when its text arrives is not announced.

## `upload-single`

- **`.upload-single` reuses the `upload-multiple-*` tile, plus, X, preview, and status rules.** A change to one of them changes both widgets.
- **The tile's height is fixed, and the status line sits beside it.** The zone stays one height empty, loading, and full.
- **The file input is hidden by the stylesheet, not a `hidden` attribute.** benpate/form is used where this stylesheet is absent.
- **The input is the only state.** `upload-single.js` redraws from `input.files` and does not upload.
- **Each script's drop guard skips both kinds of zone.** Otherwise one widget refuses drops on the other.

## Sortable loads once per page

- **A template installs `sortContainer` instead of its own `<script src>`.** htmx re-runs a swapped-in `<script src>`, adding another copy of Sortable and its listeners. `loadSortable()` adds it once and fires `sortableReady`.
- **`sortContainer` takes no arguments.** Hyperscript throws when a behavior with parameters is installed without parentheses; options go in `data-sortable-handle` and `data-sortable-draggable`.
- **`upload-multiple`'s `withSortable` waits on the `load` of any Sortable `<script>` already on the page.** A template's own script fires no `sortableReady`.

## Modals and `show-if`

- **A modal's view-transition snapshots use `width` and `height` `100%` with `object-fit: none`.** The default stretches the text; `width: auto` slides it sideways in Safari.
- **During a modal swap, the window (background, outline, radius, shadow) is drawn by `#modal-frame` and then by `::view-transition-group(modal-window)`, never by the snapshots.** Otherwise each snapshot carries its own window: where the sizes differ, only the fading snapshot covers the group, so the window turns translucent and a second border fades in inside the first. Keep both in step with `#modal-window`.
- **`#modal-window` is stripped only by `html.modal-swap:active-view-transition`, and `modal-transition.js` sets `#modal-frame` behind it first.** The frame on which the old snapshot is taken is also shown on screen, so a window stripped without the frame blinks as the swap starts. `finished` settles a frame after the overlay is removed, so a strip held by the class alone blinks as the swap ends; the pseudo-class stops matching on time. The class keeps other view transitions from stripping a modal that has no frame.
- **`html:active-view-transition:has(#modal)` removes every `view-transition-name` but `#modal-window` and `#modal-header`.** A named page element is drawn above the modal's underlay. `body *` and `!important` stay, because other templates set names the global theme cannot list, many of them inline.
- **Keep `:active-view-transition` on that rule.** A `view-transition-name` makes its element a stacking context, so removing it whenever a modal is open restacks the page as the modal opens and closes. Safari is suspected of then painting an element in `.app-content` out of place.
- **`modal-transition.js` cancels the transition for the first modal opened over a page.** The page's names are still on in the old state.
- **The modal's Tab wrap counts every control that Tab can reach, not `[tabindex]`.** `a11y.js` adds a `tabindex` to some elements and native buttons have none, so counting the attribute locks the focus on one link.
- **The `<aside>` holds the element that opened the first modal, in its `modalOpener` property, and `closeModal` gives focus back to it.** The `#modal` is replaced on every swap, so it cannot hold the opener, and a modal that replaces another keeps the first opener. An opener that was replaced or hidden does not take focus back.
- **A `show-if` element is hidden by `02-forms.css` until `showIf` adds `.show-if-checked`.** The class is added before the check, so a check that throws leaves the field visible; `show me` cannot lift a stylesheet `display: none`.

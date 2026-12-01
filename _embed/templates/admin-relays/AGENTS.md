# admin-relays — Notes for AI Agents

See [README.md](README.md) for what each file does. These are the rules that are not visible in the markup.

## Every row is a record, and the catalog is synced into the records at startup

Catalog relays are `Relay` records with `IsCustom` FALSE, written by `service.Relay.SyncCatalog`, which `Domain.Start` runs after it syncs the domain's indexes. So the page lists records and nothing else, and every row opens its editor by ID. The sync never removes a custom relay, nor a relay that is switched on; a catalog relay the list dropped is removed at the first start after it is switched off. See `service/AGENTS.md` and RELAYS §1.3.

## A saved relay's inbox cannot be changed, and the model enforces it

The `add` form has an inbox field, and `/admin/relays/<id>/add` loads a saved relay into it, so a hand-made post there could otherwise move that relay to another inbox, where the Undo would then go. `Relay.SetString` refuses a different inbox on any saved record, which turns that post into a 400. Do not move `inboxUrl` back into `GetPointer`: rosetta falls back to the pointer when `SetString` refuses, which would undo the rule.

## The `if` picks the form, and the service enforces the rule

`edit` shows a catalog relay `view.html` and the switch alone, and a custom relay `edit.html`, the switch, the label, and Delete. That choice is only the form; the rule lives in `service.Relay`, so a hand-made request cannot get around it. `Save` marks every relay it creates custom, and only `SyncCatalog` writes a catalog relay. The flag has no setter, so no form can write it. `Save` labels every catalog relay by its host, whatever was posted, and `Delete` refuses a catalog relay. A catalog inbox typed into `add` is refused as a duplicate, inline in the form, because the sync already holds that inbox.

## The switch writes `isActive`, never `stateId`

`stateId` has no setter, so a form cannot write a state that the relay never sent. `isActive` is a virtual field: on moves `OFF` to `PENDING` and leaves any other state alone, and off always moves to `OFF`. The change in `stateId` is what makes `service.Relay.Save` send the Follow or the Undo (see RELAYS §1.1).

## The database sorts the table, and the refresh carries the sort

`index.html` reads the `sort` and `order` query values, checks `sort` with `in` against the fields a heading may sort by, and falls back to `sites`, descending, for anything else, so no request can sort by a field the page does not offer. Any `order` other than `desc` is ascending. It then asks `.Relays.All.By $sort`, adding `.Reverse` for `desc`, so MongoDB does the sorting. Columns sort by their stored values: blanks come first in ascending order, Registration sorts by its policy code, and Status by its `stateId` code, which does not group on and off (RELAYS §3.10).

Each heading is a `th` with `role="link"`, so it is clickable without looking like a link, and htmx swaps the sorted page into `main`, inheriting `hx-target`, `hx-swap`, and `hx-push-url` from the `thead`, so the URL keeps the sort across a reload. A heading needs no `tabindex` or `hx-trigger` of its own: htmx triggers a `th` on a click, and the `a11y` htmx extension that the theme's `page.html` loads on its `body` makes each `role="link"` element focusable and turns Enter into a click ([a11y.js](../theme-global/javascript/a11y.js)). The template logic inside each heading's `hx-get` uses backticks for its strings, because the minifier rewrites a double-quoted string inside an attribute value (see [../AGENTS.md](../AGENTS.md)).

The hidden `refreshPage` listener at the bottom of `index.html` asks for the page with the same `sort` and `order`. It must keep both in its URL, or saving a relay in the modal snaps the table back to the default order.

## The state icon in the table is not a control

The first cell of each row is an icon, a green check while the relay is switched on and a gray circle while it is off, and not a `<button>`, so a click on it opens the editor along with the rest of the row. The switch lives in the editor (RELAYS §5.10), and an interactive control inside a row that is itself a link would answer two clicks at once.

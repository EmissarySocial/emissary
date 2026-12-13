# EditorJS 2.31.7

The block editor used by [stream-article-editorjs](../../../stream-article-editorjs/editor.html), with the tools it registers. The editor loads every file from here, never from a CDN (BUG-005910).

Each file is the unmodified UMD build from its npm package, renamed only to carry the tool's version. Every tarball matched the registry's integrity hash on 2026-12-10, and every file was byte-identical to what jsdelivr served for `@latest` that day.

| File | npm package | Version | Source in the package | License |
| --- | --- | --- | --- | --- |
| [editorjs.umd.js](editorjs.umd.js) | `@editorjs/editorjs` | 2.31.7 | `dist/editorjs.umd.js` | Apache-2.0, [LICENSE](LICENSE), with bundled dependencies in [vendor.LICENSE.txt](vendor.LICENSE.txt) |
| [paragraph-2.11.9.umd.js](paragraph-2.11.9.umd.js) | `@editorjs/paragraph` | 2.11.9 | `dist/paragraph.umd.js` | MIT, [LICENSE-paragraph](LICENSE-paragraph) |
| [header-2.8.9.umd.js](header-2.8.9.umd.js) | `@editorjs/header` | 2.8.9 | `dist/header.umd.js` | MIT, [LICENSE-header](LICENSE-header) |
| [list-2.0.9.umd.js](list-2.0.9.umd.js) | `@editorjs/list` | 2.0.9 | `dist/editorjs-list.umd.js` | MIT, [LICENSE-list](LICENSE-list) |
| [image-2.10.3.umd.js](image-2.10.3.umd.js) | `@editorjs/image` | 2.10.3 | `dist/image.umd.js` | MIT, [LICENSE-image](LICENSE-image) |
| [code-2.9.4.umd.js](code-2.9.4.umd.js) | `@editorjs/code` | 2.9.4 | `dist/code.umd.js` | MIT, [LICENSE-code](LICENSE-code) |
| [quote-2.7.6.umd.js](quote-2.7.6.umd.js) | `@editorjs/quote` | 2.7.6 | `dist/quote.umd.js` | MIT, [LICENSE-quote](LICENSE-quote) |
| [table-2.4.6.umd.js](table-2.4.6.umd.js) | `@editorjs/table` | 2.4.6 | `dist/table.umd.js` | MIT, [LICENSE-table](LICENSE-table) |
| [color-picker-1.0.8.umd.js](color-picker-1.0.8.umd.js) | `editorjs-color-picker` | 1.0.8 | `dist/index.umd.js` | MIT, [LICENSE-color-picker](LICENSE-color-picker) |

## Updating

- **Give every changed file a new name.** Resources are cached for 30 days without an `ETag`, so a file replaced under the same name reaches browsers a month late. A new core version gets a new `editorjs-<version>/` folder; a new tool version gets a new file name.
- **Check the saved format before changing a tool.** The server renders `header`, `paragraph`, and `image` blocks with goeditorjs, and `list`, `code`, `quote`, and `table` with [tools/editorjs-blocks](../../../../../tools/editorjs-blocks/). `@editorjs/list` 2.0 changed its `items` from strings to objects, and the server's list renderer had to be rewritten.
- **Keep the load order in `editor.html`.** The core loads first and the color picker last, because its `onload` starts the editor once every tool is defined.

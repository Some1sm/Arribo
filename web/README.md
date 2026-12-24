# web/: the frontend (TypeScript, Solid 2, Vite)

```bash
npm ci
npm run dev        # Vite; /api is proxied to the Go server on localhost:3000, page aliases work
npm run typecheck
npm run lint
npm test           # Vitest
npm run build      # Vite build only; `node scripts/build_public.js` (repo root) makes the served folder
```

Read `node_modules/solid-js/skills/` before writing components: Solid 2 is not Solid 1.

## Where things live

| Path | Contents |
| --- | --- |
| `*.html` | One per page: `index`, `plan`, `dades`, `fonts`, `sobre`, and `facts` for stops and towns |
| `src/pages/<name>/` | The code of each page (the home page is `home`) |
| `src/map/` | Every map. The only code that imports Leaflet |
| `src/shared/` | API client (`api/`), strings (`i18n/`), storage and settings, dialogs and header (`ui/`), accessibility, stops, journeys |
| `src/styles/` | `core/`, `components/`, `screens/`, `dades/`, `plan/`, behind the entrypoints `base.css`, `index.css`, `dades.css`, `plan.css`, `facts.css`, and `line-facts.css` for the text under a line |
| `src/boot/` | The small script that runs before the first paint |
| `src/sw/` | The service worker |
| `public/` | Copied as is: icons and the web manifest |
| `test/` | Vitest tests |

No source file is longer than 500 lines: split it.

## Build and service worker

`node scripts/build_public.js [outDir]` (also `npm run build` in the repository root) writes the
folder the Go server serves, by default `public/` at the root. That folder is generated and ignored
by git: never edit it. It refuses a folder that holds anything else.

1. Vite builds every `web/*.html`; file names under `/assets/` carry a content hash, so there is
   nothing to version by hand.
2. `scripts/prerender.mjs` renders each page's Catalan shell into its HTML and adds
   `/assets/boot-<hash>.js`, which sets the theme and preloads the strings, map and line view (for a line, its first answers too, so the arrivals do not wait for the catalogue)
   before the first paint. It is a file because the CSP allows no inline script.
3. `vite.sw.config.ts` builds `src/sw/`; `build_public.js` puts the list of this build's files in
   front of it, names the cache after their hash, and writes `.br` and `.gz` copies.

The worker keeps the shell of one build in its own cache and the last catalogue and stop-search
answers for offline use (32 per endpoint, 24 hours). Live arrivals, fleet and planner answers are
never cached. A new version waits until the user accepts it. When the server answers 5xx (a restart),
the saved page or list is given if there is one.

Times and days of timetables and figures are Catalonia's, never the device's: `shared/catalanTime.ts`.

## Add a page

1. `web/<name>.html`: copy `fonts.html` (same `<head>`, `<!--app-->` in `<body>`,
   `<script type="module" src="/src/pages/<name>/main.ts">`).
2. `src/pages/<name>/main.ts`:

```ts
import '../../styles/base.css';
import { mountPage } from '../../shared/ui/mountPage';
import * as page from './Page';
mountPage(page);
```

3. `Page.tsx` exports `namespaces` (the i18n namespaces it uses) and the component as default.
4. The build prerenders every `src/pages/*/Page.tsx` in Node, so touch `window` and `document`
   only in `onSettled`, effects and handlers.
5. For an address without `.html`, add the route in the Go server, the alias in `vite.config.ts`
   and the path in `canonicalRoute` (`src/sw/worker.ts`).

## Pages the server writes

`/linia/…`, `/parada/…` and `/poble/…` arrive with their content in the HTML (OPERATIONS.md,
*Pages for lines, stops and towns*). The build leaves one frame per kind and language in
the hidden folder .pages of `public/` (`frames()` in `src/pages/prerender.tsx`, `writeFrames` in
`scripts/prerender.mjs`) and the server puts the text in it.

- `src/shared/address.ts` knows the addresses. Its `PAGE_WORDS` must say the same as `pageWords` in
  `app/pagetext.go` (a Go test compares them).
- The scripts take over that text, they do not write it again: `keepServed()` takes it out before
  Solid mounts and `served()` puts it back in its place. A line's page is the home page with the
  text under the live view (`LineFacts.tsx`); stops and towns are `src/pages/facts/`.
- `src/shared/savedPages.ts` keeps the pages of the favourites and the last ones opened (32, for 7
  days), for use without signal. `factsDay.ts` shows the right day of the saved timetable, and
  `SavedNote.tsx` says that there is no connection and when it was saved. Live times are never saved.

## Add a string

Strings are in `src/shared/i18n/dict/` in five namespaces (`common`, `main`, `dades`, `plan`,
`static`), one file per language: `ca.ts`, `es.ts`, `en.ts` (large ones are split into
`ca.part1.ts`, ...). Add the key to all three; Catalan is the reference, and a wrong key or a
missing placeholder does not compile.

```tsx
<h1>{t('sources.heroTitle')}</h1>
<span>{t('landing.linesMany', { n: lines() })}</span>
```

`t` and `lang` read a signal: call them in JSX, a memo or an effect compute, not once in the
component body, and not as the bare return value of a `<Show>` or `<For>` callback. Code outside
Solid listens to `LANG_EVENT` on `document`.

## Add a style

Put it in the slice it belongs to, or add a file and `@import` it from the entrypoint that loads it
(`base.css` for all pages; `index.css`, `dades.css`, `plan.css`, `facts.css` for one, `line-facts.css` with the text under a line). The order of the imports
is the cascade. Use the tokens of [UI_GUIDE.md](../UI_GUIDE.md); no `style` attributes unless the
value is only known at run time.

## Add a map or a map layer

Write it in `src/map/` behind a small typed interface (`types.ts`), starting from `createBaseMap`
(`base.ts`: tiles, theme, resizing). Pages load it with a dynamic `import()`, so Leaflet is only
fetched when a map is shown, and import `leaflet/dist/leaflet.css` in their `main.ts` before
`base.css`. Thousands of markers go on a canvas layer (`vehicleCanvas.ts`), not one element each.
If the start-up script should fetch the map ahead, list it in `scripts/prerender.mjs`.

## Data, storage and dialogs

```ts
const request = new LatestRequest();              // one per search box or board
const data = await request.json<T>(url);          // aborts the previous call; 15 s timeout (`timeoutMs`)
// catch: if (isAbortError(err)) return;
const lines = await fetchShared<T>('key', url, { ttlMs: 60000 });   // null on an HTTP error
onSettled(() => () => request.dispose());

store.write('key', entries, 20);                  // localStorage "arribo_store_v1:key", memory fallback
```

Response types go in `src/shared/api/<area>.ts`. Data that changes every few seconds (fleet
positions) stays out of signals and stores. Storage keys and formats are a contract with devices
that already hold them: do not change them. Also in `src/shared/`: `Dialog`, `showToast`,
`announceStatus`, `AppHeader`, `attachCombobox`, the formatters and the stop picker.

## Do not

- Call `fetch` or make an `AbortController` in a page: use `shared/api` (lint).
- Import Leaflet outside `src/map/` (lint).
- Read a possibly null accessor with `!` inside `<Show>`: its children can run once more after the
  value is gone. Use `held()` (`src/shared/ui/held.ts`).
- Use Solid's `lazy` directly: a file that does not arrive would stop every update of the page. Use
  `lazyView()`, and `loadModule()` for a map (`src/shared/ui/lazyView.tsx`).
- Add a dialog or something for later to what the home page loads first: on slow 4G each 10 kB is
  about 60 ms before the arrivals. The dialogs load when they are opened (`NoticesDialog.tsx` is a
  small example), and all of them 4 seconds after the page opens.
- Add inline scripts or load code from another host: the CSP blocks both.
- Edit anything in the generated `public/`.

## Tests

`test/*.test.ts(x)` with Vitest and jsdom. For a page, stub `fetch`, call `initI18n`, `render`, and
call `flush()` from `solid-js` before reading the DOM after a change (`test/pages.test.tsx`). Add
`// @vitest-environment node` for worker and build tests. Style rules are checked on the bundled
stylesheets (`test/cssRules.ts`); repository-wide rules on styles and sources are in the root
`test/`.

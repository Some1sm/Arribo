# web/: the new frontend (TypeScript + Solid 2 + Vite)

`npm ci`, then `npm run dev` (proxies `/api` to localhost:3000), `typecheck`, `lint`, `test`, `build`.
Read `node_modules/solid-js/skills/` before writing components: Solid 2 is not Solid 1.
`scripts/build_public.js <outDir>` (repo root) puts ported pages, old pages and the service worker together.
A page that no longer exists in `public/` (such as `/plan`) is served by the Go binary only from that output;
from a plain checkout use `npm run dev`.

## Add a page

A page is ported as soon as `web/<name>.html` exists. Copy `fonts.html` (same `<head>`, `<!--app-->` in
`<body>`, `<script type="module" src="/src/pages/<name>/main.ts">`), then:

```ts
// src/pages/<name>/main.ts
import '../../styles/base.css';
import { mountPage } from '../../shared/ui/mountPage';
import * as page from './Page';
mountPage(page);
```

`Page.tsx` exports `namespaces` (the i18n namespaces it uses) and the component as default. It is also
prerendered in Node at build time, so touch `window`/`document` only in `onSettled`, effects and handlers.
Delete the old page's files and tests in the same change that ports its tests here.

## Strings

```tsx
<h1>{t('sources.heroTitle')}</h1>
<span>{t('landing.linesMany', { n: lines() })}</span>
```

`t` and `lang` read a signal: call them in JSX, a memo or an effect compute, not once in the component
body, and not as the bare return value of a `<Show>`/`<For>` callback (wrap it in an element or use a
function). A wrong key or missing placeholder does not compile. New strings go in
`src/shared/i18n/dict/<ns>/{ca,es,en}.ts`, all three. `setLang` switches without reload; code outside
Solid listens to `LANG_EVENT` on `document`.

## API

```ts
const request = new LatestRequest();              // one per search box / board
const data = await request.json<T>(url);          // aborts the previous call; 15 s timeout
// catch: if (isAbortError(err)) return;
const lines = await fetchShared<T>('key', url, { ttlMs: 60000 });   // null on an HTTP error
onSettled(() => () => request.dispose());
```

Pages never call `fetch` themselves (lint). Put response types in `src/shared/api/<area>.ts`.
Fleet positions and other data that changes every few seconds stay out of signals and stores.

## Storage and settings

```ts
store.write('key', entries, 20);                   // localStorage "arribo_store_v1:key", memory fallback
cookies.getJSON('prefs', {});
const favs = createFavorites();                    // favs.toggleStop(id, name)
journeys.addRecent(from, to, 'fastest');
theme(); nerdMode(); reducedMotion();              // reactive; setTheme(...) etc. write
followSystemTheme();                               // home page only; returns the unsubscribe
connectivity.subscribe(({ offline, recovered }) => {});   // returns the unsubscribe
```

Keys and formats are the old ones: do not change them.

## Dialogs, toasts, chrome

```tsx
<Dialog class="modal-backdrop" id="stop-modal" open={open()} onClose={() => setOpen(false)} initialFocus="#x">
  <div class="modal-content">...</div>
</Dialog>
showToast(t('...'));                 announceStatus(t('...'), 'polite');
<SkipLink /> <AppHeader nav={<NavLink .../>} settings={{ idPrefix: 'btn-page', ... }} /> <AppFooter>...</AppFooter>
```

Also in `src/shared/`: `attachCombobox`, `ModalFocusManager.preserveFocus`, `bindAccessibleTooltip`,
`copyTextWithFeedback`, formatters (`format.ts`, `vehicles.ts`, `coords.ts`, `colors.ts`, `text.ts`),
`stops/NearbySection` and `stops/ZonePickerDialog`. The picker takes a `ZoneMapFactory`
(`stops/zoneMap.ts`), which `src/map/` implements: only `src/map/` imports Leaflet, loaded lazily.

## Tests

`test/*.test.ts(x)` with Vitest + jsdom. See `test/pages.test.tsx` for a page (stub `fetch`,
`initI18n`, `render`) and call `flush()` from `solid-js` before reading the DOM after a change.
Add `// @vitest-environment node` for worker or build tests. CSS in `src/styles/` must stay equal to
`public/css/` while old pages use it (`test/build.test.ts`): change both. The planner's styles are only here.

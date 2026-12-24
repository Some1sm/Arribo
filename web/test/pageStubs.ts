/** Pages as the server writes them, and the browser's cache of the saved ones. */
import { vi } from 'vitest';

export interface CacheStub {
  store: Map<string, Response>;
}

export function stubCaches(): CacheStub {
  const store = new Map<string, Response>();
  const path = (key: Request | string) => new URL(typeof key === 'string' ? key : key.url, 'https://arribo.test').pathname;
  vi.stubGlobal('caches', {
    open: async () => ({
      match: async (key: Request | string) => store.get(path(key))?.clone(),
      put: async (key: Request | string, value: Response) => void store.set(path(key), value),
      delete: async (key: Request | string) => store.delete(path(key)),
      keys: async () => [...store.keys()].map((k) => new Request(`https://arribo.test${k}`)),
    }),
  });
  return { store };
}

export const stopHtml = ({ day = '2026-12-24', lang = 'ca', slug = 'mataro/estacio', times = '08:00 08:30 23:50' } = {}) =>
  `<!DOCTYPE html><html><head><title>Mataró: horari</title></head><body><article id="facts" class="facts" data-kind="stop" data-slug="${slug}" data-lang="${lang}" data-days="${day}">
<h1>Mataró</h1><div id="facts-actions"></div><div id="facts-board"><p>server</p></div>
<div class="facts-dir" data-ref="renfe_rodalies:R1" data-toward="Blanes"><a href="/linia/rodalies/r1"><span class="facts-badge" style="background-color: rgb(1, 2, 3); color: rgb(255, 255, 255)">R1</span></a>
<div class="facts-times"><span>${times}</span></div></div></article></body></html>`;

export const lineHtml = ({ lang = 'ca', slug = 'moventis/c-10', days = '2026-12-24:weekday 2026-12-26:saturday' } = {}) =>
  `<!DOCTYPE html><html><head><title>C-10</title></head><body><article id="facts" class="facts" data-kind="line" data-slug="${slug}" data-lang="${lang}" data-days="${days}">
<p class="facts-note">Avui és vigília</p><div class="facts-dir">
<div class="facts-day is-today" data-day="weekday"><h4>Feiners <span class="facts-today">avui</span></h4><p class="facts-times"><span>08:00 08:30</span> <span>09:00</span></p><p class="facts-short">Avui acaben abans, a Blanes: 08:30</p></div>
<div class="facts-day" data-day="saturday"><h4>Dissabtes</h4><p class="facts-times"><span>10:00</span></p></div></div></article></body></html>`;

/** An answer of the server's pages. */
export const htmlReply = (html: string, url: string) =>
  ({ ok: true, status: 200, url: `https://arribo.test${url}`, headers: new Headers({ 'Content-Type': 'text/html' }), text: async () => html }) as Response;

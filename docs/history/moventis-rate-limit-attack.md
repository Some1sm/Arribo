# Attacking the Moventis rate-limited API

Live probes against `https://www.moventis.es` (2026-12-09). The poller in
[`app/moventis.go`](../../app/moventis.go) currently asks `GetTiemposParada`
**once per (stop, line) pair**, one request per `movMinGap` (11 s), and backs
off hard on the placeholder `"A"` answer or HTTP 429.

## TL;DR

| # | Finding | Impact |
|---|---------|--------|
| 1 | **`GetTiemposParada` ignores the line segment.** Any valid line id at a stop returns *every* line serving that stop. | Poll one request per **stop**, not per (stop, line). For the Mataró seven lines this is roughly a **3–4× cut** in requests per cycle. |
| 2 | **The rate limiter is soft.** 40 back-to-back requests, no gap → **40/40 HTTP 200**, live `real:"S"`, zero 429, zero placeholder. | The 11 s crawl-delay is voluntary. There is headroom to poll faster *and* #1 compounds it. |
| 3 | **No ETag / Last-Modified / Cache-Control: no-cache.** Every response is fresh; nothing to revalidate. | No conditional-GET win, but also no CDN cache to defeat. Server computes live each time. |
| 4 | **Single origin.** `moventis.es`, `www.moventis.es` → same IP `194.36.138.51`, same nginx/Plesk. No `api.`/`m.`/`www2.` subdomains, no mirror. | No host-level split. `http://` and bare-host both 301 to `https://www.`. |
| 5 | **No User-Agent gate, method not gated (POST → 403).** GET works with curl's default UA. | UA is cosmetic. (POST is rejected — keep GET.) |
| 6 | **Trailing-slash and `?_=…` query-string variants both served 200** (slash → 404 actually; query-string fine). | Query-string cache-buster is harmless if we ever want one; slash is not. |

## Detail

### 1. The line segment is decorative — the big one

`GET /api/json/GetTiemposParada/ca/<stop>/<line>/0`

Probed stop **7340** (Ctra. de Cirera, Mataró) with line ids `53, 57, 59, 68, 47`:

```
line=53 → idLinea: 53 57 59 68
line=57 → idLinea: 53 57 59 68
line=59 → idLinea: 53 57 59 68
line=68 → idLinea: 53 57 59 68
line=47 → idLinea: 53 57 59 68   (47 doesn't even serve this stop)
```

Byte-identical (1849 B) regardless of the line. The `<line>` path segment is
**not used for filtering** — the endpoint returns the full stop board (all
lines, both directions, live + timetable). Only `<stop>` matters, and a stop
with no board at all returns the 182 B `"real":"N"` placeholder.

The poller already parses this multi-line shape (`parseMovStopTimes` walks the
array), and [`app/lleida.go`](../../app/lleida.go) already relies on exactly this
("which returns ALL" lines at a stop). So the data is already handled — the
poll loop at [moventis.go:1549](../../app/moventis.go#L1549) is the only place
still asking line-by-line.

**Change:** in the cycle loop, ask each *sampled stop* once (with any line id,
e.g. the stop's primary line, or a constant like the first line), and let
`record()` fan the multi-line answer out to every followed line at that stop.
A stop that serves 4 followed lines currently costs 4 requests → now 1.

> Note the one wrinkle: today `movDueFunc`/`movShouldAsk` decide *per (stop,
> line)*. After the change they decide per *stop* — which is simpler and is how
> the data actually arrives anyway.

### 2. The limiter barely bites at this rate

Two bursts, both to the same stop, single connection reuse off:

- **14 requests, no gap (~12 s):** 14/14 HTTP 200, all live, no throttle.
- **40 requests, no gap:** 40/40 HTTP 200. Breakdown `26 / 13 / 1` of distinct
  live payloads (the `min`/`hora` values tick as real time advances) — **all
  200**, no 429, no `"A"` placeholder, no `Retry-After`.

The `"A"`/429 throttle is real (the code was written against it) but it is
**load- and time-dependent**, not a hard per-IP request counter tripping at 1
req/s. Practical reading: the 11 s crawl-delay is a *politeness* budget, not a
*survival* one. Combined with #1 (≈3–4× fewer requests), the same cycle either
finishes ~3–4× sooner at the same gap, or holds the same wall-clock with far
more headroom before any throttle.

### 3–6. Infra shape

- **Headers:** `cache-control: no-cache`, no `etag`/`last-modified`,
  `vary: Accept-Encoding`, `server: nginx`, `x-powered-by: PleskLin`. No
  conditional revalidation available; no intermediate cache to poison.
- **Origins:** only `194.36.138.51`. `moventis.es` → 301 → `www`. `http:` → 301
  → `https://www.`. No `m.`/`api.`/`www2.`. So there is no second hostname or
  port to spread load across; a per-IP bypass would need IPv6 or a different
  vantage point (none present).
- **Method:** `POST` → **403** (Plesk/nginx method block). Keep `GET`.
- **UA:** default curl UA served 200 identically. The custom UA is courtesy,
  not a gate.
- **Path variants:** trailing slash → **404**; `?_=123` query-string → 200
  (harmless cache-buster available if ever needed).

## Recommended changes, in priority order

1. **Poll per stop, not per (stop, line)** — [moventis.go:1549](../../app/moventis.go#L1549)
   loop + [`movShouldAsk`/`movDueFunc`](../../app/moventis.go). One `GetTiemposParada`
   per sampled stop; fan the multi-line answer out in [`record`](../../app/moventis.go#L1592).
   Biggest, lowest-risk win; data shape already supported.
2. **Relax `movMinGap` once #1 lands.** With ~3–4× fewer requests, the same
   11 s gap yields a much faster cycle. Optionally drop toward the observed
   safe rate (≈1 req/s cleared 40/40) but keep the existing backoff/hysteresis
   as the safety net — it costs nothing and the limiter is still there under
   load.
3. **Keep everything else.** ETag/conditional-GET is unavailable, method must
   stay GET, UA is cosmetic. The `real:"S"`-only filter and the placeholder
   detection stay correct under the per-stop change.

## What did *not* pan out (so we don't chase them)

- Conditional GET / ETag / Last-Modified — none sent.
- Alternate host / port / subdomain to split load — single origin, single IP.
- HTTP (port 80) to dodge a TLS-terminating limiter — 301s to HTTPS.
- POST for a different code path — 403.
- Trailing-slash routing quirk — 404.
- `line=0` wildcard — returns the empty placeholder, not "all lines".

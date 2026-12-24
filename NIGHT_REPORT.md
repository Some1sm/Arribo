# Night 4: pages people can find, share and use without signal

**Safe to put live, all of it, after a look at the preview.** Branch `be-found`, on top of `live` (it includes nights 1, 2 and 3). Nothing was pushed to `main` or `dev`, and the server was only read.

## 1. Targets

| What | Before | Now | Target |
| --- | --- | --- | --- |
| Pages a search engine can find | 5 | **18,841, each in three languages:** 1,503 lines, 16,436 stops, 902 towns | met |
| `/robots.txt`, `/sitemap.xml`, `/favicon.ico` | 404 | correct | met |
| A line's address | `/?line=moventis:C-10`, with the home page's text | `/linia/moventis/c-10`, with its own title, text and preview picture. Old links go on working | met |
| Going back to a page | loads again | instant | met |
| Favourites without signal | nothing | today's timetable, "timetable only", and when it was saved | met |
| First visit on slow 4G, L3's arrivals show | 1.88 s today, measured the same way | **1.82 s** | no slower, met |
| Time to make a page | – | half in under 17 ms (lines) or 2 ms (stops and towns); slowest 73 ms | under 50 ms: **missed by about 5 pages** of 2,700 tried, metro lines and the largest stations |

Other first visits: the C-10, 2.21 s (before 2.42). The home page, 2.05 s (before 2.03; the runs of each vary by about that much). An old `?line=` link, 0.08 s slower, because it leads to the new address.

## 2. What you will notice

- **Every line, stop and town has a page to share.** With the timetable written in it, so it reads well without JavaScript too. A line in WhatsApp shows its code, colour and shape.
- **"Which buses are there in my town?"** has an answer: `/pobles`, the search and the lines lead to it.
- **At a stop:** the next departures large and first, all lines together, and buttons to walk there, plan, save it, and print its QR code.
- **No signal, or one that hangs:** favourites and the last lines and stops opened show the timetable and say so. It updates by itself when the signal comes back.
- **Your three bugs are fixed:** the old route staying on the map, the sideways icons, and "1 min" for a bus that was far away. The last one was a trip of the timetable that no bus was doing. Now it says "No el veiem" instead of minutes, and the next bus is one that is really there.

![A line, a stop, a town, and a stop without signal](docs/history/be-found/pages.jpg)

## 3. Checks

- **All green on the last commit:** gofmt, vet, 1,612 Go tests with the race check, 27 Node suites, 1,032 web tests, types, lint, docs, build.
- **One old test failed once and passed in the next runs** (`TestSSEHeartbeatPreserves…`). It is work for night 5.
- **10,000 page visits send no request to any operator:** there is a test for it.
- **Old and new server compared** on 13,500 requests, with feeds, without, with failures and empty. The differences are the intended ones: page files, the lines' addresses, "not seen", and the C-10-like stops that now have a timetable.
- **In a real browser:** the five main pages and the new ones, phone and computer, light and dark; only with the keyboard and through the accessibility tree; with no signal and with a signal that hangs. 323 QR codes were read by another program.
- **Memory:** 146 MB, before 128, after the same visits. 191 MB at most, of 600.
- **Reviewed by fresh eyes:** 19 findings. The worst, fixed: many stops of Sagalés, Moventis and the Vallès showed the timetable of the other direction, or none.
- **Not verified:** how Google, WhatsApp and real phones see it, since it is not public yet.

## 4. What you have to decide or do

1. **All visitors share one limit on the live site today.** 120 requests a minute and 8 live connections, for everyone together, because the app sees only the tunnel's address. This branch fixes it. To fix it now, add `TRUSTED_PROXIES=172.16.0.0/12,192.168.0.0/16` to the server's `.env` and restart.
2. **After it is live,** give `https://arribo.cat/sitemap.xml` to Google Search Console and Bing. Until then few pages will be found.
3. **The three bug fixes can go alone,** before the rest: `git push origin map-selection-fix:main`.

**Known limits:** "No el veiem" does not exist for Moventis, Sagalés, TMB, Girona, Lleida and Reus, whose times come without a trip number. Some stops of Sagalés (242 of 1,020) and the Vallès (57 of 222), and 29 directions of their lines and Moventis', have no published timetable, and their page says so.

## 5. Try it, put it live, go back

- **Try here:** `cd /home/some1sm/arribo-night/be-found && nix develop -c arribo-dev`, then `http://localhost:3000/linia/moventis/c-10`, `/parada/mataro/estacio` and `/poble/mataro`.
- **Preview:** `git push origin be-found:dev`. **Live:** `git push origin be-found:main`. It includes nights 1, 2 and 3.
- **Go back,** on the server: `docker tag arribo-arribo:previous arribo-arribo:latest && docker compose up -d`. The new addresses would stop working.

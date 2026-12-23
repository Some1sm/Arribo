# Public transport lines we neither show nor explain (23 December 2026)

What was compared: every route list we import, against `/api/lines`; the datasets the national access point (NAP) has for Catalonia; and by hand the kinds that are easy to miss. To repeat the comparison, see *Running it again* at the end.

**The catalogue compared** is the preview server's answer of 23 December, completed with [the tracking inventory](../../tracking/lines.json) (production, 22 December) for the providers it did not have. The timetables are copies imported on 22 December, and files downloaded on 23 December.

## What was done (23 December 2026)

- **1** Sarbus is read from the ATM's file (`app/moventisnap.go`); the lines that file lacks are back on moventis.es' own timetable. That same morning the ATM's file lost Sant Cugat's lines too: see [14-labels](14-labels/README.md).
- **2** L63, L67 and L68 are listed: a code that only matches with an L added must share its stops too (`app/busdedup.go`).
- **3** Renfe: see [DATA_SOURCES](../../DATA_SOURCES.md).
- **4** L57A and L61A are in `atm_urban`. L51A is not: no file has it.
- **5** Ouigo is not added: its file needs the key, so nobody has looked inside it.
- *Listed twice*: both pairs now give one line, the town's.
- *The seven that cannot be opened*: a line without a trip between two stops is not listed (`app/rideable.go`). The Núria rack railway does run; it will be listed when FGC's file has its trips.

## Summary

In order of usefulness:

| # | What | Group | Source | Key |
| --- | --- | --- | --- | --- |
| 1 | Sant Cugat and Valldoreix lines that production is about to lose | add | NAP 2059, route ids `SAB_*` | yes, the one we use |
| 2 | Generalitat buses L63, L67 and L68 | add | already in `gencat_bus`; a code fix | no |
| 3 | Renfe Avant, Regional, AVE, Euromed and Intercity trains | add | Renfe `Fichero_AV_LD` | no |
| 4 | Soler i Sauret L57A, L61A and L51A | add | NAP 2059, `SSI_649`, `SSI_650`; L51A not found in a file | yes, the one we use |
| 5 | Ouigo | add | NAP dataset 1515 | yes |

Also urgent, but not a missing line: **all 17 Terrassa (TMESA) lines have had no departures since 11 May 2026**, because the only file we found ends on 10 May.

## Add

### 1. Sant Cugat and Valldoreix (Sarbus, La Vallesana)

NAP dataset 1383 (file 1581, our `moventis_sarbus`) was replaced on 22 December 2026. It now holds 13 routes, all in L'Hospitalet and the AMB, which we already list under `amb`. Production still has the old copy (57 lines). A fresh import has none of them: the interurban ones survive as Generalitat lines, but these have no twin:

`L1 L2A L2B L2C L3 L4 L5 L7A L7B L7C L8 L9 L10 L11 R9 PR`, the on-demand `TAD LP` and `TAD CT`, `Línia V1 V2 V3 V4.1 V4.2`, `TAD CB` and `.B4` (twin of `B4`).

They are all in NAP 2059 (ATM/T-mobilitat), which `atm_urban` already downloads: 28 routes with ids beginning `SAB_` (for example `SAB_24` is L1, `SAB_343` L7A, `SAB_362` R9, `SAB_393` TAD LP). Adding `SAB_` to a route filter in `app/cataloniaurban.go` brings them in. Licence: the [NAP licence](https://nap.transportes.gob.es/licencia-datos).

`moventis_valles` keeps only CV1–CV5 while the NAP feeds are on, and neither catalogue has those five. Whether they still run was not checked.

### 2. L63, L67 and L68 are hidden as if they were TMB's

`gencatNormCodeCandidates` in `app/agency.go` treats `L63` as `63`, so three Generalitat lines are dropped as duplicates of TMB buses they have nothing to do with (stop overlap 0.25–0.37):

| Route | Code | Company | Line | Hidden as |
| --- | --- | --- | --- | --- |
| `L1081` | L63 | Soler i Sauret | Barcelona (Francesc Macià) – el Palau, by motorway | TMB 63 |
| `L0085` | L67 | TGO | Castellbisbal – Barcelona | TMB 67 |
| `L1095` | L68 | Soler i Sauret | Barcelona – Martorell | TMB 68 |

The data is already imported (`gencat_bus`); no new source is needed.

### 3. Renfe trains that are not Rodalies

None is listed. Source: `https://ssl.renfe.com/gtransit/Fichero_AV_LD/google_transit.zip`, no key, CC BY 4.0, no shapes. With trips in the week of 23 December:

- **Avant**: Barcelona–Lleida, Camp de Tarragona, Girona and Figueres, plus the *Avant Exp* Barcelona–Tortosa. Commuters use these; add them first.
- **Regional**: 147 of the 220 weekly trips at the same station and time are already in the Rodalies file (R11–R17). The other 73 include trains to València, Tortosa, Zaragoza and Cerbère. They were matched by time, not by train number, so some are probably the same trains.
- **AVE** (also to Marseille and Lyon), **Euromed** and **Intercity**.

Importing needs care: the file has one route per origin and destination, and the Regional trains we already show must not appear twice. No Avlo trip was seen. iryo has no dataset on the NAP list.

### 4. Soler i Sauret motorway buses

The AMB's live data has buses with these codes:

- **L57A**, Barcelona (Francesc Macià) – Avinyonet by motorway: `SSI_649` in NAP 2059, 38 trips. The Generalitat file has L57 and L57M, not this.
- **L61A**, Barcelona – Sant Vicenç dels Horts by motorway: `SSI_650`, 3 trips.
- **L51A**, Barcelona – Sant Feliu direct: on [the company's page](https://solerisauret.com/linies/corredor-sant-feliu-de-llobregat-l51a/), in no file we found. It may be shown as a variant of L51 (`gencat_bus` L1076).

### 5. Ouigo

NAP dataset 1515: 11 routes, 65 trips. It needs a NAP key; it was not downloaded.

### To check before adding

- **Vic urban buses**, NAP 1631: 15 routes, valid from 1 December 2026. We list the Sagalés `L-1`…`L-7`. The new network may have lines we lack.
- **Mataró**, NAP 972: 18 routes, among them school and special services, against our 8.
- **Barcelona Bus Turístic**: not in TMB's timetable. TMB draws it with positions on its own page (see [DATA_SOURCES](../../DATA_SOURCES.md)).
- **Santa Cova funicular** (Montserrat, FGC): not in the FGC timetable.

## Same as one we have

- `gencat_bus`: 290 routes are hidden as duplicates of an operator's line (Sagalés, Moventis Sarfa, AMB and others). 230 of them share at least half of their stops with the line that stands for them. The other 60 were matched by code to Moventis lines (Sarbus, Lleida, Costa); among them `L0271`, `L0755` and `L0756` are Moventis Lleida lines, and `L1547` is probably Moventis Costa (not verified).
- `sagales` 808 and 849 are Moventis 808 and 849.
- `atm_urban` `TDB-*` and `TRD-L1`, `TRD-L2` are Tordera's and Torredembarra's own lines under their new ids.
- NAP 1536 (*Autobuses y trenes en Cataluña*, 2,440 routes) and 1535 (1,602) are the Generalitat's combined files. Not downloaded; worth a look with a key, mainly for what 2059 lacks.
- NAP 1638, 1641, 1642, 1671–1674 (Sagalés), 1639 (BusManresa), 1640 (Transgran), 1523 and 1524 (Masats, TGO): their lines are listed through sagales.com, the AMB or the Generalitat. Compared by company, not route by route.
- Rail replacement buses: Renfe files them under R3, so they are part of the R3 line.
- Cerbère–Portbou is covered by Renfe regional trains, and la Tor de Querol by R3. SNCF's TER timetable was not checked.

### Listed twice

Found by comparing the stops of listed lines of different providers (within about 150 m, 80% both ways):

- `atm_urban` `BIS-L1` (la Bisbal del Penedès) and `gencat_bus` `L1865` (la Bisbal – El Vendrell): 94% / 100%.
- `atm_urban` `BAN-L053` (Banyoles) and `gencat_bus` `L1423`: 94% / 100%.

## AMB live codes with no line of ours

| Code | What it is |
| --- | --- |
| L63 | Generalitat L1081, hidden (above) |
| L57A, L51A | Soler i Sauret (above) |
| 1316 1318 1330 1339 1341 | No line code in any source. 1339 is an AMB bus's vehicle number and 1318 a Sagalés one, so these are probably vehicle numbers sent as the line (inference) |
| 446, LV, VDX1, VDX3 | Not identified. `446` is only an internal Sagalés route id (e12) |
| 618 | Sagalés 618, Barcelona – Calella – Pineda. Listed; AMB matching does not look at Sagalés |
| 648 | Sarbus 648, Montcada – UAB (`gencat_bus` L0512) |
| 86 | Vehicles seen in Horta, Barcelona: not AMB L86 nor Sarfa 86 by place. Probably a neighbourhood line there (not verified) |
| e1 | Sarbus e1, Barcelona – Sabadell – Castellar (`gencat_bus` L1587), not the other two `e1` |
| e17 | `gencat_bus` L1724, Barcelona – Vallirana. Listed |

`RTA` and `RVE` also appear and are unknown.

## Lines we list that do not work

### The seven that cannot be opened

| Line | Why |
| --- | --- |
| `fgc:L1` (Núria rack railway), `fgc:BusBV` (replacement bus) | In `routes.txt` with no trips |
| Sabadell `N1`, `N4`, `SEM`, `F15` | In `routes.txt` with no trips |
| Moventis TCC `SL5` (Sitges school service) | Its 5 trips have one stop each: an error in the NAP file (17 December 2026 – 17 March 2027) |

### No departures in the 7 days from 23 December

- `tmesa_terrassa`: all 17 (the file expired).
- `gencat_bus`: L0019 L0380 L0670 L0746 L1626 L0491 L0177 L0074 L0699 L1947 L1669 L1621 L1647 L1742 L1815 L1817 L1826 L1722 L0402 L0410 L0531.
- `amb`: VB4 ESC PF2 PR5. `atm_urban`: ARAN-Arro, ARAN-Arros, EMP-Groga, LIO-395, SUR-Vac.
- `moventis_sarfa` 32 and 53; `moventis_costa` L4M and L5PALAFOLL; `moventis_tcc` SL5; `renfe_rodalies` R7.

The week includes Christmas, so school and working-day lines are expected among these.

### Timetables about to end

AMB on 27 December 2026; EMT Tarragona between 26 and 31 December; the NAP copy of TMB on 25 December (we read TMB's own API).

### Direction names

Not checked: the catalogue answer carries directions for few providers.

## Ended, out of season, not public transport

| Line | Group | Note |
| --- | --- | --- |
| Sant Joan funicular (Montserrat) | ended, for now | Closed until further notice for fire risk (FGC, July 2026) |
| Gelida funicular | ended, for now | Closed for works, due summer 2027; `gencat_bus` L1567 is its bus |
| Huesca–Lleida and Huesca–Barcelona (NAP 1399, 1400) | ended | Expired in 2024, marked obsolete |
| 18 ATM route ids of November not in December's Generalitat file (`GEN_0159 0229 0370 0552 0604 0837 1138 1150 1545 1604 1624 1644 1645 1695 1775 1820 1874 1879`) | out of season, probably | Seasonal or renumbered; not verified one by one. 1775 is Girona airport – Palafrugell, 1645 the Bus del Parc |
| Teisa `L002 L041 L057 L068 L104 L056 L080 L078 L031` | same, probably | Their towns are all covered by Generalitat lines; not verified |
| Trenet turístic de Sitges (`TCC_358`) | not public transport | Tourist train |
| Tibidabo Cuca de Llum, Montjuïc cable car, the port aerial tramway, Aeri de Montserrat | not public transport | Tourist or private; no data |
| Golondrinas, Costa Brava cruises, Ebro river ferries | not public transport | No data |
| Baleària (NAP 1326) | not public transport | Ferries to the Balearics |
| Flight slots (NAP 920) | not public transport | |
| TMB `M2` special and `997` | not public transport | Replacement and internal services |

## Already complete

- Night buses, airport buses (A1, A2, L99, N17, N18, PR1, TMB 46 and L9S, Sagalés 602–613, Reus L50) and on-demand services (Generalitat TAD / Clic.cat) are listed.
- Rack railway and funiculars listed: MM, FV, L1 Núria (cannot be opened), TMB's Montjuïc funicular, TCC's.
- New in 2026 and listed: 619 (Malgrat – Can Ruti – Barcelona), 502 (Guissona – Cervera), Mediona – Sant Sadurní, AMB B31 and B32. Barcelona's announced express lines are in no TMB file yet; whether they started was not verified.
- AMB, TMB, TRAM, FGC, Girona, Reus, EMT Tarragona, Rubí, Sabadell, the other Moventis feeds and Rodalies: every route with trips in Catalonia is listed.

## NAP datasets for Catalonia

44 datasets; every download needs a key or login, and none was tried. We import 1383, 1378, 1379, 1380, 1381, 1382, 1372, 1517, 1396, 974, 1163, 1373, 1295, 1128, 1129 and 929. Those we do not are named above, plus 1630 (Autocorb, 8 routes), 1522 (Eixbus), 1745 (Montferri, 24), 1525 (Cots Alsina, 96, valid 2023–2030), 932 (ALSA, national, 1,790), 1743 (Aragón, into Lleida), 1127 (TMB) and 897 (Renfe, the same trains as `Fichero_AV_LD`). The routes of 1630, 1522, 1745, 1525, 932 and 1743 were not compared.

The Generalitat's open data portal has nothing new: FGC links and an interurban timetable file from 2017. T-mobilitat's open data is real time only.

## Not downloaded

`territori.gencat.cat` disallows robots entirely and `www.ambmobilitat.cat` disallows `/OpenData/`, so the Generalitat and AMB timetables were read from copies the server had already imported. The server itself downloads from both every day: worth knowing.

## Running it again

```bash
node scripts/catalogue_gaps.js --url http://127.0.0.1:3000 \
  --source gencat_bus=data/gtfs/gencat_bus.db --source fgc=fgc.zip --source renfe_ld=av.zip
```

A source is `<provider>=<GTFS zip, folder, imported .db or .json list>`. It prints the routes that are neither listed nor in [13-missing-lines.explained.json](13-missing-lines.explained.json), the explanations that match nothing any more, and listed lines with no departures for 7 days; it exits 1 when something is new. The preview server has no Sagalés or Moventis catalogue, so compare against a server that has every provider you pass.

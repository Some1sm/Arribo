# Area C: Tarragona, Lleida, Ebre, Aran/Pyrenees, Penedes, Garraf, Anoia (checked 23 Dec 2026)

DB = imported files of 22 Dec in the imported timetables, .

Sources:
- EMT1 = https://www.emtanemambtu.com/noticies/nova-xarxa-dautobusos (new network from 22 Dec 2026)
- EMT2 = http://emtanemambtu.cat/about/nova-xarxa (same date)

## 1. Wrong labels

| id | provider | shown now | should be | kind | evidence | sure or likely | how to fix |
|---|---|---|---|---|---|---|---|
| 21, 23 | emt_tarragona | two lines 21, 23 | ended 22 Dec; merged into L20 | ended | EMT1 "Fusio de les linies actuals L21+L23" | sure | new feed; else override to hide |
| 30 | emt_tarragona | line 30 La Canonja - Tarragona | ended; merged into 3 | ended | EMT1 "Fusio de les linies actuals L3+L30" | sure | same |
| 5 | emt_tarragona | St. Salvador - Tarragona | Battestini - Sant Salvador | name | EMT1 | sure | new feed or override |
| 85 | emt_tarragona | St. Salvador - Tarragona (same as 5) | Battestini - St. Salvador (route now via Hospital/CAP) | name | EMT1. Both new headings are alike; 5 serves the west of Sant Salvador and Joan XXIII, 85 is the neighbourhood's main line | sure (official), still near-identical | override with the difference |
| 13 | emt_tarragona | Entrepins - Passeig de les Palmeres | Entrepins - Estacio | name | EMT1 | sure | new feed |
| 34 | emt_tarragona | Colom - La Floresta - Les Gavarres | Colom - Torreforta - La Floresta - Les Gavarres | name | EMT1 | sure | new feed |
| 54 | emt_tarragona | Bonavista - Pere Martell - Coop. Tarraco | Bonavista - Pl. Imperial Tarraco - Coop. Tarraco | name | EMT1 | sure | new feed |
| 55 | emt_tarragona | Zona Tarragona - Mas Pastor | Estacio - St. Pere i St. Pau - Mas Pastor | name | EMT1 | sure | new feed |
| 72, 73 | emt_tarragona | Pl.Imp.Tarraco - La Granja - Bonavista / - Boscos | ...Torreforta - Bonavista - Les Gavarres - La Floresta / ...Boscos - La Mora | name | EMT1 | sure | new feed |
| VAL-L1, VAL-L1diss, VAL-L2, VAL-L2diss, VAL-L2p | atm_urban | company "VallsBus - Forbus" | HIFE since 2 May 2026 | company | https://www.valls.cat/la-ciutat/noticies/8057-hife-assumeix-el-bus-urba-de-valls-amb-nous-vehicles-hibrids-i-sense-canvis-en-el-servei | sure | companyAliases: "vallsbus"/"forbus" -> HIFE |
| same 5 | atm_urban | badges VAL-L1, VAL-L1diss... as 5 lines | 2 lines, L1 and L2 (+ poligon extension); Saturday is not a line | code/duplicate | same page: "L1, L2 and the extension to the polygon" | sure | badge L1/L2, merge day variants |
| L2170-L2175 | gencat_bus | badge "Clic.cat" x6 | TA1-TA6 (the name starts with it) | code | DB gencat_bus long_name "TA2 Arnes - Horta..."; not checked on HIFE's page | likely | rule: Clic.cat + name starting "TAn " -> badge TAn, strip from name |
| L1536, L1537 | gencat_bus | badge L1536/L1537, name "NL1.../NL2..." | NL1, NL2 | code | DB gencat_bus long_name | likely | rule: leading "NLn " -> badge |
| L2209 | gencat_bus | badge L2209 Cubelles - Vilanova - Barcelona | e15.3 | code | https://www.busgarraf.cat/ lists "e.15.3 Cubelles - Vilanova i la Geltru - Barcelona"; DB L2209 ends at Gran Via | likely | one override |
| 16 lines (L0129, L0140, L1045, L1781, L2209, L1049...) | gencat_bus | company "Cintoi Bus" | BusGarraf (Cintoi Bus SL is the legal name; Plana group) | company | https://www.busgarraf.cat/ footer and line list | likely | alias "cintoi" -> "BusGarraf (Cintoi Bus)" |
| about 100 lines "Alsina Graells" (e.g. L1948 Urba de Tarrega) | gencat_bus, atm_urban | Alsina Graells | ALSA (Alsina Graells is its subsidiary); ARAN-Bos-Bau already says ALSA | company | https://www.tarrega.cat/promocioeconomica-governacio/noticies/bus-urba (29 Jul 2024): ALSA runs the urban bus since 2013 | likely | alias -> "ALSA (Alsina Graells)" |
| 7 | moventis_lleida | Costa Mangraners-Av. Sant Pere | Costa Magraners - Av. Sant Pere (misspelling) | name | https://www.moventis.es/es/zonas/lleida ; N1 in the same file writes "Magraners" | sure | one override |
| 6, 16, BT | moventis_lleida | Agronoms; Jardi; Turistic | Agronoms, Jardi, Turistic with accents (Agrònoms, Jardí, Turístic) | name | spelling; https://ca.wikipedia.org/wiki/Autobusos_de_Lleida uses "Agrònoms" | sure | override |
| N1 | moventis_lleida | name "N1 Magraners-Seca-Balafia" | drop the repeated "N1" | name | lines.tsv | sure | rule: strip leading own code |
| BAL-L1-L4, BAL-L2-L3 | atm_urban | badge BAL-..., "Urb. Balaguer Ruta Principal Linea 1 Y 4" | badge L1-L4 / L2-L3, "Balaguer - Línies 1 i 4" (Catalan) | code/name | DB atm_urban; "Linea ... Y" is Spanish, "Urb." reads as urbanisation | likely | town-prefix rule + name override |
| AND-Llei-Andor + AND-And-Lleida; AND-Bcn-Andor + AND-And-Bcn I | atm_urban | 4 lines | 2 lines, one direction each; badges are file ids | duplicate/code | DB atm_urban: each pair is named as opposite directions; Barcelona pair has mirrored ends, Lleida pair runs shorter trips (La Farga de Moles, Ponts) | likely | one override per pair |
| ARAN-Bos-Bau + ARAN-Bau-Bos; MON-CAS - MRG + MON-MRG - CAS | atm_urban | 2 lines each | 1 line each (both directions) | duplicate | DB mirrored ends | likely (sure for MON) | same pair rule |
| VHI-* (4 ids) | atm_urban | 4 lines by direction and day | 1 line L'Almadrava - L'Hospitalet - Vandellos | duplicate/code | DB names differ only by direction and day | likely | merge rule |
| SSDA L1 | moventis_tcc | badge "SSDA L1" | "Bus urbà" / L1 | code | town leaflet https://www.moventis.es/sites/moventis/files/line/files/bus_urba_ssda_triptic-mapa-carrers_2022_ok_1_02.pdf says "BUS URBÀ Sant Sadurní" (2022) | likely | override |

Checked and CORRECT (no change): 902 is HIFE (https://www.hife.es/en/banner/hife-strengthens-the-beguesgavaolesa-902), and no other HIFE line in gencat_bus looked out of area. Sitges SL1-SL3 are the codes Moventis uses (https://www.moventis.es/ca/Subzones/urba-sitges). Vilanova L68/L72 match the town page. Lleida's lines 1-10, 20, 70 match Wikipedia; the Lleida express codes e1-e6 are present. L1948, LC1, LC2 are listed. L0820/L1738 both "L68" come from the Generalitat's own names (two routes, one public number): not a fault proven. L2e twice (El Vendrell) are two school variants.

## 2. Missing lines

| code | name, ends | company | runs when | evidence | timetable file | sure or likely |
|---|---|---|---|---|---|---|
| L20 | Tarragona, merger of 21+23 (station - Joan XXIII) | EMT Tarragona | daily, from 22 Dec 2026 | EMT1, EMT2 | not in emt_tarragona.db (old network, calendar to 31 Dec); official PDF l20 linked in EMT1 | sure |
| L16 | Pl. Imperial Tarraco - Platja de l'Arrabassada | EMT Tarragona | summer only (timetables from 1 June) | EMT1 | none in db | sure |
| L25 | Vilanova i la Geltru, Poligon Masia d'en Notari (round trip) | Plana group | weekdays | https://www.vilanova.cat/mobilitat/bus_urba | no L25 route; gencat L0820 has short trips to the estate that may be it (not verified) | sure it is listed by the town |
| (Aran internal bus) | Baqueira - Salardu - Arties - Vielha - Bossost - Les - Pontaut | ALSA | daily, about hourly; extra trips in ski season | https://www.visitvaldaran.com/en/discover-val-daran/moving-in-the-valley/ and its PDF /wp-content/uploads/2023/12/Horaris-Bus-Intern-2023.pdf | none: no stop named Baqueira, Salardu or Arties in gencat_bus or atm_urban (only L0092 reaches Pont de Rei) | likely (timetable dated 2023) |

The Aran one is the biggest gap found: the valley's main bus. ARAN-* shown today are only school and village runs.

## 3. Patterns

1. EMT Tarragona changed network on 22 Dec and the site still shows the old one: 3 ended lines (21, 23, 30), 1 missing (20), about 9 wrong names, stops and times outdated. Rule: re-import; the drift check should alarm on a network change. Most urgent item. Whether the upstream feed already has the new network was not checked.
2. atm_urban badges are file ids, not the number on the bus: 97 of 99 contain a hyphen (CAL-L1, TOR-L2, VFP-L1, PIE-P1, AMP-L1...). Rule: strip the town prefix for the badge (L1, L2) and keep the town in the name/group.
3. atm_urban splits one line by direction or day type: at least VHI (4), VAL (5 -> 2), AND (4 -> 2), ARAN-Bos/Bau (2), MON (2). TOR-*A are August variants shown as separate lines (3 extra).
4. gencat_bus shows "L####" on 470 lines; where the name starts with a public code (NL1, NL2) or the badge is "Clic.cat" (TA1-TA6) the code can be lifted: 8 lines in this area (TEISA's "L6/L16 Sant Julia" lines are another area).
5. Legal names instead of brands: Alsina Graells (about 103 lines) = ALSA; Cintoi Bus (16) = BusGarraf.

## 4. Not verified

- Cervera urban bus (Tue and Fri loop from Hostal Bonavista): https://turismecervera.cat/en/inaugurat-el-servei-de-transport-public-urba-a-cervera ; page date 2024, no proof it runs in 2026; not in the list.
- El Vendrell "Bus llancadora L3 El Vendrell - Centre - Costa" (https://elvendrell.net/mou-te-en-transport-public-cid-822/transport-public-urba-del-vendrell-cid-823): no L3 in the list (only L3e, L3p); PDF not opened, season unknown.
- Solsona urban bus (ALSA page exists but came back empty); Balaguer urban timetable (ALSA page empty).
- Igualada urban operator: shown as Masats; not confirmed.
- L2269 badge "e8" (Montblanc - Tarragona) clashes with e8 Barcelona - Corbera; comes from the Generalitat; not checked.
- Reus L60: name "Hospital / Oques", operator page says "Oques - Tecnoparc" (https://www.reustransport.cat/horaris-linies-i-planols/); file ends at Hospital, so left alone. L21 is not on that page.
- Arro/Arros accents (Arró, Arròs), Montferri PIE-P1..P90 (18 entries, possibly school runs), Cunit "Ruta 1".
- Sitges "L5" school line: Moventis carta names L1, L2, L3, L5; SL5 is already explained (unopenable).
- EMT T-Avanca (on demand) not listed: not checked whether anybody can ride it on a fixed route.
- Salou: no urban network today (two circular lines announced for 2027, search result only).

## Covered / not covered

Covered: all emt_tarragona, reus_transport, moventis_lleida, atm_urban rows of the area; gencat_bus company names for Ebre, Tarragona, Penedes, Garraf, Anoia; every gencat route id compared with the list (no new unexplained gap: the 7 leftovers are duplicates already explained).
Sampled or searched only: town networks of Vilanova, Sitges, Igualada, Sant Sadurni, Valls, El Vendrell, Tarrega, Balaguer, Cervera, Solsona, La Seu, Tremp, Mollerussa, Vielha.
Not covered: stop-level checks of individual lines, Pallars and Alt Urgell village runs run by private individuals, Aiguestortes Bus del Parc (seasonal, already explained as L1645), official pages of Tortosa, Amposta, Calafell, Cambrils, Cubelles, Vila-seca, Deltebre, Sant Carles. territori.gencat.cat not opened (robots); one govern.cat PDF returned 403 and was left.

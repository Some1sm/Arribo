# Area B: Girona, Maresme, Valles Oriental, Osona, Bages, Bergueda, Moianes, Ripolles, Cerdanya (23 Dec 2026)

Sources opened (short names used below):
- GIR = https://web2.girona.cat/tmg/cat/bus_linies.php (Ajuntament de Girona / TMG)
- TEU = https://www.teisa-bus.com/ca/bus-urba (and /ca/bus-urba-roses, /ca/bus-urba-castello-empuries)
- SAG = https://www.sagales.com/es/lineas/1/lineas-urbanas, /2/lineas-interurbanas, /3/lineas-nocturnas, /4/lineas-expres
- MAN = https://web.manresa.cat/media/docs/arxius/guia-manresabus__1025v14_web.pdf (timetables from 20/10/2025)
- db = the imported timetables, *.db (22 Dec)

## 1. Wrong labels

| id | provider | shown now | should be | kind | evidence | sure? | fix |
|---|---|---|---|---|---|---|---|
| L0968 | gencat_bus | L0968 "Salt - Girona", TEISA, interurban | L3 "Girona (pl. Joan Brossa) - Salt (per carrer Major)", Girona urban | code/name/group | GIR, TEU; db stops follow C/ Major | sure | override |
| L1383 | gencat_bus | L1383 "Salt - hospital de Salt - Girona" | L4 "Girona - Salt (per Espai Girones)" | code/group | GIR, TEU; db stops | sure | override |
| L1800 | gencat_bus | L1800 "Salt - Girona - UdG" | L9 "Girona (UdG Montilivi) - Salt per Emili Grahit" | code/group | GIR, TEU; db stops | sure | override |
| L1665 | gencat_bus | L1665 "L6 Sarria de Ter - Girona - Vila-roja" | L6, name without "L6", Girona urban | code/group | GIR, TEU | sure | rule: leading "L<n> " in name becomes badge |
| L2021 | gencat_bus | L2021 "L16 Sant Julia de Ramis ..." | L16, Girona urban | code/group | GIR, TEU | sure | same rule |
| FB | sagales | FB "L 6 Festius (Balconada)" | L6 "Festius, direccio Balconada" | code | MAN: "L6 (F) DIRECCIO BALCONADA" | sure | override |
| FP | sagales | FP "L 7 Festius (La Parada)" | L7 "Festius, direccio La Parada" | code | MAN: "L7 (F) DIRECCIO LA PARADA" | sure | override |
| N9 | sagales | N9 "Nocturn (Balconada)" | L9 (N) | code | MAN: "L9 (N) DIRECCIO BALCONADA" | sure (PDF Oct 2025; SAG still says N9) | override |
| N10 | sagales | N10 "Nocturn (La Parada)" | L10 (N) | code | MAN: "L10 (N) DIRECCIO LA PARADA" | sure (same caveat) | override |
| L 1, L 2, L 3, L 4, L 5, L 8 | sagales | "L 1" ... with a space; group/company Sagales | L1 ... L8, Manresa urban (Bus Manresa) | code/group | MAN | sure | data rule: drop space; heading "Manresa" |
| e9 | sagales | name "Barcelona - Santa Maria d'Olo (per autopista)" | a name covering all branches: Barcelona - Caldes de Montbui / Sant Feliu de Codines / Santa Maria d'Olo | name | SAG lists 4 e9 entries (route ids 211, 212, 213, 218); we show one badge with one branch's name | sure | override name |
| e19 | sagales | "Barcelona - Alella - Vallromanes - Vilanova del Valles" | fine, but two entries (640 "Barcelona - Alella", 642) merged | name | SAG | sure, minor | none |
| 805 | moventis | 805 "803 / 804 Vilassar D. - Premia M. - BCN" | "803/804/805" searchable; name "Vilassar de Dalt - Premia de Mar - Barcelona" | code/name | db gencat L0831 "(803 804 805) Vilassar de Dalt-Premia de Mar-Barcelona" | sure that 3 codes share one row | alias codes 803, 804 |
| 44 | moventis_sarfa | 44 "E3 Girona - Palamos - Palafrugell" | e3 | code | own name; db gencat L1727 "Expres.cat E3)" (hidden behind it) | likely | rule: leading "E<n> " in name becomes badge e<n> |
| 31 | moventis_sarfa | 31 "E6 Roses - Figueres" | e6 | code | own name (db moventis_sarfa) | likely | same rule |
| L0440 | gencat_bus | E2 | e2 (lower case like e1, e5) | code | db "Expres.cat E2"; expres.cat casing not opened | likely | rule |
| 71 | moventis_sarfa | 71 "L1 - L2 Palamos - Calonge" | L1/L2 Palamos | code | own name (db) | likely | override |
| 75 | moventis_sarfa | 75 "L5 - L6 Sant Feliu - Santa Cristina d'Aro" | L5/L6 Sant Feliu | code | own name (db) | likely | override |
| 58 | moventis_sarfa | 58 "Servei Nocturn Figueres - Roses" | NGi2 | code | db gencat L1475 "Figueres - Roses (Bus nocturn) NGI-2" | likely | override |
| ROS-L1, ROS-L2 | atm_urban | ROS-L1, ROS-L2 | L1, L2 (Roses) | code | TEU roses: "L1 ROSES-SANTA MARGARIDA-ROSES", "L2 ROSES-ALMADRAVA-ROSES (ESTIU)"; L2 is summer only | sure | rule: strip town prefix |
| OLO-LA..LD | atm_urban | OLO-LA, company TEISA | L-A, L-B, L-C, L-D; TEISA's page files them under "TPO" | code/company | TEU menu "TPO / L-A: LES TRIES-BONAVISTA ..." | sure code; likely company | rule + override |
| EMP-Verda, -Groga, -VermellaDLLDISS, -VermellaDMGFEST | atm_urban | EMP-..., "Empuriabrava", Estarriol Bus | Castello d'Empuries urban: Verda, Groga, Vermella (one Vermella, not two) | code/company/duplicate | TEU castello page lists LINIA GROGA/VERDA/VERMELLA-CASTELLO as TEISA's | sure name; company NOT certain (ATM says Estarriol) | rule; check company |
| PUI-TPVP | atm_urban | badge "PUI-TPVP" | no internal id; e.g. "Bus urba" / "PU" | code | db PUI_1; no operator page opened | likely | override |
| BAN-L053 | atm_urban | BAN-L053 | "Bus Banyoles" without id (the duplicate with L1423 is already known) | code | TEU calls it "Bus Banyoles", no number | sure | override |
| FIG-L1..L4 | atm_urban | FIG-L1 | L1..L4 (Figueres) | code | db route names; town page not opened | likely | rule: strip prefix |
| TRD-U1..U3, -Citybus, -Linia 3 Temporal | atm_urban | TRD-... | U1, U2, U3, Citybus, L3 (Tordera) | code | db TOR_1..5 short names are prefix + code | likely | same rule |
| FOG-R1/R2, SUR-*, MAC-* | atm_urban | FOG-R1, SUR-Diss, MAC-RNF-MBRBT1 | R1/R2; Suria one line; Macanet one line Montbarbat - Renfe | code/duplicate | db: the names differ only by day type and direction (5 MAC rows, 3 SUR rows, 2 EMP Vermella rows) | sure they are day variants | merge rule by name before the day words |
| L1 LLO/BLA | moventis_costa | "L1 LLO/BLA" | L1 "Lloret - Blanes" | code | db short_name; the operator leaflet for the same family reads just "L4" (below) | likely | rule: badge = first token |
| L2 BL/URBA | moventis_costa | "L2 BL/URBA" | L2 (Blanes) | code | same | likely | same |
| L4 BLA-REN | moventis_costa | "L4 BLA-REN" | L4 "Blanes (centre) - Blanes (estacio RENFE)" | code | https://www.moventis.es/sites/moventis/files/line/files/l4-tira-moventis-pujol_130x550_tot_lany_0.pdf (opened; headed "L4", undated) | sure | rule: badge = first token |
| L5PALAFOLL | moventis_costa | "L5PALAFOLL" | L5 (Palafolls) | code | db name "URBA PALAFOLLS" | likely | same |
| L53 BLANES | moventis_costa | "L53 BLANES", name starts "L53 -" | L53; drop code from name | code/name | db | likely | same + rule for L69's name too |
| moventis_costa all 10 | moventis_costa | ALL CAPS source names | accents: "Urba Malgrat de Mar" lacks accent | name | db "URBA MALGRAT DE MAR" | sure, minor | name rule |

## 2. Missing lines

| code | name, ends | company | runs | evidence | timetable file | sure? |
|---|---|---|---|---|---|---|
| 270 | Caldes - Can Masponc - Lledoners - Can Regasol - Caldes | Sagales | all year; new timetable from 11/01/2027 | SAG urban page; https://www.sagales.com/es/real-time-bus/270/0 answers with 31 stops | none in our dbs; live feed like other Sagales lines. 270 is not in sagalesDefaultLines (app/sagales.go) | sure |
| 271 | Caldes de Montbui - Urb. El Farell - Caldes de Montbui | Sagales | same | SAG urban page; real-time-bus/271 (direction 0 has no stops, try 1) | same; not in default list | sure it is on the site |
| L12 | Campi qui Jugui (Manresa, Pompeu - Palau Firal) | Sagales / Bus Manresa | 27/12 - 4/01 only | SAG urban page, alerts on L1/FB/FP; route id 803 | live feed; 803 not in default list | sure, very seasonal |
| R1 Clic.cat | La Bisbal d'Emporda - Fonteta (on demand) | Sarfa | working service | db gencat L2178 | gencat_bus.db (imported, hidden) | likely: see Patterns 3 |
| R3 Clic.cat | La Bisbal d'Emporda - Poligon Corca | Sarfa | working service | db gencat L2180 | gencat_bus.db (hidden) | likely |
| (L1122) | Begur - Palafrugell - Calella - Llafranc - La Bisbal - Girona | Sarfa | - | db: L1122 is hidden behind Sarfa 8; no moventis_sarfa stop is named Llafranc | gencat_bus.db (hidden) | not certain (names only compared) |

The R1/R3/L1122 rows contradict 13-missing-lines.explained.json ("duplicate: at least half of its stops are on a moventis_sarfa line"). Measured (150 m): L2178 shares 75% with Sarfa 22 but runs to Fonteta, Sant Julia de Boada, Fontclara; L2180 shares 67% with Sarfa 55 (La Bisbal - Poligon Corca vs Monells - Girona: clearly another line).

## 3. Patterns

1. Gencat internal ids as badges: 155 of 237 gencat_bus lines lying mostly in a box covering this area (box also takes a strip of Lleida/Barcelona) show "L0334"-style codes (Alsina Graells 46, TEISA 45, Monbus 14, Hilarienca 10, others). The public has no such code. Rule: take the code from the name ("(803 804 805)", "R1-Clic.cat", "L16 ", "Expres.cat E3"); otherwise show no number (ends or company), never the id.
2. Codes hidden inside gencat names, count in this area 10: R1-R5 Clic.cat Ripolles (L1898, L1899, L1900, L1901, L2181), R2 Baix Emporda (L2179), R1/R2 Llemena/Canet (L2263, L2260), L6, L16. Rule: that code becomes the badge. Also 5 lines badged literally "Clic.cat" (L1834, L1835, L1838, L1840, L1881): badge says nothing and collides.
3. Duplicate hiding by ">= half the stops" swallows short on-demand lines that run inside a longer line's corridor (L2178, L2180). Rule: also require similar ends, or never hide a Clic.cat R-line behind a line with another code.
4. atm_urban town prefixes as badges: about 35 rows in this area (ROS, OLO, EMP, FIG, FOG, MAC, SUR, TRD, PUI, BAN). Rule: badge = part after the prefix; the town goes in the group heading (it is already in the name). Day-type/direction rows (MAC 5, SUR 3, EMP Vermella 2) should be one line each.
5. Urban networks are scattered: Girona's L3/L4/L6/L9/L16 sit under "Bus Interurba"; Manresa, Vic, Granollers, Mollet lines all sit in one "Sagales" group with clashing L1..L5 badges (Granollers L1, L3, L4 vs Manresa "L 1", "L 3", "L 4"). Rule: a town group per urban network.

## 4. Not verified

- Company of the Castello d'Empuries lines (TEISA page vs ATM "Estarriol Bus"); the line pages load by script.
- Palafrugell "Julivia" bus (line 64) and "linia 6" to Calella/Llafranc/Tamariu: https://www.moventis.es/ca/Subzones/palafrugell-platges says seasonal; the dated page found is from 2019 (/ca/Subzones/la-selva). Not listed here under 64.
- Palamos "L3 Palamos - Sant Antoni" (https://www.moventis.es/ca/Subzones/palamos-calonge, undated): may be 71's sibling or ended.
- 59 = NGi1 (only a search snippet).
- Vic: new network since 1 Dec, said to have 10 lines (search only; vic.cat answered 403, not used). We list L-1..L-10 from Sagales, including L-8/L-9 school reinforcements. Looks complete.
- Berga urban (L1-L3, Alsina) is listed under gencat_bus: not missing. Its badges L1/L2/L3 are fine.
- Mataro: NAP 972 school/special services (already noted last night); not rechecked.
- LloretBus codes L011, L012, L013, L02, L03, L04 match sagales.com; town's own codes not checked. Mollet "L.1/L.2" likewise matches sagales.com.
- Sagales event-only lines listed like regular ones (299 and 347 Festa Major, 570, A31 moped race, 418/662 Circuit): all still on sagales.com.
- Town buses of Ripoll, Olot "E", Calella, Palafrugell, Sant Celoni beyond what is listed, Santa Coloma de Farners, La Bisbal, L'Escala, Torroella, Arenys, Argentona, Cardona, Salt: no evidence opened of a missing line.

## Covered / not covered

- Covered: every sagales code against the four sagales.com lists (all ours are on the site, so no ended Sagales line found; site extras in Catalonia: 270, 271, L12; 808/849 are Moventis' and known; other extras are Mallorca/Denia/Canarias). Girona urban vs TMG. TEISA urban pages. Manresa guide. Sagales 377/383 and e4/663 checked in the live feed: different routes, NOT duplicates (e4 is the express, 4 stops; 377/383 share a name only, 383 should say its branch).
- Sampled only: gencat_bus (codes and names by pattern, not line by line against operators), moventis Maresme (no official line list could be read; pages build it by script), Sarfa interurban numbers 1-59 (not checked against moventis.es), liO, Barrera, Balliu, Hispano Hilarienca, Masats, Mir, Julia.
- Not covered: colours, direction names, Mataro Bus names, stop-level checks, vic.cat (403).

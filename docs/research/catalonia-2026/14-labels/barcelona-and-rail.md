# Labels and missing lines: Barcelona, its metropolitan area and rail (agent A, 23 December 2026)

Shorthand: AMB page = https://www.ambmobilitat.cat/Principales/TiraLinea.aspx?linea=<route_id> (route_id as in amb.db; all 140 opened, names in `amb-official-names.tsv`). ".db" = the imported timetables, .

## Wrong labels

| id | provider | shown now | should be | kind | evidence | sure or likely | how to fix |
|---|---|---|---|---|---|---|---|
| LH1 | amb | Circular | Tanatori - Bellvitge - Collblanc - Sta. Eulàlia - Hosp. Bellvitge - Tanatori | name | AMB page 214 | sure | data rule (AMB page names) |
| LH2 | amb | Circular | Tanatori - Hosp. Bellvitge - Sta. Eulàlia - Collblanc - Hosp. Bellvitge - Tanatori | name | AMB page 215 | sure | same |
| SF1 / SF2 / SF3 | amb | Circular (x3) | Sant Feliu: Pl. Estació - Comte Vilardaga - Rbla. M. Castellbell - Laureà Miró / Pl. Estació - Sant Joan - Rbla. M. Castellbell / ... - Tanatori - Falguera | name | AMB pages 251, 252, 349 | sure | same |
| SV1 / SV2 / SV3 | amb | Circular (x3) | St. Vicenç dels Horts: Vila Vella - Can Ros - St. Josep - La Guàrdia / ... - La Font del Llargarut / Vila Vella - Can Ros - el Turó - Can Costa - Sant Antoni | name | AMB pages 446-448; https://svh.cat/municipi/transport-public/ | sure | same |
| PA1 / PA2 | amb | Circular int. / ext. | El Papiol: Estació Rodalies - Nucli urbà - El Trull - Polígon (and reverse) | name | AMB pages 435, 507 | sure | same |
| N0 | amb | Circular ext.-Circular int. | Pla de Palau - Lesseps - Pla de Palau | name | AMB page 216 | sure | same |
| N3 | amb | Collblanc-Ciutat Meridiana | Barcelona (Collblanc) - Montcada i Reixac (Can Cuiàs) | name/town | AMB page (N3) | sure | same |
| B8, B31, MB1, MB2, PF2 | amb | Bonavista; Les Costes-Plaça de la Mare; Can Graner; Riera Bonet; Fontpineda | town + ends, e.g. "Molins de Rei (Riera Bonet - Can Graner)", "Pallejà (Nucli urbà) - Fontpineda (Parc Central)" | name/town | AMB pages | sure | same |
| R2 | renfe_rodalies | one line "R2", Sant Vicenç de Calders - Maçanet | three lines: R2 (Castelldefels - Granollers), R2 Nord (Aeroport - Maçanet), R2 Sud (St. Vicenç - Est. de França) | one line is three | official pages https://rodalies.gencat.cat/ca/sobre-rodalies/linies-i-estacions/servei_rodalia_barcelona/r2/ , /r2n/ , /r2s/ exist; ends from https://en.wikipedia.org/wiki/Rodalies_de_Catalunya ; renfe_rodalies.db has only "R2" (10 route ids) | sure (split), likely (ends) | code: split by trip label prefix (R2N/R2S) or by end stations |
| R13 | renfe_rodalies | Lleida - Vinaixa | Barcelona Estació de França - Lleida (per Valls) | name | https://rodalies.gencat.cat/en/sobre-rodalies/linies-i-estacions/servei_regionals/index.html (no date); db trips reach França | sure | override |
| R14 | renfe_rodalies | La Plana-Picamoixons - Tarragona (same as RT1) | Barcelona Estació de França - Lleida (per Tarragona i Reus) | name | same page | sure | override |
| R15 | renfe_rodalies | Riba-roja d'Ebre - Caspe | Barcelona Estació de França - Reus - Riba-roja d'Ebre | name | same page; db: 357 trips start at França | sure | override |
| R11 | renfe_rodalies | Figueres - Barcelona-Sants | Barcelona Sants - Portbou | name | same page; db: 328 trips from Portbou | sure | override |
| RG1 | renfe_rodalies | Maçanet-Massanes - Figueres | L'Hospitalet - Figueres / Portbou | name | same page; db has Portbou trips | likely | override |
| R7 | renfe_rodalies | colour #24A842 (R2's green) | lilac #BD7DB5 | colour | https://en.wikipedia.org/wiki/Module:Adjacent_stations/Rodalies_de_Catalunya | likely | colour override |
| R13 | renfe_rodalies | colour #146520 | magenta #E52E87 | colour | same module (R2N #99C83E, R2S #00642E there too) | likely | colour override |
| T4 | tram_tbs | Estació de Sant Adrià-Ciutadella\|Vila Olímpica | Verdaguer - Estació de Sant Adrià | name/ends | tram_tbs.db: all T4 trips Verdaguer - St. Adrià; https://www.barcelona.cat/infobarcelona/en/tema/mobility-and-transport/normal-tram-services-resume-in-the-section-between-verdaguer-and-sant-adria-del-besos_41077.html (10 Sep 2026) | sure | override |
| T2, T3 | tram_tbx | Llevant_Les Planes-...; Sant Feliu\|Consell Comarcal-... | Francesc Macià - Llevant-Les Planes; ... - Sant Feliu (Consell Comarcal) | spelling | tram_tbx.db long_name (raw _ and \|) | sure | rule: clean "_" and "\|" |
| 62, 96, 185 | tmb | "<M> Clot / ...", "<M> La Sagrera / ...", "<M> Canyelles / ..." | "Clot (Metro) / ..." etc. | spelling (markup shown) | tmb.db long_name; lines.tsv | sure | rule: replace "<M>" |
| FM (also FV, MM, L1 Núria) | tmb, fgc | mode Metro / Tren | funicular / rack railway | mode | route_type 7 in tmb.db and fgc.db | sure | rule: route_type 7 |
| 16 | tmesa_terrassa | 16 "BDNIT" | badge "BUS DNIT" (night bus) | code/name | https://tmesa.com/es/linia/?line_id=BUS%20DNIT and line menu | sure | override |
| 2, 4, 12, 13 | tmesa_terrassa | Rambla dÈgara; Ca NAurell; Rambla dEgara; Rambla DEgara | Rambla d'Ègara; Ca n'Aurell | spelling | https://tmesa.com/es/linia/?line_id=2 , =4 , =13 ; tmesa_terrassa.db | sure | rule: restore apostrophes (lost in feed) |
| all 17 | tmesa_terrassa | raw feed colours (#FFFF00, #C4FC03, #FF80FF...) | operator's: 1 #209cdc, 2 #ce7511, 3 #1a9a79, 4 #f3912e, 5 #e30d7d, 6 #fed03c, 7 #0c614e, 8 #195da8, 9 #e52e28, 10 #a4338b, H #dcd30c, 12 #1895ab, 13 #58656c, 14 #dd2f54, 15 #ee7498, 16 #1c1c1a, 17 #575757 | colour | CSS .hover_lN on https://tmesa.com/es/linia/?line_id=1 | likely | colour table |
| MAR-LU | atm_urban | MAR-LU | LU | code | https://www.martorell.cat/files/doc3553/bus-urba.pdf (2024, "Nova línia LU") | sure | override / strip town prefix |
| ABR-Urbà | atm_urban | ABR-Urbà | no line code ("Urbà") | code | https://catalunya.monbus.es/wp-content/uploads/2026/02/Bus-urba-Abrera_Horari-horizontal.pdf shows none | likely | strip town prefix |

## Missing lines

| code | name, ends | company | runs when | evidence | timetable file | sure or likely |
|---|---|---|---|---|---|---|
| CS5 | Castellbisbal: Est. Rodalies - Nucli urbà - Comte de Sert - Rodalies | AMB (Direxis TGO area) | on demand, weekends/holidays | AMB page 505; https://www.castellbisbal.cat/actualitat/noticies/el-proxim-1-dabril-lamb-assumira-el-servei-de-bus-urba-de-castellbisbal-.html (24 Mar 2025) | none (amb.db has CS1-CS4 only) | sure |
| CS6 | Castellbisbal: Rodalies - Nucli - Can Costa - Santa Teresita - Rodalies | same | same | AMB page 506; same news | none | sure |
| CSNY | Valldaina - Can Sunyer - Sant Andreu de la Barca | not stated | not stated | https://www.sabarca.cat/transport-public (no date) | none found (no stop in amb/atm_urban/gencat_bus) | likely |
| L18 Flex | Terrassa: Les Martines - centre, on demand | TMESA | weekdays 7:00-15:30, 18:00-20:00 (in Nov 2024) | https://monterrassa.cat/societat/mobilitat/canvis-linies-autobus-l1-l12-l18-flex-reajusten-horaris-430153/ (8 Nov 2024); PDF linked from tmesa.com home | none (not in tmesa_terrassa.db) | likely |
| L1-L11, R9, PR, V1-V4.2, TAD | Sant Cugat / Valldoreix town buses | Sarbus | daily | **Already researched (13-missing-lines, item 1) but it says production still has them: it no longer does.** lines.tsv (production, 23 Dec) has none of them under any provider | NAP 2059 `SAB_*` routes (per that report; atm_urban.db filters them out) | sure |

## Patterns

1. **AMB names are city-pair abbreviations** (all 140 come from the feed's long_name). 11 are just "Circular..." (LH1/2, SF1-3, SV1-3, PA1/2, N0); many share a name (e.g. seven "Barcelona-Castelldefels"). AMB's own line pages give ends and via for all 140. Rule: table keyed by route_id (= `linea=`), ready for 139 in `amb-official-names.tsv` (line 88 left out). Some stay equal even there (L70/L72/X70).
2. **Rail ends taken from one of the feed's partial routes**: at least R11, R13, R14, R15, RG1. Rule: a fixed ends table for Rodalies (about 17 rows).
3. **Feed markup/typography passed through**: 3 TMB "<M>", T2/T3/T4 "_" and "|", 4+ TMESA apostrophes.
4. **atm_urban internal town prefix as badge** (MAR-, ABR-, PIE-, BAL-, ...): 92 lines statewide, 20 in my area (18 Piera PIE-P*, MAR-LU, ABR-Urbà). Rule: strip `XXX-` when the group heading already names the town (check each town: only Martorell was confirmed against an operator leaflet).
5. **gencat_bus route id as badge** (`L0268`, `L1114`, `L1147`...): 470 lines statewide with code L + 4 digits. Not verified whether the bus shows it; see below.

## Not verified

- RT1/RT2 ends: we show La Plana - Tarragona and Salou - Tarragona (as in the 22 Dec feed); the official page says Tarragona - Reus and L'Arboç - L'Hospitalet de l'Infant. Works (Castelldefels 15-21 Dec and others) may explain it.
- Moventis TCC "FUNICULAR" (Pl. Kennedy - Dr. Andreu, a bus) is probably Tibidabo's T2C, listed as mode Bus with a word as badge; only search snippets say T2C.
- Gencat L-codes for Esparreguera urban (L1114), Sant Esteve Sesrovires (L1147), Brians (L0087), Montserrat (L0110): no operator page with another code was found.
- TRAM colours; TMB's announced 2026 express lines (none found started); Rubí's on-demand line (a local article gives January 2027); Sant Vicenç - Terrassa "L6" on svh.cat vs our L59A; Esparreguera urban L1/L2; town buses of Sant Quirze, Palau-solità, Ripollet, Montcada; other Martorell town lines.
- terrassa.cat answered 403 (not retried); rubi.avanzagrupo.com failed certificate verification (not bypassed), so Rubí's 7 names were not compared with the operator.

## Covered / not covered

Covered: all 140 AMB names against AMB's pages; TMB, FGC, TRAM, Rodalies names (from lines.tsv and .db); TUS Sabadell's line list against tus.es (matches: L1-L80, F1-F6, F15); TMESA line menu, colours and 5 line pages (8 and 9 really are both "Avingudes" on the operator's site); FGC (S5/S6/S7 are absent: trips at those stops are S1/S2 in fgc.db; a search summary says FGC merged them, page not opened); Sitges SL1-SL3 match Moventis; samples of Sant Vicenç, Castellbisbal, Sant Andreu de la Barca, Martorell, Abrera.
Not covered: stop-by-stop or timetable checks; renfe_ld; moventis_valles beyond names; most gencat_bus interurban names and company assignments in the Vallès and Baix Llobregat; Vallès Oriental town buses (Sagalés).

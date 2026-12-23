# D: gencat_bus as a system, and missing lines across Catalonia

Sources used: lines.tsv; night2 gencat_bus.db / atm_urban.db (22 Dec); app/gencatbus.go, operatornames.go, busdedup.go; https://atmlleida.cat/horaris/ and its PDFs (https://atmlleida.cat/pdf-linia/<code>/); https://ca.wikipedia.org/wiki/Expr%C3%A9s.cat (raw).

Badges today (659 gencat_bus lines): 470 are the internal id (L0183), 23 bare numbers, 166 other codes.

## Wrong labels

### Other than the ATM Lleida list
| id | provider | shown now | should be | kind | evidence | sure or likely | how to fix |
|---|---|---|---|---|---|---|---|
| L2209 | gencat_bus | L2209 | e15.3 | code | db departures 06:25 07:10 09:50 ... equal the e15.3 times reported from Diari de Tarragona (search summary only, not opened); Wikipedia lists e15.3 Barcelona-Vilanova-Cubelles; no other e15.3 route | likely | override |
| L1665 | gencat_bus | L1665 | L6 | code | gencat_bus.db long_name "L6 Sarrià de Ter - Girona - Vila-roja" (159 trips) | sure | rule: leading code in long_name |
| L2021 | gencat_bus | L2021 | L16 | code | db long_name "L16 Sant Julià de Ramis - ..." (125 trips) | sure | same rule |
| L1898 L1899 L1900 L1901 L2181 | gencat_bus | L#### | R1 R2 R3 R4 R5 (Clic.cat Ripollès) | code | db long_name "R1-Clic.cat Ripollès-..." etc. | sure | rule: R\d before/after Clic.cat |
| L2263 L2260 | gencat_bus | L#### | R1, R2 (Clic.cat Vall de Llémena) | code | db long_name | sure | same rule |
| L2179 | gencat_bus | L2179 | R2 (Clic.cat Baix Empordà) | code | db long_name "R2 Clic.cat Baix Empordà..." | sure | same rule |
| L2170-L2175 | gencat_bus | Clic.cat | TA1, TA2, TA3, TA4, TA5, TA6 | code | db long_name "(Clic.cat) TA1 Prat de Compte - ..." | sure | rule: (Clic.cat) + token with digit -> token |
| moventis_sarfa 31 | moventis_sarfa | 31 | e6 | code | name "E6 Roses - Figueres"; gencat L1177 "(e6) Figueres - Roses" (hidden) ; Wikipedia Girona e6 | likely | override (Girona helper may own it) |
| moventis_sarfa 44 | moventis_sarfa | 44 | e3 | code | name "E3 Girona - Palamós - Palafrugell"; gencat L1727 "Expres.cat E3)" (hidden) ; Wikipedia Girona e3 | likely | override |
| L0395 + AND-Llei-Andor | gencat_bus + atm_urban | both listed | one line (keep the one reaching Andorra) | duplicate | stops: 100% / 89% shared within ~150 m | likely (the international one covers the Spanish stretch) | hide L0395 or label it the Spanish section |
| L0393 + AND-Bcn-Ball-A | gencat_bus + atm_urban | both listed | one line | duplicate | stops: 94% / 93% shared | likely | as above |
| A2, A4, A6, B*, C1-C7, N6x (companies "Marfina Bus", "La Vallesana") | gencat_bus | legal company names | Moventis (Sarbus) | company | https://www.moventis.es/sites/moventis/files/imce/moventis_sarbus_carta_serveis_cat_102025.pdf (10/2025) lists "les línies de SARBUS" and "de LA VALLESANA" together; we already call the sister lines "Moventis Sarbus Vallès". Marfina as a Sarbus company: search summary of the same charter, not seen in my text extract | likely | companyAliases |
| L1148, L2179 | gencat_bus | Sarfa | Moventis Sarfa | company (variant) | same operator as the 29 moventis_sarfa lines in lines.tsv | likely | companyAliases |
| 2 ALSA + 10 Alsina Graells (atm_urban), 93 Alsina Graells (gencat) | both | two names | one label | company (variant) | lines.tsv; the gencat alias table keeps "Alsina Graells" | likely | companyAliases |
| TPP Domènech Autocars / "Transports Públics del Priorat i Doménech" | atm_urban / gencat | two names, "Doménech" | one label, "Domènech" (Catalan spelling) | company/spelling | lines.tsv | likely | companyAliases |

### ATM Lleida public codes (79 lines; every one shows an internal L#### today)
Matched on line ends between atmlleida.cat/horaris (103 codes, fetched 23 Dec) and gencat_bus.db. "sure" = ends identical; "likely" = close match, check the PDF. PDFs 103, 205, 505, 806 were opened and agree. ATM 502 Cervera-Guissona equals gencat L2268 which already carries "(502)", which confirms these are the Generalitat's public codes too.

| id | provider | shown now | should be | kind | line (company, trips) | sure or likely | how to fix |
|---|---|---|---|---|---|---|---|
| L0576 | gencat_bus | L0576 | 901 | code | Llívia - Puigcerdà - la Seu d'Urgell - Lleida (Alsina Graells, 63 trips) | sure | data rule: ATM Lleida table |
| L0288 | gencat_bus | L0288 | 701 | code | València d'Àneu - Àger - Lleida (Alsina Graells, 49 trips) | likely | data rule: ATM Lleida table |
| L0101 | gencat_bus | L0101 | 131 | code | Lleida - Cervera - Barcelona (Alsina Graells, 48 trips) | sure | data rule: ATM Lleida table |
| L1446 | gencat_bus | L1446 | 807 | code | Solsona - Manresa - Barcelona (Alsina Graells, 39 trips) | sure | data rule: ATM Lleida table |
| L1652 | gencat_bus | L1652 | 126 | code | La Granja d'Escarp - Alcarràs - Lleida (Miguel Gamón, 32 trips) | sure | data rule: ATM Lleida table |
| L0057 | gencat_bus | L0057 | 103 | code | Balaguer - Torrelameu - Lleida (Alsina Graells, 32 trips) | likely | data rule: ATM Lleida table |
| L0092 | gencat_bus | L0092 | 704 | code | Barcelona - Eth Pònt de Rei (Alsina Graells, 22 trips) | sure | data rule: ATM Lleida table |
| L0056 | gencat_bus | L0056 | 205 | code | Balaguer - Tàrrega (Alsina Graells, 19 trips) | sure | data rule: ATM Lleida table |
| L0462 | gencat_bus | L0462 | 904 | code | Llívia - Puigcerdà - Barcelona (Alsina Graells, 16 trips) | sure | data rule: ATM Lleida table |
| L0825 | gencat_bus | L0825 | 112 | code | Vila-sana - Lleida (Autocars Salvia, 15 trips) | sure | data rule: ATM Lleida table |
| L0696 | gencat_bus | L0696 | 806 | code | Solsona - Ponts - Lleida (Alsina Graells, 15 trips) | sure | data rule: ATM Lleida table |
| L0011 | gencat_bus | L0011 | 102 | code | Albesa - Lleida (Miguel Gamón, 14 trips) | sure | data rule: ATM Lleida table |
| L1748 | gencat_bus | L1748 | 311 | code | Mont-roig - Guissona (Cots Alsina, 14 trips) | likely | data rule: ATM Lleida table |
| L1598 | gencat_bus | L1598 | 301 | code | Bellvís - Mollerussa (Autocars Salvia, 13 trips) | sure | data rule: ATM Lleida table |
| L1753 | gencat_bus | L1753 | 509 | code | Palouet - Guissona (Cots Alsina, 13 trips) | sure | data rule: ATM Lleida table |
| L0399 | gencat_bus | L0399 | 110 | code | La Guàrdia d'Urgell - Lleida (Alsina Graells, 12 trips) | sure | data rule: ATM Lleida table |
| L0747 | gencat_bus | L0747 | 309 | code | Torà - Guissona (Cots Alsina, 12 trips) | likely | data rule: ATM Lleida table |
| L0695 | gencat_bus | L0695 | 503 | code | Solsona - Cervera (Cots Alsina, 12 trips) | likely | data rule: ATM Lleida table |
| L0578 | gencat_bus | L0578 | 114 | code | Miralcamp - Lleida (Alsina Graells, 11 trips) | sure | data rule: ATM Lleida table |
| L0732 | gencat_bus | L0732 | 116 | code | Tarrès - Les Borges Blanques (Alsina Graells, 11 trips) | likely | data rule: ATM Lleida table |
| L0165 | gencat_bus | L0165 | 308 | code | Sanaüja - Guissona (Cots Alsina, 11 trips) | likely | data rule: ATM Lleida table |
| L0020 | gencat_bus | L0020 | 124 | code | Lleida - Almatret (Alsina Graells, 10 trips) | sure | data rule: ATM Lleida table |
| L0431 | gencat_bus | L0431 | 305 | code | Les Borges Blanques - Mollerussa - Les Borges Blanques (Alsina Graells, 10 trips) | sure | data rule: ATM Lleida table |
| L0246 | gencat_bus | L0246 | 505 | code | Cervera - L'Ametlla de Segarra (Cots Alsina, 10 trips) | sure | data rule: ATM Lleida table |
| L0393 | gencat_bus | L0393 | 903 | code | La Farga de Moles - Barcelona (Alsina Graells, 10 trips) | sure | data rule: ATM Lleida table |
| L0243 | gencat_bus | L0243 | 504 | code | Torà - Cervera (Cots Alsina, 10 trips) | likely | data rule: ATM Lleida table |
| L1751 | gencat_bus | L1751 | 508 | code | Tordera - Cervera (Cots Alsina, 9 trips) | sure | data rule: ATM Lleida table |
| L0292 | gencat_bus | L0292 | 602 | code | Eth Pònt de Rei - Lleida (Alsina Graells, 9 trips) | sure | data rule: ATM Lleida table |
| L1747 | gencat_bus | L1747 | 315 | code | Talavera - Cervera (Cots Alsina, 9 trips) | likely | data rule: ATM Lleida table |
| L0247 | gencat_bus | L0247 | 507 | code | Cervera - Sant Guim de Freixenet (Cots Alsina, 9 trips) | likely | data rule: ATM Lleida table |
| L0245 | gencat_bus | L0245 | 109 | code | Lleida - Agramunt - Cervera (Alsina Graells, 8 trips) | sure | data rule: ATM Lleida table |
| L0729 | gencat_bus | L0729 | 115 | code | Tàrrega - Les Borges Blanques (Alsina Graells, 8 trips) | sure | data rule: ATM Lleida table |
| L0022 | gencat_bus | L0022 | 201 | code | Almenar - Balaguer (Miguel Gamón, 8 trips) | sure | data rule: ATM Lleida table |
| L0731 | gencat_bus | L0731 | 313 | code | Vallfogona de Riucorb - Tàrrega (Autocars Agramunt, 8 trips) | sure | data rule: ATM Lleida table |
| L2206 | gencat_bus | L2206 | 607 | code | El Pont de Suert - Tremp (Alsina Graells, 8 trips) | sure | data rule: ATM Lleida table |
| L1103 | gencat_bus | L1103 | 707 | code | La Pobla de Segur - Central Cabdella (Alsina Graells, 8 trips) | sure | data rule: ATM Lleida table |
| L0392 | gencat_bus | L0392 | 809 | code | La Coma - Solsona (Alsina Graells, 8 trips) | sure | data rule: ATM Lleida table |
| L1536 | gencat_bus | L1536 | NL1 | code | Lleida - La Granja d'Escarp (Miguel Gamón i Autobusos de Lleida, 8 trips) | sure | data rule: ATM Lleida table |
| L1871 | gencat_bus | L1871 | 304 | code | Les Borges Blanques - Miralcamp (Alsina Graells, 8 trips) | likely | data rule: ATM Lleida table |
| L0063 | gencat_bus | L0063 | 111 | code | Barbens - Lleida (Autocars del Pla, 7 trips) | sure | data rule: ATM Lleida table |
| L0889 | gencat_bus | L0889 | 113 | code | Els Alamús - Lleida (Autocars Agramunt, 7 trips) | sure | data rule: ATM Lleida table |
| L0066 | gencat_bus | L0066 | 603 | code | Barcelona - Les (Alsina Graells, 7 trips) | sure | data rule: ATM Lleida table |
| L1537 | gencat_bus | L1537 | NL2 | code | Lleida - Alfarràs (Miguel Gamón i Autobusos de Lleida, 7 trips) | sure | data rule: ATM Lleida table |
| L1565 | gencat_bus | L1565 | 207 | code | Camarasa - Balaguer (Alsina Graells, 7 trips) | likely | data rule: ATM Lleida table |
| L1105 | gencat_bus | L1105 | 601 | code | Vielha - Lleida (Alsina Graells, 7 trips) | likely | data rule: ATM Lleida table |
| L1714 | gencat_bus | L1714 | 101 | code | Lleida - Alfarràs - Ivars de Noguera (e2 Bus Exprés) (Miguel Gamón, 6 trips) | sure | data rule: ATM Lleida table |
| L0184 | gencat_bus | L0184 | 123 | code | Bovera - Lleida (Alsina Graells, 6 trips) | sure | data rule: ATM Lleida table |
| L0972 | gencat_bus | L0972 | 206 | code | Balaguer - Mollerussa (Alsina Graells, 6 trips) | sure | data rule: ATM Lleida table |
| L0415 | gencat_bus | L0415 | 705 | code | La Pobla de Segur - Barcelona (Alsina Graells, 6 trips) | sure | data rule: ATM Lleida table |
| L0131 | gencat_bus | L0131 | 810 | code | La Farga de Moles - Solsona - Barcelona (Alsina Graells, 6 trips) | sure | data rule: ATM Lleida table |
| L0857 | gencat_bus | L0857 | 118 | code | La Pobla de Cérvoles - Les Borges Blanques (Alsina Graells, 6 trips) | likely | data rule: ATM Lleida table |
| L0503 | gencat_bus | L0503 | 105 | code | Menàrguens - Lleida (Alsina Graells, 5 trips) | sure | data rule: ATM Lleida table |
| L0394 | gencat_bus | L0394 | 805 | code | La Farga de Moles - Ponts - Barcelona (Alsina Graells, 5 trips) | sure | data rule: ATM Lleida table |
| L0606 | gencat_bus | L0606 | 104 | code | Rocallaura - Les Borges Blanques (Alsina Graells, 4 trips) | sure | data rule: ATM Lleida table |
| L0386 | gencat_bus | L0386 | 119 | code | Juncosa de les Garrigues - Lleida (Autocars Solé Seró, 4 trips) | sure | data rule: ATM Lleida table |
| L0679 | gencat_bus | L0679 | 127 | code | Santa Maria de Gimenells - Lleida (Autocars Morell, 4 trips) | sure | data rule: ATM Lleida table |
| L0814 | gencat_bus | L0814 | 204 | code | Balaguer - Vilanova de la Sal (Alsina Graells, 4 trips) | sure | data rule: ATM Lleida table |
| L1112 | gencat_bus | L1112 | 706 | code | La Pobla de Segur - el Pont de Suert (Alsina Graells, 4 trips) | sure | data rule: ATM Lleida table |
| L1821 | gencat_bus | L1821 | 708 | code | Connexió Vall Fosca (Alsina Graells, 4 trips) | sure | data rule: ATM Lleida table |
| L0158 | gencat_bus | L0158 | 808 | code | La Coma - Berga (Alsina Graells, 4 trips) | sure | data rule: ATM Lleida table |
| L0801 | gencat_bus | L0801 | 310 | code | Torà - Guissona - Tàrrega (Cots Alsina, 4 trips) | likely | data rule: ATM Lleida table |
| L1749 | gencat_bus | L1749 | 318 | code | Sant Guim de Freixenet - Bellmunt de Segarra (Cots Alsina, 4 trips) | likely | data rule: ATM Lleida table |
| L0730 | gencat_bus | L0730 | 312 | code | Montornès de Segarra - Tàrrega (Autocars Agramunt, 3 trips) | sure | data rule: ATM Lleida table |
| L0395 | gencat_bus | L0395 | 801 | code | La Farga de Moles - Lleida (Alsina Graells, 3 trips) | sure | data rule: ATM Lleida table |
| L0010 | gencat_bus | L0010 | 203 | code | Balaguer - Albesa (Miguel Gamón, 2 trips) | sure | data rule: ATM Lleida table |
| L0064 | gencat_bus | L0064 | 302 | code | Barbens - Tàrrega (Autocars del Pla, 2 trips) | sure | data rule: ATM Lleida table |
| L1841 | gencat_bus | L1841 | 316 | code | Seana - Bellpuig - Els Omells de Na Gaia (Autocars del Pla, 2 trips) | sure | data rule: ATM Lleida table |
| L1845 | gencat_bus | L1845 | 317 | code | Rocallaura - Bellpuig (Autocars del Pla, 2 trips) | sure | data rule: ATM Lleida table |
| L0581 | gencat_bus | L0581 | 402 | code | Raimat - Almacelles (Autocars Morell, 2 trips) | sure | data rule: ATM Lleida table |
| L0248 | gencat_bus | L0248 | 506 | code | Cervera - Santa Coloma de Queralt - Cervera (Cots Alsina, 2 trips) | sure | data rule: ATM Lleida table |
| L1752 | gencat_bus | L1752 | 510 | code | Mont-roig - Cervera (Cots Alsina, 2 trips) | sure | data rule: ATM Lleida table |
| L1750 | gencat_bus | L1750 | 511 | code | Tarroja de Segarra - Sant Ramon (Cots Alsina, 2 trips) | sure | data rule: ATM Lleida table |
| L1791 | gencat_bus | L1791 | 512 | code | Sant Pere dels Arquells - Sant Antolí (Cots Alsina, 2 trips) | sure | data rule: ATM Lleida table |
| L1754 | gencat_bus | L1754 | 513 | code | El Mas de Bondia - Cervera (Cots Alsina, 2 trips) | sure | data rule: ATM Lleida table |
| L1730 | gencat_bus | L1730 | 202 | code | Menàrguens - Balaguer (Alsina Graells, 2 trips) | likely | data rule: ATM Lleida table |
| L0570 | gencat_bus | L0570 | 307 | code | Ponts - Torà - Manresa (Alsina Graells, 2 trips) | likely | data rule: ATM Lleida table |
| L1756 | gencat_bus | L1756 | 319 | code | Torrefeta - Concabella (Cots Alsina, 2 trips) | likely | data rule: ATM Lleida table |
| L1647 | gencat_bus | L1647 | 709 | code | Sort - Espot (Alsina Graells, 2 trips) | likely | data rule: ATM Lleida table |
| L1589 | gencat_bus | L1589 | 303 | code | Mollerussa - Sidamon (Autocars Salvia, 1 trips) | sure | data rule: ATM Lleida table |

(101 also covers e2; L1649 already shows e2. 117 = e6, L1870 already shows e6. 502 = L2268, already right.)

## Missing lines
| code | name, ends | company | runs when | evidence | timetable file | sure or likely |
|---|---|---|---|---|---|---|
| e17 | Barcelona - Vallirana | Soler i Sauret | 41 trips in file | gencat_bus.db L1724 "(e17) Barcelona - Vallirana"; absent from lines.tsv; Wikipedia lists e17 with 1.7 M riders (2024); docs/tracking/lines.json has it tracked on 22 Dec | gencat_bus.db | sure missing |
| L57M | Barcelona (F.Macià) - Avinyonet per autopista | Soler i Sauret | 42 trips | gencat_bus.db L1085; absent from lines.tsv | gencat_bus.db | sure missing (only L57 and L57A shown) |
| (567) | Vallirana - Molins - Hospital Broggi - Barcelona | Soler i Sauret, SA | 40 trips | gencat_bus.db L1038; absent | gencat_bus.db | sure missing |

13-missing-lines.md says e17 is "Listed": no longer true in lines.tsv. None of the three is in 13-missing-lines.explained.json.
Probable cause (not proven): the newly added atm_urban SSI_649 (L57A) is treated by busdedup.go `twinOfTownLine` as a town line (every atm_urban line is), so any Generalitat route with 90% of its stops on it is hidden. The db copies here have no SSI_649, so I could not measure the overlap. Fix to try: exclude the SSI_ motorway routes from twinOfTownLine, as cross-border ones are.

No other gap: of the other 270 gencat routes with trips that are not listed, 266 are named in 13-missing-lines.explained.json; the other four are L1423 and L1865 (the known Banyoles and la Bisbal twins, correctly hidden) and L1125, L1120 (100% of stops on moventis_sarfa 2 and 75). Exprés.cat per Wikipedia (e1-e27, e15.3, Tarragona e1-e7, Girona e1-e6, Lleida e1-e6): all present under some badge except e17 (e15.3, Girona e3 and e6 are mislabeled above). New 2026 lines checked and listed: 502, 465 Mediona, e26, L63, 760, 761, 753.

## Patterns
1. Internal id as badge: 470 lines. A public code was found for 89: 79 from ATM Lleida, plus L6, L16, R1-R5 (5), R1/R2 Llémena (2), R2 Empordà (1). (Separately, 6 TA codes and 2 "E" codes fix lines that are not L####.) About 381 have no public code in anything I could open. Largest groups: see counts below.
2. What to show without a public code: no number. A generic "Interurbà" / bus-icon badge with the ends as the title; keep L0183 searchable and show it in line details as "Codi intern Generalitat". Exception to check: Monbus's own website uses the number (app/monbus.go maps site code "0371" to L0371), so for Monbus it may be what riders see; whether it is on the bus is unverified.
3. Rule for code in long_name: gencatbus.go only reads "(code)", "Exprés.cat eN" and leading digits. Add: leading `L\d{1,2} ` / `NL\d ` / `R\d[- ]Clic.cat`, and "(Clic.cat) TA\d". Never leave "Clic.cat" as a badge: it is a service brand. 11 lines show it; 6 get TA codes, the other 5 (L1881, L1834, L1835, L1840, L1838) have no code in the file.
4. ATM Lleida table: a static id -> code map (79 entries, above). A matching source for Camp de Tarragona or Girona would likely fix many more; not obtained.
5. Shared codes: 101 codes are used by more than one line (294 lines in all), mostly legitimate town reuse (L1 is on 11 lines, L2 10, L3 8). Cross-line collisions in gencat (e1-e6 in four provinces, N2, L68, L2e) are real public codes: keep, and rely on the company/town in the list. 902 (two HIFE lines) and L68 (L0820, L1738, both Empresa Plana Vilafranca-Vilanova) are variants of one public line: merge-able.
6. Duplicates between providers (both directions >= 80%, both listed): only the two Andorra pairs above. Not comparable: sagales (no db) and moventis "moventis" provider.
7. Persons as companies: 62 lines, 43 holders (Pallars, Alt Urgell, Segrià... one or two stops pairs, a few trips). The names are exactly those of the Generalitat's agency table, so not invented; they are individual licence holders (likely rural taxi / on-demand, not verified). They are personal names: consider the label "Transport rural a la demanda" or "Operador local" with the holder only in details.
8. Legal forms vs brands: "Autocares R. Font i Marfina Bus", "17 Bages Bus" and "25 Osona Bus" (Sagalés companies: the 17 Bages agency_url is sagales.com; 25 Osona not verified), "Ferrocarriles y Transportes", "Companyia del Ferrocarril d'Olot a Girona" are registry names; only the Marfina/La Vallesana and Bages cases have some evidence.

Companies of the internal-id lines (count):
- 89 Alsina Graells
- 59 Empresa Plana
- 45 TEISA
- 37 HIFE
- 36 Monbus (La Hispano Igualadina)
- 19 Cots Alsina
- 10 Hispano Hilarienca
- 10 Cintoi Bus

## Not verified
- Public codes for HIFE, Empresa Plana, TEISA, Monbus, Cots Alsina, Hilarienca lines outside Lleida. HIFE's line page needs script; TEISA's PDFs are disallowed by robots and its timetable page shows towns, no codes.
- ATM Lleida codes 306, 403, 702, 710 (no confident gencat match; PDFs fetched but not mapped), 120-122 and 401 are listed by Moventis Lleida. 307 = L0570 is weak (ends only).
- Whether Lleida codes are printed on the buses (official ATM list, no photo seen).
- Ownership changes (mergers, lost concessions) for Soler i Sauret, Cintoi, Hispano Llacunense, Montferri, Autocorb, TGO, Masats, Alsina Graells brand: nothing found; no claim made.
- e15.3 = L2209 rests on departure times from a search summary.

## Covered / not covered
- Covered: all 659 gencat_bus rows against long_name; all gencat routes with trips that are not listed; stop comparison of 1,209 listed lines that have a db; ATM Lleida code list; Wikipedia exprés.cat tables.
- Not read, by rule: atmcamptarragona.cat and territori.gencat.cat (robots "Disallow: /"); govern.cat and 3cat.cat (403). empresaplana.cat's robots.txt disallows ClaudeBot: I fetched its home page once (both host names) before reading the rules to the end, then stopped and used nothing from it.
- Not covered: ATM Girona line codes (no list found on atmgirona.cat), ATM Barcelona / Central Catalunya code lists, mou-te, colours/groups, the atm_urban lines' labels, sagales and AMB labels.

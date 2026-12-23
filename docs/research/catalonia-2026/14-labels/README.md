# Wrong labels and missing lines (23 December 2026)

Four researchers compared the 1,524 lines production listed at 12:50 with the operators' own pages and the imported timetables. Their full tables, with the evidence for each line, are next to this file. Only the points under *Checked twice* were checked again; take the rest as leads with a source, not as facts.

| File | Area |
| --- | --- |
| [barcelona-and-rail.md](barcelona-and-rail.md) | AMB, TMB, TRAM, FGC, Rodalies, Vallès, Baix Llobregat |
| [girona-and-centre.md](girona-and-centre.md) | Girona, Maresme, Osona, Bages, Sagalés, TEISA, Sarfa |
| [tarragona-lleida-penedes.md](tarragona-lleida-penedes.md) | Tarragona, Lleida, Ebre, Aran, Penedès, Garraf, Anoia |
| [generalitat-buses.md](generalitat-buses.md) | The Generalitat's 659 lines as a whole, with the public codes of 79 Lleida lines |
| [amb-official-names.tsv](amb-official-names.tsv) | AMB's own name for 139 of its 140 lines |

## Checked twice

- **Sant Cugat and Valldoreix** (28 lines): the ATM's file (NAP 2059) of 23 December, 05:24, no longer has them; only `SAB_690` is left of Sarbus. Moventis' own file lost them the day before. 15 come back from moventis.es, read one by one; `L2C`, Valldoreix' `V1`–`V4.2` and the on-demand `TAD LP` and `TAD CT` have no source now.
- **e17** Barcelona – Vallirana and **567** Vallirana – Barcelona were hidden as copies of L57A, which was added the same day and uses the same road. Fixed in `app/busdedup.go`. L57M is the same line as L57A, and stays hidden.
- **Tarragona** (EMT) changed its network on 22 December: 21 and 23 are now one line, 3 took over 30, and other lines changed. Its own file and the ATM's still have the old network, so what we show there is out of date.

## Faults that repeat

| Fault | Lines | What would fix it |
| --- | --- | --- |
| The Generalitat's internal number shown as the line's code (`L0183`) | 470 | 89 have a public code (79 in ATM Lleida's list, 10 in the line's own name); show no number for the rest. Monbus may use these numbers in public: not verified |
| A made-up town prefix in the code (`VAL-L1diss`, `ARAN-Bos-Bau`) | 97 | Show `L1`; the town is already in the name |
| AMB names that are only two towns, or "Circular" | 140 | AMB's own names, in the file above |
| People's names shown as the company | 62 | They are the licence holders in the Generalitat's file; a general label in the list |
| One line listed once per direction or kind of day | about 20 | Join them (Vandellòs, Valls, Andorra, Maçanet, Súria) |
| "Clic.cat" as the code | 11 | 6 have a code in their name (`TA1`–`TA6`) |
| Rodalies named after a partial trip (R11, R13, R14, R15, RG1) | 5 | A fixed table of ends |

## Missing

Val d'Aran's main bus (Baqueira – Vielha – Les; the timetable found is of 2023), Tarragona `L20`, Vilanova `L25`, Caldes de Montbui `270` and `271` (Sagalés), Castellbisbal `CS5` and `CS6` (on demand). Less certain: Terrassa's `L18 Flex` and `CSNY` in Sant Andreu de la Barca.

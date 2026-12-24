<!-- Written by scripts/tracking_inventory.js; do not edit by hand. -->

# Bus Interurbà (Generalitat)

`gencat_bus`, 637 lines, checked on 2026-12-22. [All providers](../TRACKING.md)

- **Positions:** none of its own; GPS from the AMB app for the lines that enter the Barcelona area; estimated from the predictions of its website for Monbus.
- **Delays:** Monbus: the delay its website gives; the lines in the AMB app: where the GPS says the bus is against its trip in the timetable.
- **Delays kept in:** file, 7 days.
- **Real speeds:** only the lines in the AMB app, a file with 5 weeks of totals.
- **Missing:** The largest gap. The Generalitat publishes timetables only, so each company needs its own source. Monbus is the first with one; what the others have was looked at company by company on 24 December 2026 (docs/DATA_SOURCES.md, section 3).

GPS, no delays: 17 · Live source, nothing seen: 21 · Live times on request: 5 · Timetable only: 594

| Line | Name | Company | Tracked by | GPS seen | Estimated seen | Delays in 7 days | Average (min) |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 567 (L1038) | Vallirana-Molins-Hospital Broggi-Barcelona | Soler i Sauret | GPS, no delays | 2026-12-22 |  |  |  |
| 575 (L1877) | Vallirana-Cervelló-Sant Boi de L. (Hospital) | Soler i Sauret | GPS, no delays | 2026-12-22 |  |  |  |
| 620 (L0602) | Ripollet - Barcelona per carretera | Autocares R. Font | GPS, no delays | 2026-12-22 |  |  |  |
| 685 (L1427) | Can Tiana - Ripollet - Montcada (CAP) | Autocares R. Font | GPS, no delays | 2026-12-22 |  |  |  |
| e4 (L0119) | Barcelona - Ripollet | Autocares R. Font | GPS, no delays | 2026-12-22 |  |  |  |
| e17 (L1724) | Barcelona - Vallirana | Soler i Sauret | GPS, no delays | 2026-12-22 |  |  |  |
| e20 (L1762) | Barcelona-St. Vicenç Horts-Torrelles Llobr. | Soler i Sauret | GPS, no delays | 2026-12-22 |  |  |  |
| L50 (L0075) | Barcelona (Collblanc) - Avinyonet | Soler i Sauret | GPS, no delays | 2026-12-22 |  |  |  |
| L51 (L1076) | Barcelona (B.Aires)-St.Feliu de Llobregat | Soler i Sauret | GPS, no delays | 2026-12-22 |  |  |  |
| L57 (L0078) | Barcelona (F.Macià) - Avinyonet del P. | Soler i Sauret | GPS, no delays | 2026-12-22 |  |  |  |
| L60 (L0654) | Sant Feliu L.-Sant Vicenç H.-Molins de Rei | Soler i Sauret | GPS, no delays | 2026-12-22 |  |  |  |
| L61 (L0077) | Barcelona-Molins de Rei-Sant Boi de Llobregat | Soler i Sauret | GPS, no delays | 2026-12-22 |  |  |  |
| L62 (L0076) | BCN(Collblanc)-St.Vicenç H.-Torrelles L. | Soler i Sauret | GPS, no delays | 2026-12-22 |  |  |  |
| L64 (L0103) | Barcelona (Francesc Macià) - Martorell | Soler i Sauret | GPS, no delays | 2026-12-22 |  |  |  |
| L65 (L1092) | Sant Just Desvern (Walden) - Martorell | Soler i Sauret | GPS, no delays | 2026-12-22 |  |  |  |
| L69 (L1100) | BCN(F.Macià)-Martorell autop. fins Pallejà | Soler i Sauret | GPS, no delays | 2026-12-22 |  |  |  |
| L71 (L1581) | Torrelles de L. - Sant Vicenç dels Horts | Soler i Sauret | GPS, no delays | 2026-12-22 |  |  |  |
| 490 (L1893) | Vilafranca del Penedès - Campus UAB | Monbus (La Hispano Igualadina) | Live source, nothing seen |  |  |  |  |
| 502 (L2268) | Guissona - Cervera | Monbus (La Hispano Igualadina) | Live source, nothing seen |  |  |  |  |
| 530 (L1492) | Manresa - Monistrol - Olesa - Barcelona | Monbus (La Hispano Igualadina) | Live source, nothing seen |  |  |  |  |
| e5 (L1605) | Barcelona - Igualada | Monbus (La Hispano Igualadina) | Live source, nothing seen |  |  |  |  |
| e6 (L1625) | Barcelona - Vilafranca del Penedès | Monbus (La Hispano Igualadina) | Live source, nothing seen |  |  |  |  |
| e22 (L1792) | Barcelona - Manresa | Monbus (La Hispano Igualadina) | Live source, nothing seen |  |  |  |  |
| e23 (L1793) | Barcelona - Olesa de Montserrat | Monbus (La Hispano Igualadina) | Live source, nothing seen |  |  |  |  |
| e24 (L1990) | Esparreguera - Barcelona | Monbus (La Hispano Igualadina) | Live source, nothing seen |  |  |  |  |
| e25 (L2159) | Vilanova i la Geltrú-Vilafranca del Penedès-Igualada | Monbus (La Hispano Igualadina) | Live source, nothing seen |  |  |  |  |
| L0087 | Barcelona-Centre Penitenciari Can Brians | Monbus (La Hispano Igualadina) | Live source, nothing seen |  |  |  |  |
| L0220 | Carme - Igualada | Monbus (La Hispano Igualadina) | Live source, nothing seen |  |  |  |  |
| L0256 | Coma-ruga - el Vendrell - Barcelona | Monbus (La Hispano Igualadina) | Live source, nothing seen |  |  |  |  |
| L0309 | Font-rubí - Vilafranca del Penedès | Monbus (La Hispano Igualadina) | Live source, nothing seen |  |  |  |  |
| L0361 | Guissona - Igualada - Barcelona | Monbus (La Hispano Igualadina) | Live source, nothing seen |  |  |  |  |
| L0371 | Igualada - Barcelona pel Bruc | Monbus (La Hispano Igualadina) | Live source, nothing seen |  |  |  |  |
| L0373 | Igualada - Barcelona per Capellades | Monbus (La Hispano Igualadina) | Live source, nothing seen |  |  |  |  |
| L0382 | Igualada - Campus UAB | Monbus (La Hispano Igualadina) | Live source, nothing seen |  |  |  |  |
| L0531 | Olesa de Bonesvalls - Vilafranca del Penedès | Monbus (La Hispano Igualadina) | Live source, nothing seen |  |  |  |  |
| L0568 | Pontons - Vilafranca del Penedès - Barcelona | Monbus (La Hispano Igualadina) | Live source, nothing seen |  |  |  |  |
| L1110 | Moja - Vilafranca del Penedès | Monbus (La Hispano Igualadina) | Live source, nothing seen |  |  |  |  |
| L1114 | Urbà d'Esparreguera | Monbus (La Hispano Igualadina) | Live source, nothing seen |  |  |  |  |
| L0968 | Salt - Girona | TEISA | Live times on request |  |  |  |  |
| L1383 | Salt - hospital de Salt - Girona | TEISA | Live times on request |  |  |  |  |
| L1665 | L6 Sarrià de Ter - Girona - Vila-roja | TEISA | Live times on request |  |  |  |  |
| L1800 | Salt - Girona - UdG | TEISA | Live times on request |  |  |  |  |
| L2021 | L16 Sant Julià de Ramis - Sarrià de Ter - Girona - Vila-roja | TEISA | Live times on request |  |  |  |  |
| 212 213 (L0128) | Santa Maria d'Oló - Barcelona | Ferrocarriles y Transportes | Timetable only |  |  |  |  |
| 310 (L2204) | Calafell Segur de Calafell - Cunit - Cubelles- Barcelona | Cintoi Bus | Timetable only |  |  |  |  |
| 411 (L2205) | El Vendrell- Barcelona | Monbus (La Hispano Igualadina) | Timetable only |  |  |  |  |
| 443 (L0746) | Tona - Vic | 25 Osona Bus | Timetable only |  |  |  |  |
| 465 (L2225) | Mediona - Sant Sadurní d'Anoia | La Hispano Llacunense | Timetable only |  |  |  |  |
| 560 (L0899) | Corbera de Llobr.-la Palma-Molins de Rei | Autocorb | Timetable only |  |  |  |  |
| 566 (L1633) | Corbera-la Palma-Molins-Hospital Broggi | Autocorb | Timetable only |  |  |  |  |
| 621 (L1523) | Barcelona - Polígon Industrial Santiga | Autocares R. Font | Timetable only |  |  |  |  |
| 690 (L0047) | Badalona-Sta.Coloma G.-Ripollet-UAB | Autocares R. Font | Timetable only |  |  |  |  |
| 902 (L0112) | Olesa de Bonesvalls-Begues-Barcelona | HIFE | Timetable only |  |  |  |  |
| 902 (L0530) | Olesa de Bonesvalls-Begues-Gavà | HIFE | Timetable only |  |  |  |  |
| 1090 (L0669) | Sant Sadurní d'Anoia-Vilafranca del P. | Autocars Vendrell | Timetable only |  |  |  |  |
| 1091 (L0465) | Cantallops - l'Ordal - Vilafranca | Autocars Vendrell | Timetable only |  |  |  |  |
| 1092 (L0710) | Subirats - Sant Sadurní d'Anoia | Autocars Vendrell | Timetable only |  |  |  |  |
| 1120 (L0387) | la Múnia - Vilafranca del Penedès | Bus Castellví | Timetable only |  |  |  |  |
| 1125 (L0253) | Clariana - Vilafranca del Penedès | Bus Castellví | Timetable only |  |  |  |  |
| 1128 (L0405) | Maset dels Cosins - Vilafranca del Penedès | Bus Castellví | Timetable only |  |  |  |  |
| C1 (L0215) | Capellades - Estació d'FGC | Montferri Hermanos | Timetable only |  |  |  |  |
| C3Connect (L0305) | Figueres - La Jonquera - El Voló | TEISA | Timetable only |  |  |  |  |
| C4Connect (L0466) | Figueres-Maçanet de Cabrenys-Sant Llorenç de C | TEISA | Timetable only |  |  |  |  |
| C5Connect (L1861) | Camprodon - Molló - Prats de Molló | TEISA | Timetable only |  |  |  |  |
| C6 (L0231) | Castellbisbal - Rubí | Transportes Generales de Olesa | Timetable only |  |  |  |  |
| CB1 (L0213) | Can Ros - Capellades | Montferri Hermanos | Timetable only |  |  |  |  |
| Clic.cat (L1834) | Girona-St. Gregori-Canet d'Adri-Llorà | Hispano Hilarienca | Timetable only |  |  |  |  |
| Clic.cat (L1835) | Girona-Sarrià de Ter-St. Julià de Ramis (el Golf) | TEISA | Timetable only |  |  |  |  |
| Clic.cat (L1838) | Pla de l'Estany/Mieres | TEISA | Timetable only |  |  |  |  |
| Clic.cat (L1840) | Pla de l'Estany/Can Puig | TEISA | Timetable only |  |  |  |  |
| Clic.cat (L1881) | Olot-Ridaura-Les Preses-la Vall d'en Bas | TEISA | Timetable only |  |  |  |  |
| Clic.cat (L2170) | TA1 Prat de Compte - El Pinell de Brai - Gandesa | HIFE | Timetable only |  |  |  |  |
| Clic.cat (L2171) | TA2 Arnes - Horta de St. Joan - Bot - Gandesa | HIFE | Timetable only |  |  |  |  |
| Clic.cat (L2172) | TA3 Caseres - Gandesa | HIFE | Timetable only |  |  |  |  |
| Clic.cat (L2173) | TA4 Batea - Gandesa | HIFE | Timetable only |  |  |  |  |
| Clic.cat (L2174) | TA5 La Pobla Massaluca - Vilalba dels Arcs - Gandesa | HIFE | Timetable only |  |  |  |  |
| Clic.cat (L2175) | TA6 La Fatarella - Corbera d'Ebre - Gandesa | HIFE | Timetable only |  |  |  |  |
| e1 (L0326) | Olot - Girona i Girona - Banyoles - Olot | TEISA | Timetable only |  |  |  |  |
| e1 (L1629) | El Vendrell - Torredembarra - Tarragona | Autocars del Penedès | Timetable only |  |  |  |  |
| e2 (L1631) | Tarragona - Valls | Empresa Plana | Timetable only |  |  |  |  |
| e2 (L1649) | Lleida-Alfarràs | Miguel Gamón | Timetable only |  |  |  |  |
| E2 (L0440) | l'Estartit - Torroella de Montgrí - Verges - Cervià - Girona | Autocars Martí Pi (AMPSA) | Timetable only |  |  |  |  |
| e3 (L1657) | Tortosa - Amposta - La Ràpita - Les Cases - Alcanar | HIFE | Timetable only |  |  |  |  |
| e3 (L1766) | Lleida-Alcarràs | Miguel Gamón | Timetable only |  |  |  |  |
| e4 (L0026) | Alpicat - Lleida | Autocars Morell | Timetable only |  |  |  |  |
| e4 (L1700) | Tarragona - Reus | Monbus (La Hispano Igualadina) | Timetable only |  |  |  |  |
| e5 (L1532) | Almacelles-Lleida | Empresa Lax | Timetable only |  |  |  |  |
| e5 (L1726) | Reus - Salou | Empresa Plana | Timetable only |  |  |  |  |
| e5 (L1765) | Girona-Sta. Coloma-St. Hilari - Arbúcies | Hispano Hilarienca | Timetable only |  |  |  |  |
| e6 (L1729) | Tarragona - Vila-seca - Salou | Empresa Plana | Timetable only |  |  |  |  |
| e6 (L1870) | Les Borges Blanques - Lleida | Alsina Graells | Timetable only |  |  |  |  |
| e7 (L1737) | Tarragona - Cambrils | Empresa Plana | Timetable only |  |  |  |  |
| e8 (L0260) | Barcelona - Corbera de Llobregat | Autocorb | Timetable only |  |  |  |  |
| e8 (L2269) | Montblanc - Valls - Tarragona | Empresa Plana | Timetable only |  |  |  |  |
| e9 (L2275) | Deltebre - Sant Jaume d'Enveja - Amposta - Tortosa | HIFE | Timetable only |  |  |  |  |
| e14 (L1045) | Barcelona - Sant Pere de Ribes | Cintoi Bus | Timetable only |  |  |  |  |
| e15.1 (L0140) | Barcelona (Gran Via)-Vilanova i la Geltrú | Cintoi Bus | Timetable only |  |  |  |  |
| e15.2 (L1781) | Barcelona (Diagonal) - Vilanova i la Geltrú | Cintoi Bus | Timetable only |  |  |  |  |
| e16 (L0129) | Barcelona - Sitges | Cintoi Bus | Timetable only |  |  |  |  |
| e18 (L1149) | Barcelona-Sant Sadurní d'Anoia-la Llacuna | La Hispano Llacunense | Timetable only |  |  |  |  |
| e27 (L1731) | Sant Llorenç d'Hortons - Gelida - Barcelona | La Hispano Llacunense | Timetable only |  |  |  |  |
| H1 (L0367) | Hostalets de Pierola - Piera (FGC) | Montferri Hermanos | Timetable only |  |  |  |  |
| H2 (L0366) | Hostalets de Pierola - Piera (CAP) | Montferri Hermanos | Timetable only |  |  |  |  |
| H3 (L1510) | els Hostalets de Pierola - Esparreguera | Montferri Hermanos | Timetable only |  |  |  |  |
| L0 (L1671) | Hospital Vendrell-EA-Torreb-Coma-ruga-Francàs | Autocars del Penedès | Timetable only |  |  |  |  |
| L1 (L0689) | Urbà de Cambrils: línia llevant | Empresa Plana | Timetable only |  |  |  |  |
| L1 (L0946) | Urbà de Corbera: Cases Pairals | Autocorb | Timetable only |  |  |  |  |
| L1 (L1543) | Urbà de Berga: Circuït interior | Alsina Graells | Timetable only |  |  |  |  |
| L1 (L1610) | Tortosa - Jesús - Roquetes | HIFE | Timetable only |  |  |  |  |
| L1 (L1784) | ValliBus: les Bassioles | Soler i Sauret | Timetable only |  |  |  |  |
| L1 (L1847) | Urbà Vila-seca: Vila-seca – La Pineda | Empresa Plana | Timetable only |  |  |  |  |
| L1e (L1676) | Eden Parc-Oasi-Muntanyeta-Nou Vendrell | Autocars del Penedès | Timetable only |  |  |  |  |
| L1p (L1675) | Eden-Oasi-Muntanyeta-Vendrell | Autocars del Penedès | Timetable only |  |  |  |  |
| L2 (L0688) | Urbà de Cambrils: línia ponent | Empresa Plana | Timetable only |  |  |  |  |
| L2 (L0906) | Urbà de Corbera: Corbera - St. Andreu Barca | Autocorb | Timetable only |  |  |  |  |
| L2 (L1672) | Hospital Vendrell-EA-Coma-ruga-Garrofers | Autocars del Penedès | Timetable only |  |  |  |  |
| L2 (L1744) | Urbà de Berga: Avià - Berga | Alsina Graells | Timetable only |  |  |  |  |
| L2 (L1786) | ValliBus: Selva Negra i el Mas de les Fonts | Soler i Sauret | Timetable only |  |  |  |  |
| L2 (L1848) | Urbà Vila-seca: Centre – Miramar – Estació | Empresa Plana | Timetable only |  |  |  |  |
| L2e (L1674) | (L. Escolar Mixt Urbà "ESO i conjunta Muntanya/Platja) Roda Berà-Creixell-Francàs | Autocars del Penedès | Timetable only |  |  |  |  |
| L2e (L1678) | Torreblanca-Garrofers-Masos-Francàs-St. Salv | Autocars del Penedès | Timetable only |  |  |  |  |
| L2p (L1679) | Oasi-Muntanyeta-Centre-Nou Vendrell | Autocars del Penedès | Timetable only |  |  |  |  |
| L3 (L0941) | Urbà de Corbera: el Bon Repòs - l'Amunt | Autocorb | Timetable only |  |  |  |  |
| L3 (L1745) | Urbà de Berga: Casampons | Alsina Graells | Timetable only |  |  |  |  |
| L3 (L1785) | ValliBus: el Lledoner | Soler i Sauret | Timetable only |  |  |  |  |
| L3 (L2222) | Urbà Vila-seca: Estació – Centre – Miramar | Empresa Plana | Timetable only |  |  |  |  |
| L3e (L1681) | Coma-ruga-Sant Salvador | Autocars del Penedès | Timetable only |  |  |  |  |
| L3p (L1682) | Torreblanca-Masos-Francàs-St. Salvador | Autocars del Penedès | Timetable only |  |  |  |  |
| L4 (L0943) | Urbà de Corbera: la Creu de l'Aragall | Autocorb | Timetable only |  |  |  |  |
| L4 (L2224) | Urbà Vila-seca: Vila-seca – Centre Comercial | Empresa Plana | Timetable only |  |  |  |  |
| L4e (L1677) | Mas Gual-Tancat-Botafoc-Nou Vendrell | Autocars del Penedès | Timetable only |  |  |  |  |
| L5e (L1680) | Mas Levi-Cintoi-Muntanyeta-Eden Park | Autocars del Penedès | Timetable only |  |  |  |  |
| L0008 | El Pla de Sant Tirs - la Seu d'Urgell - Alàs | Alsina Graells | Timetable only |  |  |  |  |
| L0010 | Albesa - Balaguer | Miguel Gamón | Timetable only |  |  |  |  |
| L0011 | Albesa - Lleida | Miguel Gamón | Timetable only |  |  |  |  |
| L11 (L1849) | Urbà Vila-seca:La Pineda – Instituts | Empresa Plana | Timetable only |  |  |  |  |
| L0012 | Albet - la Seu d'Urgell | Ivan Porredón Antelo | Timetable only |  |  |  |  |
| L0019 | Alforja - Salou | Empresa Plana | Timetable only |  |  |  |  |
| L0020 | Almatret - Maials - Lleida | Alsina Graells | Timetable only |  |  |  |  |
| L0022 | Almenar - Balaguer | Miguel Gamón | Timetable only |  |  |  |  |
| L22 (L1850) | Urbà Vila-seca: P.I l'Alba – La Plana – Miramar – Estació | Empresa Plana | Timetable only |  |  |  |  |
| L0023 | Alòs d'Isil - Esterri d'Àneu | Víctor Rey Huguet | Timetable only |  |  |  |  |
| L0027 | Amer - Santa Coloma de Farners - Sils | TEISA | Timetable only |  |  |  |  |
| L0032 | Ansovell - la Seu d'Urgell | Enric Sirvent Faus | Timetable only |  |  |  |  |
| L33 (L2223) | Urbà Vila-seca: Estació – Centre – La Plana – P.I l'Alba – Miramar | Empresa Plana | Timetable only |  |  |  |  |
| L0034 | Arbolí - Alforja - Reus | Empresa Plana | Timetable only |  |  |  |  |
| L0035 | Arcalís - Sort | Marcos López Perona | Timetable only |  |  |  |  |
| L0036 | Ardèvol - Solsona | Alsina Graells | Timetable only |  |  |  |  |
| L0037 | Arduix - Arcavell - la Seu d'Urgell | Mario Ferrer Garcia | Timetable only |  |  |  |  |
| L0040 | Àreu - àrea de descans L-504, PK 3 | Autocars LLadós-Montaña | Timetable only |  |  |  |  |
| L0041 | Vall Ferrera - Sort | Josep M. Llor Bringue | Timetable only |  |  |  |  |
| L0043 | Ars - la Seu d'Urgell | Joaquim Puigdemasa Obiols | Timetable only |  |  |  |  |
| L0051 | Bagà - Ripoll | Transports Mir | Timetable only |  |  |  |  |
| L0053 | Baiasca - Sort | Motiland | Timetable only |  |  |  |  |
| L0056 | Balaguer - Tàrrega | Alsina Graells | Timetable only |  |  |  |  |
| L0057 | Balaguer - Lleida | Alsina Graells | Timetable only |  |  |  |  |
| L57M (L1085) | Barcelona (F.Macià)-Avinyonet per autop. | Soler i Sauret | Timetable only |  |  |  |  |
| L0058 | Estació de Balenyà - Taradell - Vic | Autocares Prat | Timetable only |  |  |  |  |
| L59 (L0506) | Rubí - el Papiol - Hospital Moisès Broggi | Transportes Generales de Olesa | Timetable only |  |  |  |  |
| L59A (L0670) | Sant Vicenç dels Horts - Terrassa (TAD) | Transportes Generales de Olesa | Timetable only |  |  |  |  |
| L0062 | Banyoles - Olot (per Mieres) | TEISA | Timetable only |  |  |  |  |
| L62M (L0655) | St.Feliu L.-Molins-St.Vicenç H.-Torrelles | Soler i Sauret | Timetable only |  |  |  |  |
| L0063 | Barbens - Lleida | Autocars del Pla | Timetable only |  |  |  |  |
| L0064 | Barbens - Tàrrega | Autocars del Pla | Timetable only |  |  |  |  |
| L0066 | Barcelona - Les | Alsina Graells | Timetable only |  |  |  |  |
| L66 (L1760) | Castellbisbal - Sant Andreu de la Barca | Transportes Generales de Olesa | Timetable only |  |  |  |  |
| L68 (L0820) | Vilanova i la Geltrú - Vilafranca del Penedès | Empresa Plana | Timetable only |  |  |  |  |
| L68 (L1738) | Vilanova i G.-Sitges-St.Pere de Ribes-Vilafranca | Empresa Plana | Timetable only |  |  |  |  |
| L0069 | Balaguer - Tàrrega - Barcelona | Alsina Graells | Timetable only |  |  |  |  |
| L72 (L0818) | Vilanova i la Geltrú-Sant Pere de Ribes-Sitges | Empresa Plana | Timetable only |  |  |  |  |
| L0074 | Santa Coloma de Queralt - Barcelona | La Hispano Llacunense | Timetable only |  |  |  |  |
| L76 (L0810) | Vilafranca del Penedès - Sitges per Olivella | Empresa Plana | Timetable only |  |  |  |  |
| L0092 | Barcelona - eth Pònt de Rei | Alsina Graells | Timetable only |  |  |  |  |
| L0101 | Lleida - Barcelona (inclou e1 Lleida - Cervera) | Alsina Graells | Timetable only |  |  |  |  |
| L0110 | Barcelona - Monestir de Montserrat | Autocares Julià | Timetable only |  |  |  |  |
| L0131 | Barcelona - Solsona - la Farga de Moles | Alsina Graells | Timetable only |  |  |  |  |
| L0153 | Bellmunt-Sant Guim de Freixenet-Gàver-Cervera | Cots Alsina | Timetable only |  |  |  |  |
| L0156 | Berga - Borredà - Ripoll | Alsina Graells | Timetable only |  |  |  |  |
| L0157 | Viladomiu Nou - Gironella - Berga | Alsina Graells | Timetable only |  |  |  |  |
| L0158 | La Coma - Berga | Alsina Graells | Timetable only |  |  |  |  |
| L0163 | Bus Transversal Garrotxa (Besalú-Castellfollit-Olot-Sant Esteve-les Planes) | TEISA | Timetable only |  |  |  |  |
| L0164 | Bescaran - la Seu d'Urgell | Laura Campi Giró | Timetable only |  |  |  |  |
| L0165 | Sanaüja - Guissona | Cots Alsina | Timetable only |  |  |  |  |
| L0173 | BM Cambrils - Salou - Vila-seca - Bonavista | Empresa Plana | Timetable only |  |  |  |  |
| L0174 | BM Cambrils - Salou - Vila-seca - Reus | Empresa Plana | Timetable only |  |  |  |  |
| L0177 | BM Cambrils-Reus per Salou (Pl.Europa) i Vilafort. | Empresa Plana | Timetable only |  |  |  |  |
| L0183 | les Borges Blanques-Guimerà-Igualada-Barcelona | Monbus (La Hispano Igualadina) | Timetable only |  |  |  |  |
| L0184 | Bovera - Lleida | Alsina Graells | Timetable only |  |  |  |  |
| L0185 | Bresca - Sort | David Roque García | Timetable only |  |  |  |  |
| L0186 | Burg - Sort | Xavier Marco Agulló | Timetable only |  |  |  |  |
| L0188 | Cabó - Organyà | Autocars Vilà Betriu | Timetable only |  |  |  |  |
| L0193 | Calbinyà - la Seu d'Urgell | Casimiro Porta Vilanova | Timetable only |  |  |  |  |
| L0206 | Cambrils BM - Reus | Empresa Plana | Timetable only |  |  |  |  |
| L0207 | Cambrils-Salou per Vilafortuny | Empresa Plana | Timetable only |  |  |  |  |
| L0208 | Camprodon - Barcelona | TEISA | Timetable only |  |  |  |  |
| L0210 | Camprodon - Olot | TEISA | Timetable only |  |  |  |  |
| L0216 | Urbà de Piera: Piera (FGC) - Capellades | Montferri Hermanos | Timetable only |  |  |  |  |
| L0217 | Capolat - Berga (TAD) | Alsina Graells | Timetable only |  |  |  |  |
| L0219 | Escàs-Caregue - Rialp- Sort | Joan Bellera Bellera | Timetable only |  |  |  |  |
| L0223 | Castell de l'Areny - Vilada - Berga (TAD) | Alsina Graells | Timetable only |  |  |  |  |
| L0225 | La Pobla de Lillet-Berga-Manresa-Barcelona | Alsina Graells | Timetable only |  |  |  |  |
| L0226 | Castellar n'Hug - Guardiola de Berguedà (TAD) | Alsina Graells | Timetable only |  |  |  |  |
| L0235 | Castells - la Seu d'Urgell | Joan Vernet Graell | Timetable only |  |  |  |  |
| L0243 | Torà - Sant Ramon - Cervera - Tàrrega | Cots Alsina | Timetable only |  |  |  |  |
| L0245 | Cervera - Agramunt - Lleida | Alsina Graells | Timetable only |  |  |  |  |
| L0246 | Cervera - l'Ametlla de Segarra - Cervera | Cots Alsina | Timetable only |  |  |  |  |
| L0247 | Sant Guim de Freixent - Montpalau - Cervera | Cots Alsina | Timetable only |  |  |  |  |
| L0248 | Cervera - Santa Coloma de Queralt - Cervera | Cots Alsina | Timetable only |  |  |  |  |
| L0254 | Oliana - Coll de Nargó - la Seu d'Urgell | Alsina Graells | Timetable only |  |  |  |  |
| L0257 | Constantí - el far de Salou | Empresa Plana | Timetable only |  |  |  |  |
| L0267 | Aiguaviva - l'Atalaia - Sant Jaume dels Domenys | Autocares Ízaro | Timetable only |  |  |  |  |
| L0268 | El Bruc (Montserrat Park)-Esparreguera-Martorell | Monbus (La Hispano Igualadina) | Timetable only |  |  |  |  |
| L0270 | Tarragona-El Catllar prolongació La Riera de Gaià | Empresa Plana | Timetable only |  |  |  |  |
| L0279 | Els Arenys - el Querforadat - la Seu d'Urgell | Aurora Cadena Coma | Timetable only |  |  |  |  |
| L0281 | Escós - Sort | Joan Bellera Bellera | Timetable only |  |  |  |  |
| L0284 | Espinalbet - Berga (TAD) | Alsina Graells | Timetable only |  |  |  |  |
| L0287 | Estaron - Esterri d'Àneu | Pilar de Matias Blazquez | Timetable only |  |  |  |  |
| L0288 | Esterri d'Àneu - Àger - Lleida | Alsina Graells | Timetable only |  |  |  |  |
| L0290 | Esterri de Cardós - Ainet de Cardós | Serveis Turístics Gabriel | Timetable only |  |  |  |  |
| L0291 | Vall de Cardós - Sort | Serveis Turístics Gabriel | Timetable only |  |  |  |  |
| L0292 | Eth Pònt de Rei - Lleida | Alsina Graells | Timetable only |  |  |  |  |
| L0295 | Falset - Móra d'Ebre (hospital) | Transports Públics del Priorat i Doménech | Timetable only |  |  |  |  |
| L0296 | Farrera - àrea de descans L-504, PK 3 | Josep M. Llor Bringue | Timetable only |  |  |  |  |
| L0297 | Farrera - Llavorsí | Josep M. Llor Bringue | Timetable only |  |  |  |  |
| L0298 | Fígols - la Rodonella - Berga (TAD) | Alsina Graells | Timetable only |  |  |  |  |
| L0301 | Figueres - Banyoles (per Esponellà) | TEISA | Timetable only |  |  |  |  |
| L0313 | Garriguella - Figueres | Ampurdan Bus | Timetable only |  |  |  |  |
| L0314 | Garriguella - Sant Climent - Figueres | Ampurdan Bus | Timetable only |  |  |  |  |
| L0315 | Gavàs - Esterri d'Àneu | Jordi Cases Blasi | Timetable only |  |  |  |  |
| L0317 | Ginestarre - Ribera de Cardós | Serveis Turístics Gabriel | Timetable only |  |  |  |  |
| L0319 | Girona - Sant Celoni (per Sant Hilari Sacalm) | Hispano Hilarienca | Timetable only |  |  |  |  |
| L0322 | Girona - Sant Esteve de Llémena | Hispano Hilarienca | Timetable only |  |  |  |  |
| L0327 | Girona - Caldes de Malavella | Companyia del Ferrocarril d'Olot a Girona | Timetable only |  |  |  |  |
| L0330 | Olot - Ripoll per Sant Joan de les Abadesses | TEISA | Timetable only |  |  |  |  |
| L0333 | Girona - Sant Feliu de Guíxols - s'Agaró | TEISA | Timetable only |  |  |  |  |
| L0334 | Girona - Santa Coloma de Farners | TEISA | Timetable only |  |  |  |  |
| L0335 | Girona - Sarrià de Ter - Girona | TEISA | Timetable only |  |  |  |  |
| L0339 | Gisclareny - Bagà (TAD) | Alsina Graells | Timetable only |  |  |  |  |
| L0340 | Gósol - Bagà | Alsina Graells | Timetable only |  |  |  |  |
| L0341 | Gósol - Berga | Alsina Graells | Timetable only |  |  |  |  |
| L0342 | Gósol - Guardiola de Berguedà (TAD) | Alsina Graells | Timetable only |  |  |  |  |
| L0369 | Icomar - Reus | Monbus (La Hispano Igualadina) | Timetable only |  |  |  |  |
| L0374 | Igualada - Vilafranca del Penedès - Barcelona | Monbus (La Hispano Igualadina) | Timetable only |  |  |  |  |
| L0375 | Tarroja de Segarra-Calaf-Jorba-Igualada | Monbus (La Hispano Igualadina) | Timetable only |  |  |  |  |
| L0378 | Òdena - Igualada (circumval·lació) | Monbus (La Hispano Igualadina) | Timetable only |  |  |  |  |
| L0380 | Igualada - Coma-ruga - Segur de Calafell - Cunit | Monbus (La Hispano Igualadina) | Timetable only |  |  |  |  |
| L0381 | Igualada - Tarragona | Monbus (La Hispano Igualadina) | Timetable only |  |  |  |  |
| L0383 | Isil - Esterri d'Àneu | Víctor Rey Huguet | Timetable only |  |  |  |  |
| L0384 | Jou - cruïlla d'Espot | Daniel Herencia Juárez | Timetable only |  |  |  |  |
| L0386 | Juncosa - Lleida | Autocars Solé Seró | Timetable only |  |  |  |  |
| L0390 | La Bonaigua - Esterri d'Àneu | Serveis Turístics Gabriel | Timetable only |  |  |  |  |
| L0392 | La Coma - Sant Llorenç de Morunys - Solsona | Alsina Graells | Timetable only |  |  |  |  |
| L0393 | La Farga de Moles - Barcelona (pel túnel del Cadí) | Alsina Graells | Timetable only |  |  |  |  |
| L0394 | La Farga de Moles - Barcelona (per Ponts) | Alsina Graells | Timetable only |  |  |  |  |
| L0395 | La Farga de Moles - la Seu d'Urgell - Lleida | Alsina Graells | Timetable only |  |  |  |  |
| L0396 | La Figuera - Reus | Transports Públics del Priorat i Doménech | Timetable only |  |  |  |  |
| L0398 | La Granadella - Reus | Empresa Plana | Timetable only |  |  |  |  |
| L0399 | La Guàrdia - Lleida | Alsina Graells | Timetable only |  |  |  |  |
| L0402 | La Llacuna - Vilafranca del Penedès (TAD) | La Hispano Llacunense | Timetable only |  |  |  |  |
| L0406 | La Nou de Berguedà-Rodonella-Berga (TAD) | Alsina Graells | Timetable only |  |  |  |  |
| L0407 | La Palma d'Ebre - Reus | Empresa Plana | Timetable only |  |  |  |  |
| L0410 | La Pineda - Port Aventura | Empresa Plana | Timetable only |  |  |  |  |
| L0411 | BM Cambrils - Port Aventura | Empresa Plana | Timetable only |  |  |  |  |
| L0414 | La Pobla de Lillet - Tarragona - Cambrils | Alsina Graells | Timetable only |  |  |  |  |
| L0415 | La Pobla de Segur - Barcelona | Alsina Graells | Timetable only |  |  |  |  |
| L0420 | la Selva del Camp-Valls-Vilafranca-Barcelona | Monbus (La Hispano Igualadina) | Timetable only |  |  |  |  |
| L0422 | La Seu d'Urgell - Barcelona | Alsina Graells | Timetable only |  |  |  |  |
| L0423 | La Seu d'Urgell - Sort | Lluís Obiols Capdevila | Timetable only |  |  |  |  |
| L0426 | L'Alzina - Organyà - la Seu d'Urgell | Lluís Betriu Sabata | Timetable only |  |  |  |  |
| L0430 | L'Argentera - Duesaigües | Monbus (La Hispano Igualadina) | Timetable only |  |  |  |  |
| L0431 | Les Borges Blanques - Mollerussa | Alsina Graells | Timetable only |  |  |  |  |
| L0433 | les Roquetes - Sitges | Empresa Plana | Timetable only |  |  |  |  |
| L0439 | L'Estartit - Flaçà | Autocars Martí Pi (AMPSA) | Timetable only |  |  |  |  |
| L0442 | Lladó - Figueres | TEISA | Timetable only |  |  |  |  |
| L0443 | Llavorre - Esterri d'Àneu | Jordi Cases Blasi | Timetable only |  |  |  |  |
| L0445 | Àreu - Llavorsí | Xavier Marco Agulló | Timetable only |  |  |  |  |
| L0462 | Llívia - Puigcerdà - Barcelona | Alsina Graells | Timetable only |  |  |  |  |
| L0469 | Malanyeu - la Rodonella - Berga (TAD) | Alsina Graells | Timetable only |  |  |  |  |
| L0489 | Castellnou de Bages - Santpedor - Manresa | Alsina Graells | Timetable only |  |  |  |  |
| L0491 | Manresa - Tarragona | Monbus (La Hispano Igualadina) | Timetable only |  |  |  |  |
| L0503 | Menàrguens - Lleida | Alsina Graells | Timetable only |  |  |  |  |
| L0504 | Mencui - Sort | David Roque García | Timetable only |  |  |  |  |
| L0515 | Montenartró - Sort | Joan Baldomà Noves | Timetable only |  |  |  |  |
| L0520 | Móra d'Ebre - Móra la Nova (estació) | Transports Públics del Priorat i Doménech | Timetable only |  |  |  |  |
| L0522 | Móra d'Ebre - Flix - Lleida | Alsina Graells | Timetable only |  |  |  |  |
| L0534 | Olot - Barcelona | TEISA | Timetable only |  |  |  |  |
| L0535 | Olot - Batet | TEISA | Timetable only |  |  |  |  |
| L0536 | Olot - Girona | Companyia del Ferrocarril d'Olot a Girona | Timetable only |  |  |  |  |
| L0537 | Olot - Santa Coloma de Farners - Lloret de Mar | TEISA | Timetable only |  |  |  |  |
| L0539 | Olot - Riudaura | TEISA | Timetable only |  |  |  |  |
| L0540 | Olot - UAB | TEISA | Timetable only |  |  |  |  |
| L0541 | Olot - UAB per Banyoles | TEISA | Timetable only |  |  |  |  |
| L0542 | Olot - Barcelona per Amer | TEISA | Timetable only |  |  |  |  |
| L0544 | Olot - Montagut - Tortellà - Poliger | TEISA | Timetable only |  |  |  |  |
| L0547 | Olot - Vic - Barcelona (per Bracons) | TEISA | Timetable only |  |  |  |  |
| L0549 | Ossera - la Seu d'Urgell | Autocars Vilà Betriu | Timetable only |  |  |  |  |
| L0550 | Ossera - Tuixén | Autocars Vilà Betriu | Timetable only |  |  |  |  |
| L0562 | Piera - Vilarnau - Sant Sadurní d'Anoia (TAD) | La Hispano Llacunense | Timetable only |  |  |  |  |
| L0570 | Ponts - Manresa | Alsina Graells | Timetable only |  |  |  |  |
| L0571 | Porrera - Torroja del Priorat - Falset | Transports Públics del Priorat i Doménech | Timetable only |  |  |  |  |
| L0573 | Pratdip - Reus - Tarragona | Monbus (La Hispano Igualadina) | Timetable only |  |  |  |  |
| L0576 | Llívia-Puigcerdà-la Seu d'Urgell-Lleida | Alsina Graells | Timetable only |  |  |  |  |
| L0577 | Llívia - Puigcerdà - Ripoll - Girona | TEISA | Timetable only |  |  |  |  |
| L0578 | Miralcamp - Lleida | Alsina Graells | Timetable only |  |  |  |  |
| L0579 | Puig-reig - l'Espunyola - Berga | Alsina Graells | Timetable only |  |  |  |  |
| L0580 | Querol - Pont d'Armentera - Valls | Empresa Plana | Timetable only |  |  |  |  |
| L0581 | Raimat - Almacelles | Autocars Morell | Timetable only |  |  |  |  |
| L0584 | La Selva - Reus - Tarragona | Monbus (La Hispano Igualadina) | Timetable only |  |  |  |  |
| L0585 | Reus - Vila-seca | Empresa Plana | Timetable only |  |  |  |  |
| L0587 | Reus-les Borges del C.-Alforja-Vilaplana-Reus | Empresa Plana | Timetable only |  |  |  |  |
| L0588 | Reus - BM Cambrils | Empresa Plana | Timetable only |  |  |  |  |
| L0589 | Reus-Castellvell-Almoster | Empresa Plana | Timetable only |  |  |  |  |
| L0592 | Reus - Salou poble i platja | Empresa Plana | Timetable only |  |  |  |  |
| L0595 | Reus - Tarragona - la Farga de Moles | Monbus (La Hispano Igualadina) | Timetable only |  |  |  |  |
| L0596 | Reus - Vilaplana (urb. Portugal) | Empresa Plana | Timetable only |  |  |  |  |
| L0597 | Reus - Vila-rodona | Empresa Plana | Timetable only |  |  |  |  |
| L0599 | Riba-roja d'Ebre-Móra d'Ebre (Hospital) | Empresa Plana | Timetable only |  |  |  |  |
| L0600 | Ribera de Cardós - Esterri d'Àneu | Serveis Turístics Gabriel | Timetable only |  |  |  |  |
| L0606 | Rocallaura - les Borges Blanques | Alsina Graells | Timetable only |  |  |  |  |
| L0609 | Rodés - Sort | Autocars Mario | Timetable only |  |  |  |  |
| L0610 | Roní - Sort | David Roque García | Timetable only |  |  |  |  |
| L0611 | Roní - Sort | Autocars Mario | Timetable only |  |  |  |  |
| L0613 | Rubió - Sort | Josep Colom Prió | Timetable only |  |  |  |  |
| L0630 | Salomó - Tarragona | Empresa Plana | Timetable only |  |  |  |  |
| L0633 | Salou - Vila-seca - Tarragona | Empresa Plana | Timetable only |  |  |  |  |
| L0635 | Salou-P.Aventura-Vila-Seca | Empresa Plana | Timetable only |  |  |  |  |
| L0659 | Sant Hilari Sacalm - Arbúcies - Girona | Hispano Hilarienca | Timetable only |  |  |  |  |
| L0660 | Sant Hilari Sacalm-Barcelona | Hispano Hilarienca | Timetable only |  |  |  |  |
| L0661 | Girona a Osor per Anglès | Hispano Hilarienca | Timetable only |  |  |  |  |
| L0662 | Sant Jaume de Frontanyà-Borredà-Berga (TAD) | Alsina Graells | Timetable only |  |  |  |  |
| L0664 | Sant Marçal - l'Arboç | Bus Castellví | Timetable only |  |  |  |  |
| L0666 | Sant Quintí de Mediona-Vilafranca-Barcelona | Monbus (La Hispano Igualadina) | Timetable only |  |  |  |  |
| L0676 | Santa Maria de Bellver - Barcelona | La Hispano Llacunense | Timetable only |  |  |  |  |
| L0679 | Santa Maria de Gimenells - Lleida | Autocars Morell | Timetable only |  |  |  |  |
| L0682 | Santa Pau -Olot | TEISA | Timetable only |  |  |  |  |
| L0691 | Setcases - Campdevànol | TEISA | Timetable only |  |  |  |  |
| L0693 | Montblanc - Reus | Monbus (La Hispano Igualadina) | Timetable only |  |  |  |  |
| L0695 | Solsona - Cervera | Cots Alsina | Timetable only |  |  |  |  |
| L0696 | Solsona - Ponts - Lleida | Alsina Graells | Timetable only |  |  |  |  |
| L0699 | Sort - la Seu d'Urgell | Pau Colom Andreva | Timetable only |  |  |  |  |
| L0707 | Sant Julià de Cerdanyola-Guardiola de B. (TAD) | Alsina Graells | Timetable only |  |  |  |  |
| L0713 | Reus-Tarragona-Vila-seca-PA(Admin)per T-11 i N-340 | Empresa Plana | Timetable only |  |  |  |  |
| L0714 | Tarragona - Pineda - Salou i BM Cambrils per Cavet | Empresa Plana | Timetable only |  |  |  |  |
| L0715 | Tarragona - Port Aventura | Empresa Plana | Timetable only |  |  |  |  |
| L0717 | Tarragona - Salou - BM Cambrils per La Pineda | Empresa Plana | Timetable only |  |  |  |  |
| L0720 | Tarragona - Valls (per N-240) | Empresa Plana | Timetable only |  |  |  |  |
| L0721 | Tarragona - Valls per interior | Empresa Plana | Timetable only |  |  |  |  |
| L0723 | Tarragona - Bràfim - Vila-rodona i Montferri Valls | HIFE | Timetable only |  |  |  |  |
| L0726 | Tarragona-Punta Bic | Empresa Plana | Timetable only |  |  |  |  |
| L0729 | Tàrrega - les Borges Blanques | Alsina Graells | Timetable only |  |  |  |  |
| L0730 | Tàrrega - Montornès de Segarra | Autocars Agramunt | Timetable only |  |  |  |  |
| L0731 | Tàrrega - Vallfogona de Riucorb | Autocars Agramunt | Timetable only |  |  |  |  |
| L0732 | Clic.cat - Tarrés - l'Espluga Calba - Les Borges Blanques | Alsina Graells | Timetable only |  |  |  |  |
| L0734 | Tavascan - Llavorsí | Ivan Pey Queró | Timetable only |  |  |  |  |
| L0735 | Tavascan - Ribera de Cardós | Serveis Turístics Delamoga | Timetable only |  |  |  |  |
| L0736 | Tavascan - Sort | Serveis Turístics Delamoga | Timetable only |  |  |  |  |
| L0744 | Tivissa - Móra d'Ebre (hospital) | Empresa Plana | Timetable only |  |  |  |  |
| L0745 | Tivissa - Reus | Empresa Plana | Timetable only |  |  |  |  |
| L0747 | Torà - Ivorra - Guissona | Cots Alsina | Timetable only |  |  |  |  |
| L0748 | Tornafort - Sort | Josep Colom Prió | Timetable only |  |  |  |  |
| L0749 | Tornafort - Puigforniu - Sort | Josep Colom Prió | Timetable only |  |  |  |  |
| L0751 | Torredembarra-Riera Gaià-Vespella-Nou Gaià-Salomó | Empresa Plana | Timetable only |  |  |  |  |
| L0761 | Torroella de Montgrí - l'Estartit | Autocars Martí Pi (AMPSA) | Timetable only |  |  |  |  |
| L0769 | Tortosa - l'Ametlla de Mar i urbanitzacions | Empresa Plana | Timetable only |  |  |  |  |
| L0776 | València d'Àneu - Sort | Autocars Mario | Timetable only |  |  |  |  |
| L0787 | Valls - Estació del Camp de Tarragona | Empresa Plana | Timetable only |  |  |  |  |
| L0788 | Valls - Reus pel Morell | Monbus (La Hispano Igualadina) | Timetable only |  |  |  |  |
| L0789 | Valls - Reus per la Selva del Camp | Monbus (La Hispano Igualadina) | Timetable only |  |  |  |  |
| L0792 | Pla Manlleu-Vendrell-Bisbal Pdès connexió Juncosa | Autocares Ízaro | Timetable only |  |  |  |  |
| L0796 | Verges - Girona | Autocars Martí Pi (AMPSA) | Timetable only |  |  |  |  |
| L0801 | Torà - Guissona - Tàrrega | Cots Alsina | Timetable only |  |  |  |  |
| L0803 | Olot - Figueres | TEISA | Timetable only |  |  |  |  |
| L0808 | Vilafranca - El Vendrell -Tarragona -Port Aventura | Autocars del Penedès | Timetable only |  |  |  |  |
| L0812 | Vilanova de Banat - la Seu d'Urgell | José Miguel Rodríguez de la Paz López | Timetable only |  |  |  |  |
| L0814 | Vilanova de la Sal - Balaguer | Alsina Graells | Timetable only |  |  |  |  |
| L0815 | Vilanova de Prades - Prades - Reus | Empresa Plana | Timetable only |  |  |  |  |
| L0824 | Vilarig - Figueres | TEISA | Timetable only |  |  |  |  |
| L0825 | Vila-sana - Lleida | Autocars Salvia | Timetable only |  |  |  |  |
| L0828 | Vila-seca - Pineda - Salou - Vila-seca | Empresa Plana | Timetable only |  |  |  |  |
| L0834 | Vinallop - Tortosa | HIFE | Timetable only |  |  |  |  |
| L0838 | Montanissell - Coll de Nargó | Autocars Vilà Betriu | Timetable only |  |  |  |  |
| L0839 | Peramola - Oliana | Josep Obiols Colell | Timetable only |  |  |  |  |
| L0840 | Lles - la Seu d'Urgell | Francisco Baena Abril | Timetable only |  |  |  |  |
| L0841 | Tuixén - la Seu d'Urgell | Laura Campi Giró | Timetable only |  |  |  |  |
| L0842 | Espluga de Serra - Tremp | Manel Moreno Lario | Timetable only |  |  |  |  |
| L0843 | Matasolana- Sant Miquel de la Vall -Tremp | Benito Espuñes Vila | Timetable only |  |  |  |  |
| L0844 | La Clua - Tremp | Benito Espuñes Vila | Timetable only |  |  |  |  |
| L0845 | Aransís - Tremp | Benito Espuñes Vila | Timetable only |  |  |  |  |
| L0846 | Orcau - Tremp | Benito Espuñes Vila | Timetable only |  |  |  |  |
| L0847 | Bòixols - Tremp | Regina Bernadó Vilana | Timetable only |  |  |  |  |
| L0848 | Vilella - Buira - Tremp | Pilar Morgó Bernadó | Timetable only |  |  |  |  |
| L0849 | Lluçà - Tremp | Autocars Franch | Timetable only |  |  |  |  |
| L0850 | Cabdella - Aguiró - Tremp | Riel Alfonso Vidal | Timetable only |  |  |  |  |
| L0851 | Rivert - Tremp | Autocars Franch | Timetable only |  |  |  |  |
| L0852 | Pessonada - la Pobla de Segur | Autocars Franch | Timetable only |  |  |  |  |
| L0853 | Hortoneda - la Pobla de Segur | Autocars Franch | Timetable only |  |  |  |  |
| L0854 | Talarn - Tremp | M. Rosa Gabarra Brenuy | Timetable only |  |  |  |  |
| L0855 | Puigverd de Tremp - Tremp | Santiago García López | Timetable only |  |  |  |  |
| L0856 | El Pla de l'Ermita - el Pont de Suert - Vielha | Alsina Graells | Timetable only |  |  |  |  |
| L0857 | Clic.cat - La Pobla de Cérvoles - Les Borges Blanques | Alsina Graells | Timetable only |  |  |  |  |
| L0858 | Les Borges Blanques - la Pobla de Cérvoles | Autocars Aler | Timetable only |  |  |  |  |
| L0859 | Juncosa - les Borges Blanques | Autocars Aler | Timetable only |  |  |  |  |
| L0860 | Torrebesses-Bovera | Josep M. Llop Masip | Timetable only |  |  |  |  |
| L0861 | Camarasa - Balaguer | Autocars Vidao | Timetable only |  |  |  |  |
| L0862 | Foradada - Artesa de Segre | Autocars Agramunt | Timetable only |  |  |  |  |
| L0863 | Artesa de Segre - Montsonís | Autocars Agramunt | Timetable only |  |  |  |  |
| L0864 | Santa Maria de Meià - Artesa de Segre | Autocars Agramunt | Timetable only |  |  |  |  |
| L0865 | Artesa de Segre - Lluçars | Autocars Agramunt | Timetable only |  |  |  |  |
| L0866 | Alòs de Balaguer - Artesa de Segre | Autocars Agramunt | Timetable only |  |  |  |  |
| L0876 | Vilaller-el Pont de Suert-Taüll (pistes d'esquí) | Autocars Palmerola | Timetable only |  |  |  |  |
| L0887 | Ordis - Figueres - Vilafant (CAP) | Estarriol Bus | Timetable only |  |  |  |  |
| L0889 | Els Alamús - Lleida | Autocars Agramunt | Timetable only |  |  |  |  |
| L0890 | Alcanó - Lleida | Autocars Solé Seró | Timetable only |  |  |  |  |
| L0891 | Almatret - Seròs | Luis Vidal Antolín | Timetable only |  |  |  |  |
| L0892 | Seròs - Almatret | Manuel Julio Tersa Segarra | Timetable only |  |  |  |  |
| L0895 | El Miracle - Solsona | Autocars Tarrés | Timetable only |  |  |  |  |
| L0896 | Vallbona de les Monges - Tàrrega | Autocars Agramunt | Timetable only |  |  |  |  |
| L0965 | Solsona - el Pi de Sant Just | Alsina Graells | Timetable only |  |  |  |  |
| L0970 | Vielha - Lleida | Alsina Graells | Timetable only |  |  |  |  |
| L0972 | Balaguer - Mollerussa | Alsina Graells | Timetable only |  |  |  |  |
| L0975 | Peracalç - Sort | Lluís Obiols Capdevila | Timetable only |  |  |  |  |
| L0980 | BUS PLA DE L'ESTANY | TEISA | Timetable only |  |  |  |  |
| L0981 | Lleida - Tortosa | Alsina Graells i HIFE | Timetable only |  |  |  |  |
| L1002 | Tarragona - Tortosa | HIFE | Timetable only |  |  |  |  |
| L1005 | Mas de Barberans - Santa Bàrbara - Tortosa | HIFE | Timetable only |  |  |  |  |
| L1006 | La Pobla de Massaluca - Gandesa | HIFE | Timetable only |  |  |  |  |
| L1007 | Batea - Gandesa - Barcelona | HIFE | Timetable only |  |  |  |  |
| L1009 | Tortosa - Alfara de Carles | HIFE | Timetable only |  |  |  |  |
| L1010 | La Sénia - Tarragona | HIFE | Timetable only |  |  |  |  |
| L1011 | Amposta - la Sénia i Tortosa - la Sénia | HIFE | Timetable only |  |  |  |  |
| L1012 | Tortosa - La Ràpita (la Carrova) | HIFE | Timetable only |  |  |  |  |
| L1016 | Vinaròs - Tortosa (Ulldecona) | HIFE | Timetable only |  |  |  |  |
| L1021 | Santa Engràcia - Tremp | Carlos Gómez Hinojosa | Timetable only |  |  |  |  |
| L1026 | Caregue - Sort | Joan Bellera Bellera | Timetable only |  |  |  |  |
| L1027 | Algerri - Albesa | Miguel Gamón | Timetable only |  |  |  |  |
| L1030 | Batea - Móra d'Ebre | HIFE | Timetable only |  |  |  |  |
| L1032 | Torrebesses - Bovera (2) | Sílvia Arbonés Cuadrat | Timetable only |  |  |  |  |
| L1033 | Paüls - Tortosa | HIFE | Timetable only |  |  |  |  |
| L1034 | El Pinell de Brai - Móra la Nova (estació de tren) | HIFE | Timetable only |  |  |  |  |
| L1035 | La Fatarella - Gandesa | HIFE | Timetable only |  |  |  |  |
| L1037 | Miravet - Benissanet - Móra d'Ebre | HIFE | Timetable only |  |  |  |  |
| L1049 | Cubelles - Vilanova i la Geltrú | Cintoi Bus | Timetable only |  |  |  |  |
| L1050 | El Vendrell - Vilanova i la Geltrú | Cintoi Bus | Timetable only |  |  |  |  |
| L1055 | Valls - Calafell | Cintoi Bus | Timetable only |  |  |  |  |
| L1059 | Enviny - Sort | Josep Colom Prió | Timetable only |  |  |  |  |
| L1066 | Figueres - polígons | Estarriol Bus | Timetable only |  |  |  |  |
| L1090 | Llessui-Sort | Josep M. Rabasa Arajol | Timetable only |  |  |  |  |
| L1103 | La Pobla de Segur - Central de Cabdella | Alsina Graells | Timetable only |  |  |  |  |
| L1105 | Vielha - Lleida | Alsina Graells | Timetable only |  |  |  |  |
| L1112 | La Pobla de Segur - el Pont de Suert | Alsina Graells | Timetable only |  |  |  |  |
| L1147 | Urbà de Sant Esteve Sesrovires | La Hispano Llacunense | Timetable only |  |  |  |  |
| L1148 | Palafrugell - Tamariu | Sarfa | Timetable only |  |  |  |  |
| L1286 | Vall de Ribes-Ribes de Freser-Campdevànol-Ripoll | Transports Mir | Timetable only |  |  |  |  |
| L1309 | Ripoll - Campdevànol | Transports Mir | Timetable only |  |  |  |  |
| L1365 | T-BUS (SC) | La Hispano Llacunense | Timetable only |  |  |  |  |
| L1404 | Gerri de la Sal - Sort | Autocars Emili Coll | Timetable only |  |  |  |  |
| L1405 | Pujol - Sort | Autocars Emili Coll | Timetable only |  |  |  |  |
| L1423 | Fontcoberta - Banyoles - Porqueres - Camòs | TEISA | Timetable only |  |  |  |  |
| L1424 | Banyoles - Riudellots de la Creu | TEISA | Timetable only |  |  |  |  |
| L1431 | Sta.Coloma Queralt-St.Martí Tous-Jorba-Igualada | Monbus (La Hispano Igualadina) | Timetable only |  |  |  |  |
| L1446 | Solsona - Manresa - Barcelona | Alsina Graells | Timetable only |  |  |  |  |
| L1460 | Batea - Tarragona | Monbus (La Hispano Igualadina) | Timetable only |  |  |  |  |
| L1463 | Lleida - Salou - Platja de la Pineda | HIFE | Timetable only |  |  |  |  |
| L1493 | Lleida - Campus UAB | Alsina Graells | Timetable only |  |  |  |  |
| L1508 | Falset - estació ferrocarril Marçà - Marçà | Transports Públics del Priorat i Doménech | Timetable only |  |  |  |  |
| L1512 | Figueres - Vilafant Estació TAV | TEISA | Timetable only |  |  |  |  |
| L1520 | Barberà Conca-Montblanc-Sarral-Valls-Tarragona | Empresa Plana | Timetable only |  |  |  |  |
| L1521 | Colldejou-Tarragona | Empresa Plana | Timetable only |  |  |  |  |
| L1524 | Reus - Pol. Ind. Constantí - el Morell - ECT | Empresa Plana | Timetable only |  |  |  |  |
| L1530 | Tamarite de Litera-Lleida | Empresa Lax | Timetable only |  |  |  |  |
| L1533 | Tamarite de Litera-Col·legi Claver | Empresa Lax | Timetable only |  |  |  |  |
| L1534 | Vencillón-Tamarite de Litera | Empresa Lax | Timetable only |  |  |  |  |
| L1536 | NL1 Lleida-la Granja d'Escarp | Miguel Gamón i Autobusos de Lleida | Timetable only |  |  |  |  |
| L1537 | NL2 Lleida-Alfarràs | Miguel Gamón i Autobusos de Lleida | Timetable only |  |  |  |  |
| L1549 | Eucaliptus-Muntells-St Jaume d'Enveja-Amposta | HIFE | Timetable only |  |  |  |  |
| L1553 | Combinat Terra Alta | HIFE | Timetable only |  |  |  |  |
| L1555 | Móra la Nova - Tortosa per Xerta | HIFE | Timetable only |  |  |  |  |
| L1560 | Breda - Girona | Hispano Hilarienca | Timetable only |  |  |  |  |
| L1562 | La Serra d'Almos-Darmós-Móra la Nova-Móra d'Ebre | HIFE | Timetable only |  |  |  |  |
| L1565 | Camarasa-Balaguer | Alsina Graells | Timetable only |  |  |  |  |
| L1567 | Urbà de Gelida: Bus Funicular | La Hispano Llacunense | Timetable only |  |  |  |  |
| L1585 | Les Borges Blanques-Vinaixa | Alsina Graells | Timetable only |  |  |  |  |
| L1589 | Mollerussa - Sidamon | Autocars Salvia | Timetable only |  |  |  |  |
| L1595 | El Vendrell - Bellvei - Calafell | Autocars del Penedès | Timetable only |  |  |  |  |
| L1598 | Bellvís - Mollerussa | Autocars Salvia | Timetable only |  |  |  |  |
| L1602 | Tortosa - l'Aldea - Deltebre - Sant Jaume d'Enveja | HIFE | Timetable only |  |  |  |  |
| L1603 | Alòs de Balaguer-Artesa de Segre | Jaume Farré Sabartés | Timetable only |  |  |  |  |
| L1606 | Tivenys - Bítem - Tortosa | HIFE | Timetable only |  |  |  |  |
| L1607 | Rasquera - el Perelló | HIFE | Timetable only |  |  |  |  |
| L1608 | Amposta - La Ràpita - Poblenou del Delta | HIFE | Timetable only |  |  |  |  |
| L1612 | Alòs de Balaguer-Artesa de Segre | Lascau Iuliu | Timetable only |  |  |  |  |
| L1613 | Caseres-Gandesa-Tortosa per Xerta | HIFE | Timetable only |  |  |  |  |
| L1620 | Alcanar - La Ràpita - Barcelona i Tortosa - Barcelona | HIFE | Timetable only |  |  |  |  |
| L1621 | Tarragona-Pineda-Salou-Port Aventura | Empresa Plana | Timetable only |  |  |  |  |
| L1623 | Tortosa - l'Aldea - Amposta - La Ràpita - Alcanar | HIFE | Timetable only |  |  |  |  |
| L1626 | Tarragona-Autovia-Salou-Camí Cavet | Empresa Plana | Timetable only |  |  |  |  |
| L1627 | Tarragona-Autovia Salou-Salou i BM de Cambrils | Empresa Plana | Timetable only |  |  |  |  |
| L1630 | Gandesa-Corbera-Móra d'Ebre-Reus (provis) | HIFE | Timetable only |  |  |  |  |
| L1632 | Costa Daurada - Estació del Camp de Tarragona | Empresa Plana | Timetable only |  |  |  |  |
| L1647 | Sort-Espot | Alsina Graells | Timetable only |  |  |  |  |
| L1648 | Espot-cruïlla d'Espot | Pere Cortina Bochaca | Timetable only |  |  |  |  |
| L1652 | Massalcoreig-la Granja d'Escarp-Lleida | Miguel Gamón | Timetable only |  |  |  |  |
| L1654 | Cunit-Vilanova i la Geltrú-Vilafranca del Penedès | Empresa Plana | Timetable only |  |  |  |  |
| L1655 | Vilanova i la Geltrú - Tarragona | Cintoi Bus | Timetable only |  |  |  |  |
| L1658 | Santa Maria de Merlès - Puig-reig (TAD) | Alsina Graells | Timetable only |  |  |  |  |
| L1659 | L'Espunyola-Montclar-Casserres-Puig-reig (TAD) | Alsina Graells | Timetable only |  |  |  |  |
| L1660 | Montclar - Casserres - Gironella (TAD) | Alsina Graells | Timetable only |  |  |  |  |
| L1661 | Montmajor - l'Espunyola - Avià - Berga (TAD) | 17 Bages Bus | Timetable only |  |  |  |  |
| L1662 | La Quar - Gironella (TAD) | 17 Bages Bus | Timetable only |  |  |  |  |
| L1663 | Serrateix - Viver - Navàs (TAD) | Alsina Graells | Timetable only |  |  |  |  |
| L1664 | Lleida - Tarragona | Monbus (La Hispano Igualadina) | Timetable only |  |  |  |  |
| L1666 | Sant Privat d'en Bas - Olot | TEISA | Timetable only |  |  |  |  |
| L1668 | Sort-Port Ainé | Rabasa Turístic | Timetable only |  |  |  |  |
| L1669 | Lleida - Port Ainé | Alsina Graells | Timetable only |  |  |  |  |
| L1684 | Cambrils - Odèn - Lladurs - Solsona (TAD) | Alsina Graells | Timetable only |  |  |  |  |
| L1688 | Cambrils - Salou - Port Aventura (hivern) | Empresa Plana | Timetable only |  |  |  |  |
| L1696 | Olot - Ripoll per Vallfogona del Ripollès | TEISA | Timetable only |  |  |  |  |
| L1701 | Enfesta-la Molsosa-Ardèvol-Solsona | Alsina Graells | Timetable only |  |  |  |  |
| L1702 | Enfesta-la Molsosa-el Miracle-Solsona | Alsina Graells | Timetable only |  |  |  |  |
| L1704 | Su-Solsona | Alsina Graells | Timetable only |  |  |  |  |
| L1705 | Sant Climenç-Solsona | Alsina Graells | Timetable only |  |  |  |  |
| L1710 | Tarragona-Centre Penitenciari Mas Enric-Tarragona | HIFE | Timetable only |  |  |  |  |
| L1714 | Ivars de Noguera-Alfarràs-Lleida | Miguel Gamón | Timetable only |  |  |  |  |
| L1715 | Les Roquetes-Sitges-St. Pere Ribes-BCN (Diagonal) | Cintoi Bus | Timetable only |  |  |  |  |
| L1716 | Vila-seca - Complex Educatiu Tarragona | Empresa Plana | Timetable only |  |  |  |  |
| L1721 | La Seu d'Urgell-Sant Joan de l'Erm | Transportes Regina | Timetable only |  |  |  |  |
| L1722 | Sort-Espot (estació) | Autocars Mario | Timetable only |  |  |  |  |
| L1728 | Llançadora Hospital de Tortosa Verge de la Cinta | HIFE | Timetable only |  |  |  |  |
| L1730 | Menàrguens-Balaguer (expedició combinada) | Alsina Graells | Timetable only |  |  |  |  |
| L1732 | Terres de l'Ebre - UAB | HIFE | Timetable only |  |  |  |  |
| L1733 | Llançadora Tortosa - l'Aldea Estació | HIFE | Timetable only |  |  |  |  |
| L1734 | Llançadora Amposta - l'Aldea Estació | HIFE | Timetable only |  |  |  |  |
| L1740 | Vilanova i la Geltrú-BCN (dissabtes i festius) | Cintoi Bus | Timetable only |  |  |  |  |
| L1741 | Vilanova i la Geltrú-Bellvitge-Barcelona | Cintoi Bus | Timetable only |  |  |  |  |
| L1742 | Girona-Vallter 2000 | TEISA | Timetable only |  |  |  |  |
| L1747 | Talavera - Sant Antolí - Cervera | Cots Alsina | Timetable only |  |  |  |  |
| L1748 | Mont-roig - Concabella - Guissona | Cots Alsina | Timetable only |  |  |  |  |
| L1749 | Sant Guim de Freixenet - La Panadella - Bellmunt | Cots Alsina | Timetable only |  |  |  |  |
| L1750 | Tarroja de Segarra - Sant Ramon | Cots Alsina | Timetable only |  |  |  |  |
| L1751 | Tordera - La Curullada - Cervera | Cots Alsina | Timetable only |  |  |  |  |
| L1752 | Mont-roig - Tarroja de Segarra - Cervera | Cots Alsina | Timetable only |  |  |  |  |
| L1753 | Palouet - Florejacs - Guissona | Cots Alsina | Timetable only |  |  |  |  |
| L1754 | El Mas de Bondia - Cervera | Cots Alsina | Timetable only |  |  |  |  |
| L1755 | Llançadora Figueres-Centre Penitenciari Puig Basse | TEISA | Timetable only |  |  |  |  |
| L1756 | Torrefeta-Tarroja-Concabella | Cots Alsina | Timetable only |  |  |  |  |
| L1757 | Arnes - Tortosa | HIFE | Timetable only |  |  |  |  |
| L1758 | Cambrils - Vila-seca - Reus | Empresa Plana | Timetable only |  |  |  |  |
| L1763 | Cambrils - Reus | Empresa Plana | Timetable only |  |  |  |  |
| L1771 | Santa Oliva - El Vendrell | Autocares Ízaro | Timetable only |  |  |  |  |
| L1782 | Serrateix - Viver - Puig-reig (TAD) | Alsina Graells | Timetable only |  |  |  |  |
| L1787 | Reus - Estació del Camp de Tarragona | Empresa Plana | Timetable only |  |  |  |  |
| L1788 | Tarragona - Estació del Camp de Tarragona | Empresa Plana | Timetable only |  |  |  |  |
| L1791 | Sant Pere dels Arquells - Sant Antolí | Cots Alsina | Timetable only |  |  |  |  |
| L1799 | Vistabella - Estació del Camp de Tarragona (TAD) | Empresa Plana | Timetable only |  |  |  |  |
| L1815 | Cambrils-Salou-P.Aventura-ECT (juny-set) | Empresa Plana | Timetable only |  |  |  |  |
| L1817 | La Pineda-Salou-ECT (juny-set) | Empresa Plana | Timetable only |  |  |  |  |
| L1821 | Connexió Vall Fosca | Alsina Graells | Timetable only |  |  |  |  |
| L1824 | Berga - Campus UAB | Alsina Graells | Timetable only |  |  |  |  |
| L1826 | Aeroport de Reus - Tarragona | Monbus (La Hispano Igualadina) | Timetable only |  |  |  |  |
| L1828 | Tuixent-Guardiola de Berguedà (TAD caps setmana) | Alsina Graells | Timetable only |  |  |  |  |
| L1829 | Castellar de n'Hug-Guardiola B. (TAD caps setmana) | Alsina Graells | Timetable only |  |  |  |  |
| L1830 | Gisclareny - Bagà (TAD caps de setmana) | Alsina Graells | Timetable only |  |  |  |  |
| L1833 | Sant Mateu de Bages - Callús (TAD) | Alsina Graells | Timetable only |  |  |  |  |
| L1836 | Clic.cat del Gironès Girona-Sarrià de Ter- Campdorà- Sant Julià- Golf Girona | TEISA | Timetable only |  |  |  |  |
| L1839 | Clic.cat - Pla de l'Estany/Vilavenut | TEISA | Timetable only |  |  |  |  |
| L1841 | Seana-Bellpuig-els Omells de na Gaia | Autocars del Pla | Timetable only |  |  |  |  |
| L1842 | Salou - Baixador de Renfe-Port Aventura | Empresa Plana | Timetable only |  |  |  |  |
| L1845 | Rocallaura-Bellpuig | Autocars del Pla | Timetable only |  |  |  |  |
| L1865 | La Bisbal del Penedès - El Vendrell | Autocares Ízaro | Timetable only |  |  |  |  |
| L1866 | Clic.cat - Santa Margarida de Montbui-pol. ind. les Comes | Masats Transports Generals | Timetable only |  |  |  |  |
| L1867 | Clic.cat - Vilanova del Camí-pol. ind. les Comes | Masats Transports Generals | Timetable only |  |  |  |  |
| L1871 | Clic.cat - Miralcamp-Puiggròs-Les Borges Blanques | Alsina Graells | Timetable only |  |  |  |  |
| L1880 | Llavorsí - Estació d'esquí de la Pleta del Prat | Ivan Pey Queró | Timetable only |  |  |  |  |
| L1882 | Tírvia - Llavorsí | Josep Lladós Callís | Timetable only |  |  |  |  |
| L1884 | L'Hospitalet de l'Infant - Complex Educatiu Tarragona(CET) - Tarragona | HIFE | Timetable only |  |  |  |  |
| L1890 | Clic.cat - Alta Segarra | Monbus (La Hispano Igualadina) | Timetable only |  |  |  |  |
| L1898 | R1-Clic.cat Ripollès-Camprodon - Setcases | TEISA | Timetable only |  |  |  |  |
| L1899 | R2-Clic.cat Ripollès- Camprodon - Beget | TEISA | Timetable only |  |  |  |  |
| L1900 | R3-Clic.cat Ripollès- Ripoll - Vallfogona del Ripollès | TEISA | Timetable only |  |  |  |  |
| L1901 | R4-Clic.cat Ripollès- Ripoll - la Farga de Bebié | TEISA | Timetable only |  |  |  |  |
| L1902 | Vilanova Park-Vilanova i la Geltrú-Barcelona | Cintoi Bus | Timetable only |  |  |  |  |
| L1918 | La Guingueta d¿Àneu-Cap del Port la Peulla (estació d'esquí) | Pere Cortina Bochaca | Timetable only |  |  |  |  |
| L1947 | Olot - Santa Pau (Rumbus) | TEISA | Timetable only |  |  |  |  |
| L1948 | Urbà de Tàrrega | Alsina Graells | Timetable only |  |  |  |  |
| L2157 | Tallers participatius del municipi de Vall de Cardós | Serveis Turístics Gabriel | Timetable only |  |  |  |  |
| L2160 | La Pobla de Montornès - Torredembarra | Autocars del Penedès | Timetable only |  |  |  |  |
| L2176 | Reus-Barcelona directe | Monbus (La Hispano Igualadina) | Timetable only |  |  |  |  |
| L2179 | R2 Clic.cat Baix Empordà. La Bisbal d'Empordà-Casavells | Sarfa | Timetable only |  |  |  |  |
| L2181 | R5 Clic.cat Ripollès. Ripoll-Sant Joan de les Abadesses-Ogassa | TEISA | Timetable only |  |  |  |  |
| L2206 | Tremp - el Pont de Suert | Alsina Graells | Timetable only |  |  |  |  |
| L2207 | Hostalric-Sant Hilari Sacalm-Vic | Hispano Hilarienca | Timetable only |  |  |  |  |
| L2209 | Cubelles - Vilanova i la Geltrú - Barcelona | Cintoi Bus | Timetable only |  |  |  |  |
| L2227 | Altafulla - Torredembarra - Barcelona | Empresa Plana | Timetable only |  |  |  |  |
| L2229 | St. Pere de Ribes - Barcelona | Cintoi Bus | Timetable only |  |  |  |  |
| L2238 | Girona - Sant Gregori | Hispano Hilarienca | Timetable only |  |  |  |  |
| L2260 | R2 Clic.Cat St. Gregori - Canet d'Adri | Hispano Hilarienca | Timetable only |  |  |  |  |
| L2263 | R1 Clic.Cat de la Vall de LLémena | Hispano Hilarienca | Timetable only |  |  |  |  |
| L2272 | El Pont de Suert - Vielha | Alsina Graells | Timetable only |  |  |  |  |
| L2274 | Tortosa - Barcelona (Terres de l'Ebre - Barcelona per N340) | HIFE | Timetable only |  |  |  |  |
| LC1 (L1082) | Urbà d'Igualada (interior) | Masats Transports Generals | Timetable only |  |  |  |  |
| LC2 (L1084) | Urbà d'Igualada (exterior) | Masats Transports Generals | Timetable only |  |  |  |  |
| LTF (L1563) | Urbà d'Igualada: línia transversal festius | Masats Transports Generals | Timetable only |  |  |  |  |
| LTM (L1089) | Santa Margarida de Montbui-Igualada | Masats Transports Generals | Timetable only |  |  |  |  |
| LTV (L1087) | Vilanova del Camí - Igualada | Masats Transports Generals | Timetable only |  |  |  |  |
| M1 (L0533) | Olesa de Montserrat-Terrassa-Campus UAB | Transportes Generales de Olesa | Timetable only |  |  |  |  |
| M2 (L0532) | Urbà d'Olesa de Montserrat | Transportes Generales de Olesa | Timetable only |  |  |  |  |
| M3 (L0282) | Esparreguera - Olesa de Montserrat | Transportes Generales de Olesa | Timetable only |  |  |  |  |
| M4 (L0928) | Olesa-Santa Maria de Vilalba-Martorell | Transportes Generales de Olesa | Timetable only |  |  |  |  |
| M5 (L0775) | Vacarisses - Terrassa | Transportes Generales de Olesa | Timetable only |  |  |  |  |
| M5A (L1569) | Vacarisses: els Caus - IES | Transportes Generales de Olesa | Timetable only |  |  |  |  |
| M5B (L1746) | Vacarisses - Estació de Torreblanca | Transportes Generales de Olesa | Timetable only |  |  |  |  |
| M6 (L0807) | Viladecavalls - Terrassa | Transportes Generales de Olesa | Timetable only |  |  |  |  |
| M6A (L1864) | Viladecavalls - Terrassa (llançadora) | Transportes Generales de Olesa | Timetable only |  |  |  |  |
| M7 (L0742) | Ullastrell - Terrassa | Transportes Generales de Olesa | Timetable only |  |  |  |  |
| M8A (L0738) | Matadepera-Terrassa (Estació Autobusos) | Transportes Generales de Olesa | Timetable only |  |  |  |  |
| M8D (L0922) | Matadepera-Terrassa (Estació del Nord) | Transportes Generales de Olesa | Timetable only |  |  |  |  |
| M9 (L2155) | Esparreguera - Abrera - Terrassa | Transportes Generales de Olesa | Timetable only |  |  |  |  |
| M10 (L2201) | Autobús urbà de Vacarisses (TAD) | Transportes Generales de Olesa | Timetable only |  |  |  |  |
| M11 (L0741) | Terrassa - Mura - Talamanca | Transportes Generales de Olesa | Timetable only |  |  |  |  |
| M12 (L0737) | Castellbell i el Vilar-Rellinars-Terrassa | Transportes Generales de Olesa | Timetable only |  |  |  |  |
| M13 (L2200) | Vacarisses-Castellbell i el Vilar | Transportes Generales de Olesa | Timetable only |  |  |  |  |
| N1 (L0526) | Reus - Tarragona (SN) | Monbus (La Hispano Igualadina) | Timetable only |  |  |  |  |
| N2 (L0525) | Reus - Salou (SN) | Empresa Plana | Timetable only |  |  |  |  |
| N2 (L0920) | Rofes - la Llacuna - Igualada | Masats Transports Generals | Timetable only |  |  |  |  |
| N3 (L0529) | Tarragona - Salou (SN) | Empresa Plana | Timetable only |  |  |  |  |
| N4 (L0412) | La Pineda - Salou - Cambrils (SN) | Empresa Plana | Timetable only |  |  |  |  |
| N5 (L0528) | Valls - Tarragona (SN) | Empresa Plana | Timetable only |  |  |  |  |
| N6 (L0527) | Torredembarra - Tarragona (SN) | Autocars del Penedès | Timetable only |  |  |  |  |
| N30 (L0145) | Barcelona-Vilanova i la G.-Vilafranca (SN) | Cintoi Bus - Empresa Plana | Timetable only |  |  |  |  |
| N41 (L1559) | Barcelona - Sant Sadurní d'Anoia (SN) | Soler i Sauret | Timetable only |  |  |  |  |
| N42 (L1568) | Barcelona-Vilafranca-els Monjos (SN) | Monbus (La Hispano Igualadina) | Timetable only |  |  |  |  |
| N50 (L0105) | Barcelona - Martorell (SN) | Soler i Sauret | Timetable only |  |  |  |  |
| N51 (L0091) | Barcelona - Esparreguera (SN) | Monbus (La Hispano Igualadina) | Timetable only |  |  |  |  |
| N52 (L1063) | Molins de Rei-Cervelló-Vallirana (SN) | Soler i Sauret | Timetable only |  |  |  |  |
| T1 (L0377) | Igualada - les Pinedes de l'Ermengol | Montferri Hermanos | Timetable only |  |  |  |  |
| T5 (L0921) | Sant Salvador de Guardiola - Manresa | Masats Transports Generals | Timetable only |  |  |  |  |
| T7 (L1886) | Igualada - Manresa | Masats Transports Generals | Timetable only |  |  |  |  |

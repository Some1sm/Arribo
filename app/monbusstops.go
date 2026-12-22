package main

// monbusStops are the stops asked, with the code and the name the website gives
// them (options of the pages under catalunya.monbus.es/tempsreal, read on
// 2026-12-22). They are the fewest that see every direction of those pages at a
// quarter to half of its way, past the middle, and near its end; a last stop
// lists no departures, so it says nothing about the buses getting there.
var monbusStops = []monbusStop{
	{"12979", "Av. Diagonal - Palau Reial (Fac. Biologia)"},
	{"Martorell Enllac FGC", "Martorell Enllac FGC Estació"},
	{"08700", "EEAA Igualada"},
	{"MRT2", "Hospital (Martorell)"},
	{"105350", "Av. Diagonal - Fac. Empresarials (Zona Univ)"},
	{"MB0238", "Esparreguera Ateneu (sentit Espa)"},
	{"MB0177", "Les Cabanyes - c. Deu"},
	{"BRUC2", "Monument Al Timbaler"},
	{"MB0153", "Avinyó Nou - C. Dr. Parellada"},
	{"09560", "Estació d'autobusos de Vilafranca"},
	{"2780", "Mur - Esplai d'Avis La Vila"},
	{"MB0219", "Mercat Municipal - Les Bòbiles"},
	{"3517", "Sant Sadurní d'Anoia - Pl. Pont Romà"},
	{"2792", "C. del Mur / C. de la Llibertat (El Progrés) - Sentit Martorell"},
	{"LaRubiola", "La Rubiola"},
	{"ML0118", "Torrefeta - Accés A"},
	{"SMM3", "Ctra. Valls 7 (Santa Margarida de Montbui)"},
	{"MB0502", "Ctra. Igualada - Balmes"},
	{"MAS2", "Serralet - Rotonda V"},
	{"MB0490_", "Av. Matias Guasch - Ptge. Escales"},
	{"MB0486_", "El Xaró V"},
	{"MB0313", "Bellvei"},
	{"Valldossera", "Valldossera"},
	{"LesEspolles(sS)", "Urbanització Les Espolles sentit Torrelles de Foix"},
	{"GuardiolaFR(sO)", "Guardiola de Font-rubí"},
	{"CanRovireta", "Can Rovireta"},
	{"MB0505", "Serralet - Rotonda"},
	{"CarmeAJ(sOest)", "Carme Ajuntament"},
	{"CarmeAJ(sIgu)", "Carme Ajuntament sentit Igualada"},
	{"7254", "Vilafranca"},
	{"Moja", "Moja"},
	{"MB0483", "La Pau (ctra. De La Pobla - Dr Barraquer)"},
	{"MB0490", "Ca l'Anton - La Pobla de Claramunt"},
	{"SQMcentre(sO)", "St. Quintí de Mediona Centre"},
	{"PIStPereMolanta", "Polígon Industrial Sant Pere Molanta"},
	{"OleBAvHosp", "Olesa de Bonesvalls - Av. Hospital"},
	{"Coma-ruga", "Coma-ruga"},
	{"CalPurvos", "Cal Purvós"},
	{"CanSogues(sN)", "Can Sogues"},
}

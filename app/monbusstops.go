package main

// monbusStops are the stops asked, with the code and the name the website gives
// them (options of the pages under catalunya.monbus.es/tempsreal, read on
// 2026-12-22). They are the fewest that see every direction of those pages at a
// quarter to half of its way, past the middle, and near its end; a last stop
// lists no departures, so it says nothing about the buses getting there.
var monbusStops = []monbusStop{
	{code: "12979", name: "Av. Diagonal - Palau Reial (Fac. Biologia)"},
	{code: "Martorell Enllac FGC", name: "Martorell Enllac FGC Estació"},
	{code: "08700", name: "EEAA Igualada"},
	{code: "MRT2", name: "Hospital (Martorell)"},
	{code: "105350", name: "Av. Diagonal - Fac. Empresarials (Zona Univ)"},
	{code: "MB0238", name: "Esparreguera Ateneu (sentit Espa)"},
	{code: "MB0177", name: "Les Cabanyes - c. Deu"},
	{code: "BRUC2", name: "Monument Al Timbaler"},
	{code: "MB0153", name: "Avinyó Nou - C. Dr. Parellada"},
	{code: "09560", name: "Estació d'autobusos de Vilafranca"},
	{code: "2780", name: "Mur - Esplai d'Avis La Vila"},
	{code: "MB0219", name: "Mercat Municipal - Les Bòbiles"},
	{code: "3517", name: "Sant Sadurní d'Anoia - Pl. Pont Romà"},
	{code: "2792", name: "C. del Mur / C. de la Llibertat (El Progrés) - Sentit Martorell"},
	{code: "LaRubiola", name: "La Rubiola"},
	{code: "ML0118", name: "Torrefeta - Accés A"},
	{code: "SMM3", name: "Ctra. Valls 7 (Santa Margarida de Montbui)"},
	{code: "MB0502", name: "Ctra. Igualada - Balmes"},
	{code: "MAS2", name: "Serralet - Rotonda V"},
	{code: "MB0490_", name: "Av. Matias Guasch - Ptge. Escales"},
	{code: "MB0486_", name: "El Xaró V"},
	{code: "MB0313", name: "Bellvei"},
	{code: "Valldossera", name: "Valldossera"},
	{code: "LesEspolles(sS)", name: "Urbanització Les Espolles sentit Torrelles de Foix"},
	{code: "GuardiolaFR(sO)", name: "Guardiola de Font-rubí"},
	{code: "CanRovireta", name: "Can Rovireta"},
	{code: "MB0505", name: "Serralet - Rotonda"},
	{code: "CarmeAJ(sOest)", name: "Carme Ajuntament"},
	{code: "CarmeAJ(sIgu)", name: "Carme Ajuntament sentit Igualada"},
	{code: "7254", name: "Vilafranca"},
	{code: "Moja", name: "Moja"},
	{code: "MB0483", name: "La Pau (ctra. De La Pobla - Dr Barraquer)"},
	{code: "MB0490", name: "Ca l'Anton - La Pobla de Claramunt"},
	{code: "SQMcentre(sO)", name: "St. Quintí de Mediona Centre"},
	{code: "PIStPereMolanta", name: "Polígon Industrial Sant Pere Molanta"},
	{code: "OleBAvHosp", name: "Olesa de Bonesvalls - Av. Hospital"},
	{code: "Coma-ruga", name: "Coma-ruga"},
	{code: "CalPurvos", name: "Cal Purvós"},
	{code: "CanSogues(sN)", name: "Can Sogues"},
	// The town buses of Esparreguera and Abrera (pages urbano-esparreguera and urbano-abrera).
	{code: "BU05", name: "Ambulatori Esparraguera"},
	{code: "BU14", name: "C/Gerani-Begònia"},
	{code: "AB1", name: "Nucli urbà - Estació FGC", agency: atmUrbanAgencyID},
	{code: "AB4", name: "Abrera Centre Comercial", agency: atmUrbanAgencyID},
	{code: "AB15", name: "Can Vilalba - Pl. de Virrei Amat", agency: atmUrbanAgencyID},
}

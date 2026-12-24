package main

// figueresStops pairs the stops of the published timetable with the numbers of
// Fisersa's page, by place and name; the two sides of a street by their times
// (24 December 2026). The stops of L4 it does not have are not here.
var figueresStops = map[string]int{
	"FIG_5574": 340002, // Alberes
	"FIG_5575": 340003, // Av. S. Dalí
	"FIG_5576": 340004, // Borrassà
	"FIG_5577": 340005, // Capallera
	"FIG_5578": 340006, // Cap Vilafant
	"FIG_5619": 340007, // Cementiri
	"FIG_5620": 340008, // Cementiri
	"FIG_5621": 340009, // Clos de Fires
	"FIG_5622": 340010, // Clos de Fires
	"FIG_5579": 340011, // Correus
	"FIG_5623": 340012, // Culubret
	"FIG_5624": 340013, // Culubret
	"FIG_5649": 340014, // Dama d'Aragó
	"FIG_5580": 340015, // Deixalleria
	"FIG_5581": 340016, // Dr. Pasteur
	"FIG_5582": 340017, // Eixample
	"FIG_5625": 340018, // Estació
	"FIG_5626": 340019, // Estació
	"FIG_5583": 340020, // Font Lluminosa
	"FIG_5584": 340021, // Geriàtric
	"FIG_5585": 340022, // Hortes
	"FIG_5586": 340023, // Hospital
	"FIG_5587": 340024, // Inst. Ramon Muntaner
	"FIG_5588": 340025, // J. Pallach
	"FIG_5589": 340026, // Juncària
	"FIG_5590": 340027, // Jutjats
	"FIG_5639": 340028, // Les Forques
	"FIG_5591": 340029, // Les Mèlies
	"FIG_5650": 340030, // Llar Jubilats
	"FIG_5592": 340031, // Lleida
	"FIG_5640": 340032, // M. de Déu del Mont
	"FIG_5646": 340033, // Marca de l'Ham
	"FIG_5645": 340034, // Marca de l'Ham
	"FIG_5647": 340035, // Marià Pujolar
	"FIG_5593": 340036, // Maria Torres
	"FIG_5594": 340037, // Marignane
	"FIG_5641": 340038, // Méndez Núñez
	"FIG_5627": 340039, // Moragues
	"FIG_5630": 340040, // Moragues
	"FIG_5595": 340041, // Mn. Cinto Verdaguer
	"FIG_5596": 340042, // Museu Dalí
	"FIG_5597": 340043, // Museu Joies
	"FIG_5598": 340044, // Narcís Soler
	"FIG_5599": 340045, // Nou
	"FIG_5628": 340046, // Nou de Vilatenim
	"FIG_5629": 340047, // Nou de Vilatenim
	"FIG_5631": 340048, // Olivar Gran
	"FIG_5632": 340049, // Olivar Gran
	"FIG_5642": 340050, // Parc de les Aigües
	"FIG_5600": 340051, // Park i Bus
	"FIG_5601": 340052, // Pedreres
	"FIG_5602": 340053, // Pere III
	"FIG_5603": 340054, // Perpinyà
	"FIG_5604": 340055, // Pla de l'Estany
	"FIG_5633": 340056, // Pl. Catalunya
	"FIG_5634": 340058, // Pl. del Gra
	"FIG_5635": 340059, // Av. Vilallonga
	"FIG_5617": 340060, // Pl. Triangular
	"FIG_5605": 340061, // Poble Nou
	"FIG_5606": 340062, // Ponent
	"FIG_5607": 340063, // Presó
	"FIG_5608": 340064, // Rally Sud
	"FIG_5654": 340065, // Rambla
	"FIG_5636": 340066, // Rambla
	"FIG_5637": 340067, // Rambla Nova
	"FIG_5638": 340068, // Rambla Nova
	"FIG_5609": 340069, // Rec Arnau
	"FIG_5643": 340070, // Ronda del Parc
	"FIG_5610": 340071, // Santa Creu
	"FIG_5648": 340073, // Sociosanitari
	"FIG_5644": 340074, // Tapis
	"FIG_5618": 340075, // Plaça Tarradellas
	"FIG_5612": 340076, // Tarragona
	"FIG_5613": 340077, // Terme
	"FIG_5614": 340078, // Torras i Bages
	"FIG_5615": 340079, // Via Emporitana
	"FIG_5616": 340080, // Vilatenim
}

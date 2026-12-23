package main

import "testing"

const liveDec24NoticeBody = `Línia 1
Última sortida Rodalies 20:31 hores, finalitza a l'Hospital 21:07 hores
Última sortida Hospital 20:40 hores, finalitza a Rodalies 21:10 hores
Línia 2
Última sortida Rodalies 20:38 hores, finalitza a l'Hospital 21:09 hores
Última sortida Hospital 20:38 hores, finalitza a Rodalies 21:11 hores
Línia 3
Última sortida Rodalies 20:21 hores, finalitza a l'Hospital 21:02 hores
Última sortida Hospital 20:43 hores, finalitza a Rodalies 21:08 hores
Línia 4
Última sortida Rodalies 20:25 hores, finalitza a l'Hospital 20:58 hores
Última sortida Hospital 20:25 hores, finalitza a Rodalies 20:52 hores
Línia 5
Última sortida Rodalies 20:52 hores, finalitza a l'Hospital 21:09 hores
Última sortida Hospital 20:43 hores, finalitza a Rodalies 21:00 hores
Línia 6
Última sortida Institut Català de la Salut 20:35 hores, finalitza a Carretera de Mata 20:58 hores
Última sortida Carretera de Mata 20:32, finalitza a l'Institut Català de la Salut 20:51 hores
Línia 7
Última sortida Parc de Cerdanyola 20:39 hores, finalitza a Plaça Tereses 20:49 hores
Última sortida Plaça Tereses 20:42, finalitza a Parc de Cerdanyola 20:50 hores
Línia 8
Última sortida Rodalies 20:31 hores, finalitza a Galícia 21:10 hores
Última sortida Galícia 20:26 hores, finalitza a Rodalies 21:45 hores`

func TestParseAndRegisterEarlyFinishNotice(t *testing.T) {
	loadTestSchedules(t)
	ref := madridMs(t, "2026-12-21 18:00")
	dateKey, parsed, ok := parseEarlyFinishNotice("HORARIS 24 DE DESEMBRE DE 2026", liveDec24NoticeBody, ref)
	if !ok || dateKey != "2026-12-24" {
		t.Fatalf("parse failed: ok=%v date=%q", ok, dateKey)
	}
	wantDec24 := map[string]map[string]float64{
		"1": {"11": 20*3600 + 31*60, "12": 20*3600 + 40*60},
		"2": {"11": 20*3600 + 38*60, "12": 20*3600 + 38*60},
		"3": {"11": 20*3600 + 21*60, "12": 20*3600 + 43*60},
		"4": {"11": 20*3600 + 25*60, "12": 20*3600 + 25*60},
		"5": {"11": 20*3600 + 52*60, "12": 20*3600 + 43*60},
		"6": {"11": 20*3600 + 32*60, "12": 20*3600 + 35*60},
		"7": {"11": 20*3600 + 39*60, "12": 20*3600 + 42*60},
		"8": {"11": 20*3600 + 26*60, "12": 20*3600 + 31*60},
	}
	for l, dirs := range wantDec24 {
		for p, sec := range dirs {
			if got := parsed[l][p]; got != sec {
				t.Errorf("Dec 24 L%s path %s = %v, want %v", l, p, got, sec)
			}
		}
	}

	// Non-early-finish notices must be ignored.
	if _, _, ok := parseEarlyFinishNotice("TALL CAMÍ RAL 22/12", "Parades anul·lades: La Rambla", ref); ok {
		t.Errorf("road-closure notice must not parse as early-finish")
	}

	// Spanish wording without explicit year infers reference year.
	esBody := "Línea 1\nÚltima salida Rodalies 20.30 horas, finaliza a Hospital 21.05 horas"
	if dk, m, ok := parseEarlyFinishNotice("HORARIOS 24 DE DICIEMBRE", esBody, madridMs(t, "2027-12-20 10:00")); !ok || dk != "2027-12-24" || m["1"]["11"] != 20*3600+30*60 {
		t.Errorf("Spanish 2027 parse failed: ok=%v dk=%q m=%v", ok, dk, m)
	}

	// Avanza Dec 31 copy-paste typo (L2 Hospital 20:38 -> Rodalies 22:28 = 110 min) must be rejected.
	dec31Typo := "Línia 2\nÚltima sortida Hospital 20:38 hores, finalitza a Rodalies 22:28 hores\nLínia 1\nÚltima sortida Rodalies 21:58 hores, finalitza a l'Hospital 22:30 hores"
	_, p31, ok := parseEarlyFinishNotice("HORARIS 31 DE DESEMBRE DE 2026", dec31Typo, ref)
	if !ok {
		t.Fatalf("dec31 partial parse should keep valid L1")
	}
	if _, bad := p31["2"]["11"]; bad {
		t.Errorf("suspicious 110-min L2 typo must be rejected, got %v", p31["2"])
	}
	if p31["1"]["11"] != 21*3600+58*60 {
		t.Errorf("valid L1 entry must be kept, got %v", p31["1"])
	}

	// End-to-end: live Dec 24 cutoff trims getDirectionScheduleOn without mataro_events.json,
	// while verified mataro_events.json wins on Dec 31 L2. Install the real file explicitly:
	// other tests consume mataroEventsOnce (or load under a temp root), so the lazy load
	// cannot be relied on when the suite is sharded.
	events, err := readMataroEvents("../src/data/mataro_events.json")
	if err != nil {
		t.Fatal(err)
	}
	mataroEventsOnce.Do(func() {})
	savedEvents := mataroEventList
	mataroEventList = events
	defer func() { mataroEventList = savedEvents }()

	liveCutoffsM.Lock()
	savedLive := liveLastDepByDate
	liveLastDepByDate = map[string]map[string]map[string]float64{"2026-12-24": parsed, "2026-12-31": {"2": {"11": 20*3600 + 38*60}}}
	liveCutoffsM.Unlock()
	defer func() {
		liveCutoffsM.Lock()
		liveLastDepByDate = savedLive
		liveCutoffsM.Unlock()
	}()

	on24 := getDirectionScheduleOn("1", "11", "weekday", "winter", madridMs(t, "2026-12-24 18:00"))
	if on24.LastTrip != "20:31" {
		t.Errorf("live Dec 24 L1 path 11 LastTrip=%v, want 20:31", on24.LastTrip)
	}
	on31L2 := getDirectionScheduleOn("2", "11", "weekday", "winter", madridMs(t, "2026-12-31 18:00"))
	if on31L2.LastTrip != "22:00" {
		t.Errorf("verified mataro_events.json must win over live cutoff on Dec 31 L2 path 11: got %v, want 22:00", on31L2.LastTrip)
	}
}

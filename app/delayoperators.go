package main

import "os"

// The operators whose delays liveDelaysStore keeps, and where each one's come from.

func liveDelayOperators() []operatorInfo {
	out := []operatorInfo{ambOperator, tramTbxOperator, tramTbsOperator, sagalesOperator, gironaOperator, movLleidaOperator,
		movSarfaOperator, movCostaOperator, movTccOperator, movSarbusOperator, reusOperator}
	if rubibusEnabled() {
		out = append(out, rubibusOperator)
	}
	if tmesaEnabled() {
		out = append(out, tmesaTerrassaOperatorInfo())
	}
	if tusEnabled() {
		out = append(out, tusSabadellOperatorInfo())
	}
	if tarragonaLiveEnabled() {
		out = append(out, emtTarragonaOperatorInfo())
	}
	appGPS := os.Getenv("ARRIBO_AMB_VEHICLES") == "1"
	if appGPS {
		out = append(out, vallesDelayOperator())
	}
	if appGPS || monbusEnabled() || monbusGPSEnabled() || tgoEnabled() || masatsEnabled() || autocorbEnabled() || montferriEnabled() {
		out = append(out, interurbanDelayOperator())
	}
	if _, ok := teisaSource(); ok && (gironaEnabled() || teisaLiveEnabled()) {
		out = append(out, teisaDelayOperator())
	}
	if appGPS || hifeEnabled() || monbusEnabled() || monbusGPSEnabled() || lioEnabled() || montferriEnabled() {
		out = append(out, urbanDelayOperator())
	}
	if tmobEnabled() {
		out = append(out, tmobDelayOperator())
	}
	for i := range out {
		out[i].OnTimeMaxMins = liveDelayOnTimeMax
	}
	return out
}

func vallesDelayOperator() operatorInfo {
	op := movVallesOperator
	op.Tier, op.Method = "measured", "app_gps"
	op.Source = "GPS dels busos a l'app de l'AMB (font no oficial), comparat amb l'horari de la Generalitat quan sabem segur quin viatge fa el bus."
	return op
}

// interurbanDelayOperator is the part of the Generalitat's lines with something live.
func interurbanDelayOperator() operatorInfo {
	op := gencatBusOperator
	op.Tier, op.Method = "predicted", "operator_prediction"
	op.Source = "Previsions de pas del web de Monbus i, a les línies que surten a l'app de l'AMB, GPS de cada bus (fonts no oficials), comparats amb l'horari de la Generalitat. La resta d'interurbans no publiquen temps real."
	return op
}

// teisaDelayOperator is TEISA's five lines in Girona and Salt.
func teisaDelayOperator() operatorInfo {
	op := teisaOperator
	op.Tier, op.Method = "predicted", "operator_prediction"
	op.Source = "Previsions de pas del web de busos de Girona (font no oficial) a les línies L3, L4, L6, L9 i L16, comparades amb l'horari que TEISA publica en obert. La resta de línies de TEISA no té temps real."
	return op
}

// urbanDelayOperator is the part of atm_urban with something live.
func urbanDelayOperator() operatorInfo {
	op := atmUrbanOperator
	op.Name, op.ShortName, op.Tier, op.Method = "Calafell, Abrera, L57A i L61A", "Calafell, Abrera…", "measured", "app_gps"
	op.Source = "GPS dels busos: el web d'HIFE a Calafell i l'app de l'AMB a les línies L57A i L61A (fonts no oficials), comparat amb l'horari de cada línia. A Abrera, previsions de pas del web de Monbus (font no oficial)."
	return op
}

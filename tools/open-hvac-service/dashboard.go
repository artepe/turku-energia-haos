package main

import "strings"

// Role is one measurement on the main view. The first candidate register that
// exists on the unit and has a value is shown.
type Role struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Group string `json:"group"`
	Unit  string `json:"unit"`
	f, s  string // NIBE register candidates
	t     string // Thermia register candidates
}

var roles = []Role{
	{"outdoor", "Ulkolämpötila", "Lämmitys", "°C", "40004", "30002", "I13"},
	{"supply", "Menovesi", "Lämmitys", "°C", "40008 40071", "30006 31691", "I12"},
	{"return", "Paluuvesi", "Lämmitys", "°C", "40012 44055", "30008 31521 31476", "I8"},
	{"calc", "Laskettu menovesi", "Lämmitys", "°C", "43009", "31018", "I18"},
	{"room", "Huonelämpötila", "Lämmitys", "°C", "40033", "30117", "I121"},
	{"dm", "Asteminuutit", "Lämmitys", "DM", "43005", "40019 40012", ""},
	{"hwtop", "Käyttövesi ylä", "Käyttövesi", "°C", "40013", "30009", "I15"},
	{"hwload", "Käyttövesi lataus / ala", "Käyttövesi", "°C", "40014", "30010", "I16"},
	{"brinein", "Liuos sisään", "Lämmönkeruu", "°C", "40015", "30011 31522", "I10"},
	{"brineout", "Liuos ulos", "Lämmönkeruu", "°C", "40016", "30012 31523", "I11"},
	{"exhaust", "Poistoilma", "Lämmönkeruu", "°C", "40025", "30020", ""},
	{"condout", "Lauhdutin ulos", "Kylmäpiiri", "°C", "40017 44058", "30013 31479", "I9"},
	{"discharge", "Kuumakaasu", "Kylmäpiiri", "°C", "40018 44059", "30014 31525 31480", "I7"},
	{"liquid", "Nestelinja", "Kylmäpiiri", "°C", "40019 44060", "30015 31526 31481", "I129"},
	{"suction", "Imukaasu", "Kylmäpiiri", "°C", "40022 44061", "30017 31527 31482", "I130"},
	{"evap", "Höyrystin", "Kylmäpiiri", "°C", "40020 44363", "31623 31627", ""},
	{"superheat", "Tulistus", "Kylmäpiiri", "°C", "", "", "I125"},
	{"subcool", "Alijäähtymä", "Kylmäpiiri", "°C", "", "", "I126"},
	{"lowp", "Matalapaine", "Kylmäpiiri", "bar", "44700", "32309 31817 31803", "I127"},
	{"highp", "Korkeapaine", "Kylmäpiiri", "bar", "44699", "32133", "I128"},
	{"freq", "Kompressorin nopeus", "Kompressori", "", "43136", "31047", "I5"},
	{"prio", "Toimintatila", "Kompressori", "", "43086", "31029", "I1"},
	{"cstate", "Kompressorin tila", "Kompressori", "", "43427 44064 44457", "31101 31693 31485", ""},
	{"starts", "Käynnistykset", "Kompressori", "", "43416 44069", "31535 31490", ""},
	{"hours", "Kompressorin käyttötunnit", "Kompressori", "h", "43420 44071", "", "I48"},
	{"addheat", "Lisälämmön teho", "Kompressori", "", "43084", "31028", "I6"},
	{"alarm", "Hälytysnumero", "Hälytykset", "", "45001", "31976", "D66"},
}

func (r Role) candidates(m Model) []string {
	switch m.Series {
	case "F":
		return strings.Fields(r.f)
	case "S":
		return strings.Fields(r.s)
	}
	return strings.Fields(r.t)
}

func alarmResetID(m Model) string {
	return map[string]string{"F": "45171", "S": "40023"}[m.Series] + map[bool]string{true: "C3"}[m.Series == "Genesis"]
}

package main

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

//go:embed data
var dataFS embed.FS

// Register is one Modbus value of a heat pump.
type Register struct {
	ID       string            `json:"id"`
	Title    string            `json:"title"`
	Info     string            `json:"info,omitempty"`
	Unit     string            `json:"unit,omitempty"`
	Kind     string            `json:"kind"` // coil, dinput, input, holding
	Mappings map[string]string `json:"mappings,omitempty"`
	Writable bool              `json:"writable"`
	Min      *float64          `json:"min,omitempty"`
	Max      *float64          `json:"max,omitempty"`
	Default  *float64          `json:"default,omitempty"`
	// OwnLimit marks limits chosen by this tool rather than published ones.
	OwnLimit bool `json:"ownLimit,omitempty"`
	// Hidden marks settings that the tool does not change. The register list
	// leaves them out unless they are asked for.
	Hidden bool    `json:"hidden,omitempty"`
	Scale  float64 `json:"scale"`

	addr    uint16
	size    string // u8 s8 u16 s16 u32 s32 bit; "le" suffix = low word first
	setting bool   // the pump accepts writes, whether or not this tool does
}

func (r *Register) words() uint16 {
	if strings.Contains(r.size, "32") {
		return 2
	}
	return 1
}

func (r *Register) readFC() byte {
	return map[string]byte{"coil": fcReadCoils, "dinput": fcReadDiscrete, "input": fcReadInput, "holding": fcReadHolding}[r.Kind]
}

// decode turns raw words into a value; ok is false for "sensor not connected".
func (r *Register) decode(w []uint16, lowFirst bool) (float64, bool) {
	var raw int64
	switch strings.TrimSuffix(r.size, "le") {
	case "bit", "enum":
		return float64(w[0]), true
	case "u8":
		if w[0] >= 0xFF {
			return 0, false
		}
		raw = int64(w[0])
	case "s8":
		if w[0] == 0x8000 || w[0]&0xFF == 0x80 {
			return 0, false
		}
		raw = int64(int8(w[0]))
	case "u16":
		if w[0] == 0xFFFF {
			return 0, false
		}
		raw = int64(w[0])
	case "s16":
		if w[0] == 0x8000 {
			return 0, false
		}
		raw = int64(int16(w[0]))
	case "t16": // Thermia uses 32767 for a missing sensor
		if w[0] == 0x7FFF {
			return 0, false
		}
		raw = int64(int16(w[0]))
	default:
		hi, lo := w[0], w[1]
		if lowFirst || strings.HasSuffix(r.size, "le") {
			hi, lo = lo, hi
		}
		u := uint32(hi)<<16 | uint32(lo)
		if r.size[0] == 'u' {
			if u == math.MaxUint32 {
				return 0, false
			}
			raw = int64(u)
		} else {
			if u == 0x80000000 {
				return 0, false
			}
			raw = int64(int32(u))
		}
	}
	return float64(raw) / r.Scale, true
}

// encode validates a value and returns the word to write.
func (r *Register) encode(v float64) (uint16, error) {
	if !r.Writable || r.Min == nil || r.Max == nil {
		return 0, errors.New("rekisteri on vain luettava")
	}
	if math.IsNaN(v) || v < *r.Min || v > *r.Max {
		return 0, fmt.Errorf("arvon pitää olla välillä %g–%g", *r.Min, *r.Max)
	}
	raw := math.Round(v * r.Scale)
	if math.Abs(raw-v*r.Scale) > 1e-6 {
		return 0, fmt.Errorf("arvon tarkkuus on %g", 1/r.Scale)
	}
	if len(r.Mappings) > 0 && r.Mappings[strconv.Itoa(int(raw))] == "" {
		return 0, errors.New("arvo ei ole sallittujen vaihtoehtojen joukossa")
	}
	lo, hi := -32768.0, 32767.0
	switch r.size {
	case "u8":
		lo, hi = 0, 254
	case "s8":
		lo, hi = -127, 127
	case "u16":
		lo, hi = 0, 65534
	case "bit":
		lo, hi = 0, 1
	}
	if raw < lo || raw > hi {
		return 0, errors.New("arvo ei mahdu rekisteriin")
	}
	return uint16(int32(raw)), nil
}

// Model is a selectable heat pump.
type Model struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Brand     string `json:"brand"`
	Series    string `json:"series"` // F, S or Genesis
	Transport string `json:"transport"`
	Hint      string `json:"hint"`
	Baud      int    `json:"baud"`
	Parity    string `json:"parity"`

	file string
}

const (
	hintF = "Vaatii MODBUS 40 -lisävarusteen (RS-485, A/B/GND). Osoite asetetaan pumpun valikossa 5.3.11. Käytä USB–RS485-sovitinta tai RS485–Modbus TCP -yhdyskäytävää."
	hintS = "Modbus TCP kytketään päälle pumpun valikossa 7.5.9. Ohjelmisto vähintään 2.2.1. Pumppu hyväksyy vain lähiverkon yksityiset IP-osoitteet."
	hintT = "BMS/Modbus kytketään päälle pumpun näytöltä (Asetukset → BMS), portti 502. Vain Genesis-alustan pumput."
)

var models = buildModels()

func buildModels() []Model {
	var out []Model
	add := func(series, file, names string) {
		for _, n := range strings.Split(names, ",") {
			m := Model{ID: "nibe-" + strings.ToLower(strings.ReplaceAll(n, " ", "")), Name: n, Brand: "NIBE", Series: series, file: file}
			if series == "F" {
				m.Transport, m.Hint, m.Baud, m.Parity = "rtu", hintF, 9600, "N"
			} else {
				m.Transport, m.Hint, m.Baud, m.Parity = "tcp", hintS, 9600, "N"
			}
			out = append(out, m)
		}
	}
	add("S", "s1155_s1255", "S1155,S1255")
	add("S", "s1156_s1256", "S1156,S1256")
	add("S", "s735", "S735,S735C")
	add("S", "s320_s325", "S320,S325")
	add("S", "s330_s332", "S330,S332")
	add("S", "s2125", "S2125")
	add("S", "vvms320_vvms325", "VVM S320,VVM S325")
	add("S", "vvms500", "VVM S500")
	add("S", "smos40", "SMO S40")
	add("F", "f1145_f1245_f1345_f1355", "F1145,F1245,F1345,F1355")
	add("F", "f1155_f1255", "F1155,F1255")
	add("F", "f370_f372_f470", "F370,F372,F470")
	add("F", "f730_f750", "F730,F750")
	add("F", "vvm225_vvm310_vvm320_vvm325_vvm500", "VVM 225,VVM 310,VVM 320,VVM 325,VVM 500")
	add("F", "smo20", "SMO 20")
	add("F", "smo40", "SMO 40")
	for _, t := range [][3]string{
		{"thermia-inverter", "Calibra / Atlas / Diplomat Inverter (Genesis)", "inverter"},
		{"thermia-mega", "Mega (Genesis)", "mega"},
	} {
		out = append(out, Model{ID: t[0], Name: t[1], Brand: "Thermia", Series: "Genesis", Transport: "tcp",
			Hint: hintT, Baud: 19200, Parity: "E", file: t[2]})
	}
	return out
}

func findModel(id string) (Model, bool) {
	for _, m := range models {
		if m.ID == id {
			return m, true
		}
	}
	return Model{}, false
}

func ptr(v float64) *float64 { return &v }

func loadRegisters(m Model) ([]*Register, error) {
	var regs []*Register
	var err error
	if m.Brand == "Thermia" {
		regs, err = loadThermia(m.file)
	} else {
		regs, err = loadNibe(m)
	}
	// The main view shows one setting as a measurement: degree minutes.
	shown := map[string]bool{}
	for _, role := range roles {
		for _, id := range role.candidates(m) {
			shown[id] = true
		}
	}
	for _, r := range regs {
		r.Hidden = r.setting && !r.Writable && !shown[r.ID]
	}
	return regs, err
}

const (
	infoReset  = "Kuittaa aktiiviset hälytykset."
	infoCurve  = "Lämpökäyrän jyrkkyys. Suurempi numero nostaa menovettä pakkasella. 0 ottaa käyttöön pumppuun tallennetun oman käyrän."
	infoOffset = "Lämpökäyrän siirto askelina, ei asteina. Muuttaa menovettä yhtä paljon kaikilla ulkolämpötiloilla."
	infoRoom   = "Huonelämpötilan asetusarvo. Vaikuttaa vain, jos huoneanturi ohjaa lämmitystä."
	infoWater  = "Käyttöveden lämpötilataso."
)

// nibeWritable is the complete list of NIBE settings this tool changes, by
// series. They are everyday settings from the pump's own menus, and each number
// means the same in every supported model. All others are installer settings.
var nibeWritable = map[string]map[string]string{
	"S": {
		"40023": infoReset,
		"40027": infoCurve, "40026": infoCurve, // climate systems 1 and 2
		"40031": infoOffset, "40030": infoOffset,
		"40207": infoRoom, "40206": infoRoom,
		"40057": infoWater,
	},
	"F": {
		"45171": infoReset,
		"47007": infoCurve, "47006": infoCurve,
		"47011": infoOffset, "47010": infoOffset,
		"47398": infoRoom, "47397": infoRoom,
		"47041": infoWater,
	},
}

func loadNibe(m Model) ([]*Register, error) {
	b, err := dataFS.ReadFile("data/nibe/" + m.file + ".json")
	if err != nil {
		return nil, err
	}
	var raw map[string]struct {
		Title, Info, Unit, Size string
		Factor                  float64
		Min, Max, Default       *float64
		Mappings                map[string]string
		Write                   bool
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	var out []*Register
	for id, v := range raw {
		n, err := strconv.Atoi(id)
		if err != nil || n > 65535 || v.Factor <= 0 {
			return nil, fmt.Errorf("virheellinen rekisteri %s", id)
		}
		r := &Register{ID: id, Title: strings.ReplaceAll(v.Title, "\u00ad", ""), Info: v.Info, Unit: v.Unit, Kind: "holding", Scale: v.Factor,
			Mappings: v.Mappings, addr: uint16(n), size: v.Size, setting: v.Write}
		if m.Series == "S" {
			// NIBE M12676EN: 30002 is input register 1, 40012 holding register 11.
			r.addr = uint16(n%10000 - 1)
			if n < 40000 {
				r.Kind = "input"
			}
		}
		// Published limits are raw register values.
		if v.Min != nil && v.Max != nil && *v.Min < *v.Max {
			r.Min, r.Max = ptr(*v.Min/v.Factor), ptr(*v.Max/v.Factor)
			if v.Default != nil {
				r.Default = ptr(*v.Default / v.Factor)
			}
		}
		if id == "45171" || id == "40023" { // alarm reset: write 1
			r.Min, r.Max = ptr(1), ptr(1)
		}
		if info, ok := nibeWritable[m.Series][id]; ok {
			r.Info = info
			if info == infoOffset {
				r.Unit = "" // the source says °C, but the value is in steps
			}
			// A value needs limits to be checked against, and the word order of
			// 32-bit writes differs between units.
			r.Writable = v.Write && r.Min != nil && r.words() == 1 && r.Kind == "holding"
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

var thermiaDemand = map[string]string{"0": "Pois", "1": "Käsikäyttö", "2": "Sulatus", "3": "Käyttövesi", "4": "Lämmitys",
	"5": "Jäähdytys", "6": "Allas", "7": "Legionellan esto", "8": "Passiivijäähdytys", "98": "Valmiustila", "99": "Ei tarvetta"}

// Thermia publishes no limits in the source data, so only these are writable,
// within deliberately narrow limits of our own.
var thermiaWritable = map[string]struct {
	min, max float64
	info     string
}{
	"coil_reset_all_alarms":                   {1, 1, infoReset},
	"coil_enable_tap_water":                   {0, 1, "Sallii käyttöveden lämmityksen."},
	"coil_enable_heat":                        {0, 1, "Sallii lämmityksen. Talo voi jäätyä pakkasella, jos lämmitys on pois päältä."},
	"holding_comfort_wheel_setting":           {10, 30, "Haluttu sisälämpötila."},
	"holding_heating_season_stop_temperature": {5, 25, "Ulkolämpötila, jonka yläpuolella lämmitys pysähtyy."},
	"holding_start_temperature_tap_water":     {30, 55, "Käyttöveden lämmitys käynnistyy tässä lämpötilassa. Pitää olla selvästi pysäytyslämpötilaa alempi."},
	"holding_stop_temperature_tap_water":      {35, 60, "Käyttöveden lämmitys pysähtyy tässä lämpötilassa. Pitää olla selvästi käynnistyslämpötilaa korkeampi."},
}

func loadThermia(kind string) ([]*Register, error) {
	b, err := dataFS.ReadFile("data/thermia.json")
	if err != nil {
		return nil, err
	}
	var raw []struct {
		Name, Kind, Type string
		Addr             uint16
		Scale            float64
		Mega, Inverter   bool
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	var out []*Register
	for _, v := range raw {
		if kind == "mega" && !v.Mega || kind == "inverter" && !v.Inverter {
			continue
		}
		title := v.Name
		for _, p := range []string{"coil_", "dinput_", "input_", "holding_"} {
			title = strings.TrimPrefix(title, p)
		}
		title = strings.ReplaceAll(title, "_", " ")
		title = strings.ToUpper(title[:1]) + title[1:]
		r := &Register{ID: map[string]string{"coil": "C", "dinput": "D", "input": "I", "holding": "H"}[v.Kind] + strconv.Itoa(int(v.Addr)),
			Title: title, Kind: v.Kind, Scale: v.Scale, addr: v.Addr, Unit: thermiaUnit(v.Name),
			setting: v.Kind == "coil" || v.Kind == "holding"}
		switch v.Type {
		case "bit":
			r.size = "bit"
			r.Mappings = map[string]string{"0": "Ei", "1": "Kyllä"}
		case "status":
			r.size, r.Mappings = "enum", thermiaDemand
		case "long":
			r.size = "u32"
		case "long_le":
			r.size = "u32le"
		default:
			r.size = "t16"
		}
		if l, ok := thermiaWritable[v.Name]; ok {
			r.Writable, r.Min, r.Max, r.Info, r.OwnLimit = true, ptr(l.min), ptr(l.max), l.info, v.Kind == "holding"
		}
		out = append(out, r)
	}
	return out, nil
}

// thermiaUnit derives the unit from the register name; the source has none.
func thermiaUnit(n string) string {
	has := func(s string) bool { return strings.Contains(n, s) }
	switch {
	case strings.HasPrefix(n, "coil_"), strings.HasPrefix(n, "dinput_"):
		return ""
	case has("operating_hours"):
		return "h"
	case has("rpm"):
		return "rpm"
	case has("opening_degree"), has("percent"), has("pump_speed"), has("allowed_speed"), has("standby_speed"):
		return "%"
	case has("_voltage"):
		return "V"
	case has("l1_current"), has("l2_current"), has("l3_current"):
		return "A"
	case has("kwh"):
		return "kWh"
	case has("pressure_side"):
		return "bar"
	case has("superheat"), has("sub_cooling"):
		return "K"
	case has("temperature"), has("comfort_wheel"), has("calculated_set_point"):
		return "°C"
	}
	return ""
}

// profile describes how to talk to a model.
type profile struct {
	maxWords uint16
	pace     time.Duration
	timeout  time.Duration
	writeFC  byte
	lowFirst bool
}

func profileFor(m Model, wordSwap bool) profile {
	switch m.Series {
	case "S": // at most 20 registers per query and 100 per second
		return profile{20, 200 * time.Millisecond, 3 * time.Second, fcWriteMulti, true}
	case "F": // MODBUS 40 answers one value at a time within 2.1 s
		return profile{1, 20 * time.Millisecond, 3 * time.Second, fcWriteMulti, wordSwap}
	}
	return profile{16, 100 * time.Millisecond, 3 * time.Second, fcWriteSingle, false}
}

// batches groups registers with consecutive addresses; gaps are never read.
func batches(regs []*Register, maxWords uint16) [][]*Register {
	s := append([]*Register(nil), regs...)
	sort.Slice(s, func(i, j int) bool {
		if s[i].Kind != s[j].Kind {
			return s[i].Kind < s[j].Kind
		}
		return s[i].addr < s[j].addr
	})
	var out [][]*Register
	for _, r := range s {
		if n := len(out); n > 0 {
			b := out[n-1]
			l := b[len(b)-1]
			if l.Kind == r.Kind && l.addr+l.words() == r.addr && r.addr+r.words()-b[0].addr <= maxWords {
				out[n-1] = append(b, r)
				continue
			}
		}
		out = append(out, []*Register{r})
	}
	return out
}

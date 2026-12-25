package main

import (
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func init() { pollInterval = 200 * time.Millisecond }

func demo(t *testing.T, model string) *Session {
	t.Helper()
	s, err := openSession(ConnectRequest{Model: model, Transport: "demo", Unit: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func waitFor(t *testing.T, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if f() {
			return
		}
	}
	t.Fatal("aikakatkaisu: " + what)
}

// Every model loads, has the main sensors and polls cleanly in the simulator.
func TestAllModels(t *testing.T) {
	seen := map[string]bool{}
	for _, m := range models {
		if seen[m.file] {
			continue
		}
		seen[m.file] = true
		t.Run(m.ID, func(t *testing.T) {
			t.Parallel()
			s := demo(t, m.ID)
			waitFor(t, "ensimmäinen luku", func() bool { return s.Status().Online })
			st := s.Status()
			got := map[string]Card{}
			for _, c := range st.Cards {
				got[c.Key] = c
			}
			for _, k := range []string{"outdoor", "return", "calc", "prio", "alarm"} {
				if got[k].Value.Value == nil {
					t.Errorf("%s puuttuu: %+v", k, got[k])
				}
			}
			if v := got["outdoor"].Value.Value; v != nil && (*v < -7.1 || *v > -5.3) {
				t.Errorf("ulkolämpötila %v", *v)
			}
			if len(st.Alarms) == 0 {
				t.Error("simuloitu hälytys puuttuu")
			}
			for _, r := range s.regs {
				if r.Writable && (r.Min == nil || r.words() != 1 || r.Kind == "input" || r.Kind == "dinput") {
					t.Errorf("%s ei saisi olla kirjoitettava", r.ID)
				}
			}
			s.Unlock(true)
			if _, err := s.Write(alarmResetID(m), 1); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "hälytyksen poistuminen", func() bool { return len(s.Status().Alarms) == 0 })
		})
	}
}

// Addresses from NIBE's documents: M12676EN for the S series and the
// MODBUS 40 guide, which puts the full number 40004 (0x9C44) on the wire.
func TestAddresses(t *testing.T) {
	for _, c := range []struct {
		model, id, kind string
		addr            uint16
	}{
		{"nibe-s1255", "30002", "input", 1},
		{"nibe-s1255", "40012", "holding", 11},
		{"nibe-s1255", "40023", "holding", 22},
		{"nibe-s1255", "31976", "input", 1975},
		{"nibe-f1255", "40004", "holding", 0x9C44},
		{"nibe-f1255", "43005", "holding", 43005},
		{"thermia-inverter", "I13", "input", 13},
		{"thermia-inverter", "C3", "coil", 3},
	} {
		m, _ := findModel(c.model)
		regs, err := loadRegisters(m)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, r := range regs {
			if r.ID == c.id {
				found = true
				if r.addr != c.addr || r.Kind != c.kind {
					t.Errorf("%s %s: %s %d", c.model, c.id, r.Kind, r.addr)
				}
			}
		}
		if !found {
			t.Errorf("%s: %s puuttuu", c.model, c.id)
		}
	}
}

func TestDecode(t *testing.T) {
	for _, c := range []struct {
		size  string
		words []uint16
		low   bool
		want  float64
		ok    bool
	}{
		{"s16", []uint16{0xFFC2}, false, -6.2, true},
		{"s16", []uint16{0x8000}, false, 0, false},
		{"t16", []uint16{0x7FFF}, false, 0, false},
		{"s8", []uint16{0xFFFB}, false, -0.5, true},
		{"s8", []uint16{0x00FB}, false, -0.5, true},
		{"u8", []uint16{0xFF}, false, 0, false},
		{"u16", []uint16{0xFFFF}, false, 0, false},
		{"u32", []uint16{1, 2}, false, 6553.8, true},
		{"u32", []uint16{2, 1}, true, 6553.8, true},
		{"u32le", []uint16{2, 1}, false, 6553.8, true},
		{"s32", []uint16{0xFFFF, 0xFFFF}, true, -0.1, true},
		{"s32", []uint16{0, 0x8000}, true, 0, false},
	} {
		got, ok := (&Register{size: c.size, Scale: 10}).decode(c.words, c.low)
		if ok != c.ok || ok && got != c.want {
			t.Errorf("%s %v: %v %v", c.size, c.words, got, ok)
		}
	}
}

func TestWriteGuards(t *testing.T) {
	s := demo(t, "nibe-s1255")
	if _, err := s.Write("40031", 2); err == nil {
		t.Error("lukittu kirjoitus onnistui")
	}
	s.Unlock(true)
	for id, v := range map[string]float64{
		"40031": 11,    // above the limit
		"40057": 3,     // not among the options
		"30002": 5,     // input register
		"40019": 0,     // degree minutes: shown, but not on the list
		"40182": 1,     // installer setting
		"40207": 21.55, // finer than the register
	} {
		if _, err := s.Write(id, v); err == nil {
			t.Errorf("%s=%v hyväksyttiin", id, v)
		}
	}
	for id, v := range map[string]float64{"40031": -3, "40207": 21.5, "40057": 4} {
		if got, err := s.Write(id, v); err != nil || *got.Value != v {
			t.Errorf("%s: %v %v", id, got, err)
		}
	}
	th := demo(t, "thermia-inverter")
	th.Unlock(true)
	for id, v := range map[string]float64{"H22": 48.5, "C8": 0} {
		if got, err := th.Write(id, v); err != nil || *got.Value != v {
			t.Errorf("%s: %v %v", id, got, err)
		}
	}
	if _, err := th.Write("H22", 70); err == nil {
		t.Error("H22=70 hyväksyttiin")
	}
}

// Only the listed NIBE settings can be changed, and each number must mean the
// same in every model. Every other setting is hidden and refuses all values.
func TestSettings(t *testing.T) {
	want := map[string]map[string]string{
		"S": {"40023": "Reset alarm", "40027": "Heating curve climate system 1", "40026": "Heating curve climate system 2",
			"40031": "Heating offset climate system 1", "40030": "Heating offset climate system 2",
			"40207": "Room sensor set point value climate system 1", "40206": "Room sensor set point value climate system 2",
			"40057": "Hot water"},
		"F": {"45171": "Alarm Reset", "47007": "Heat Curve S1", "47006": "Heat Curve S2", "47011": "Heat Offset S1",
			"47010": "Heat Offset S2", "47398": "Room sensor setpoint S1", "47397": "Room sensor setpoint S2",
			"47041": "Hot water comfort mode"},
		"Genesis": {"C3": "Reset all alarms", "C8": "Enable tap water", "C9": "Enable heat", "H5": "Comfort wheel setting",
			"H16": "Heating season stop temperature", "H22": "Start temperature tap water", "H23": "Stop temperature tap water"},
	}
	degreeMinutes := map[string]bool{"40012": true, "40019": true, "43005": true}
	for _, m := range models {
		regs, err := loadRegisters(m)
		if err != nil {
			t.Fatal(err)
		}
		writable, hidden := 0, 0
		for _, r := range regs {
			title, ok := want[m.Series][r.ID]
			if r.Writable != ok || ok && (!strings.HasPrefix(r.Title, title) || r.Info == "" || r.Hidden) {
				t.Errorf("%s: %+v", m.ID, r)
			}
			if ok {
				writable++
				continue
			}
			if r.Hidden != (r.setting && !(m.Brand == "NIBE" && degreeMinutes[r.ID])) {
				t.Errorf("%s: %s piilossa=%v", m.ID, r.ID, r.Hidden)
			}
			if r.Hidden {
				hidden++
			}
			for _, v := range []float64{0, 1, 20} {
				if _, err := r.encode(v); err == nil {
					t.Errorf("%s: %s hyväksyi arvon %v", m.ID, r.ID, v)
				}
			}
		}
		if writable < 5 || hidden < 100 {
			t.Errorf("%s: muutettavia %d, piilotettuja %d", m.ID, writable, hidden)
		}
	}
}

// The Thermia hot water start temperature must stay below the stop temperature.
func TestHotWaterGap(t *testing.T) {
	s := demo(t, "thermia-inverter") // starts at 44, stops at 52
	s.Unlock(true)
	for _, c := range []struct {
		id    string
		value float64
		ok    bool
	}{
		{"H22", 50, false},
		{"H22", 49.01, false},
		{"H22", 49, true},
		{"H23", 45, false},
		{"H23", 51.99, false},
		{"H22", 47.1, true},
		{"H23", 50.1, true}, // 50.1 - 47.1 is not exactly 3 in binary
	} {
		before := *s.mustRead(t, c.id).Value
		_, err := s.Write(c.id, c.value)
		want := before
		if c.ok {
			want = c.value
		}
		if after := *s.mustRead(t, c.id).Value; (err == nil) != c.ok || after != want {
			t.Errorf("%s=%v: %v, arvo nyt %v", c.id, c.value, err, after)
		}
	}
	// If the other limit cannot be read, nothing is written.
	s.byID["H23"].addr = 9999
	if _, err := s.Write("H22", 40); err == nil || !strings.Contains(err.Error(), "mitään ei kirjoitettu") {
		t.Error(err)
	}
	if v := *s.mustRead(t, "H22").Value; v != 47.1 {
		t.Errorf("H22 on nyt %v", v)
	}
}

func (s *Session) mustRead(t *testing.T, id string) Value {
	t.Helper()
	v, err := s.readNow(id)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// A setting that the pump does not have is not written either.
func TestWriteMissingSetting(t *testing.T) {
	s := demo(t, "nibe-s1255")
	s.Unlock(true)
	s.byID["40026"].addr = 9999
	if _, err := s.Write("40026", 5); err == nil || !strings.Contains(err.Error(), "mitään ei kirjoitettu") {
		t.Error(err)
	}
}

func TestReadAll(t *testing.T) {
	s := demo(t, "thermia-inverter")
	if err := s.ReadAll(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "kaikkien luku", func() bool { return len(s.Values()) == len(s.regs) })
	for id, v := range s.Values() {
		if v.Error != "" {
			t.Errorf("%s: %s", id, v.Error)
		}
	}
}

func TestBatches(t *testing.T) {
	m, _ := findModel("nibe-s1255")
	regs, _ := loadRegisters(m)
	n := 0
	for _, b := range batches(regs, 20) {
		next := b[0].addr
		for _, r := range b {
			// Overlapping or missing addresses must start a new request.
			if r.addr != next || r.Kind != b[0].Kind {
				t.Fatalf("aukko kohdassa %s", r.ID)
			}
			next += r.words()
			n++
		}
		if next-b[0].addr > 20 {
			t.Fatal("liian pitkä pyyntö")
		}
	}
	if n != len(regs) {
		t.Fatalf("%d/%d", n, len(regs))
	}
}

// fakePort answers RTU requests a few bytes at a time.
type fakePort struct {
	req, out []byte
	reply    func([]byte) []byte
}

func (p *fakePort) Write(b []byte) (int, error) { p.req = b; p.out = p.reply(b); return len(b), nil }
func (p *fakePort) Read(b []byte) (int, error) {
	n := copy(b[:min(len(b), 2)], p.out)
	p.out = p.out[n:]
	return n, nil
}
func (p *fakePort) Close() error                       { return nil }
func (p *fakePort) ResetInputBuffer() error            { p.out = nil; return nil }
func (p *fakePort) SetReadTimeout(time.Duration) error { return nil }

func withCRC(b ...byte) []byte { return binary.LittleEndian.AppendUint16(b, crc16(b)) }

func TestRTU(t *testing.T) {
	var answer []byte
	port := &fakePort{reply: func([]byte) []byte { return append([]byte(nil), answer...) }}
	c := &client{unit: 1, dial: func() (transport, error) { return &rtuTransport{port, 50 * time.Millisecond}, nil }}
	answer = withCRC(1, 3, 2, 0xFF, 0xC2)
	w, err := c.read(fcReadHolding, 40004, 1)
	if err != nil || w[0] != 0xFFC2 {
		t.Fatal(w, err)
	}
	// 01 03 9C 44 00 01, CRC sent low byte first
	if want := withCRC(1, 3, 0x9C, 0x44, 0, 1); string(port.req) != string(want) {
		t.Errorf("pyyntö % x", port.req)
	}
	if crc16([]byte{1, 3, 0, 0, 0, 10}) != 0xCDC5 { // published example: C5 CD
		t.Error("CRC")
	}
	answer = withCRC(1, 0x10, 0xB7, 0xA3, 0, 1)
	if err := c.write(fcWriteMulti, 47011, 2); err != nil {
		t.Error(err)
	}
	answer = withCRC(1, 0x83, 2)
	if _, err := c.read(fcReadHolding, 1, 1); err != (modbusException{3, 2}) {
		t.Error(err)
	}
	answer = []byte{1, 3, 2, 0, 1, 0, 0}
	if _, err := c.read(fcReadHolding, 1, 1); err == nil || !strings.Contains(err.Error(), "tarkistussumma") {
		t.Error(err)
	}
	answer = nil
	if _, err := c.read(fcReadHolding, 1, 1); err == nil || !strings.Contains(err.Error(), "aikakatkaisu") {
		t.Error(err)
	}
}

func TestServerAccess(t *testing.T) {
	s := newServer("127.0.0.1:9")
	for _, c := range []struct {
		host, token, query string
		want               int
	}{
		{"127.0.0.1:9", s.token, "", 200},
		{"127.0.0.1:9", "", "?t=" + s.token, 200},
		{"127.0.0.1:9", "", "", 403},
		{"evil.example", s.token, "", 403},
	} {
		r := httptest.NewRequest("GET", "/api/info"+c.query, nil)
		r.Host = c.host
		r.Header.Set("X-Token", c.token)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("%+v: %d", c, w.Code)
		}
	}
	r := httptest.NewRequest(http.MethodPost, "/api/unlock?t="+s.token, strings.NewReader("true"))
	r.Host = "127.0.0.1:9"
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Error("POST hyväksyi tunnuksen osoitteesta")
	}
}

func TestReconnect(t *testing.T) {
	s := demo(t, "nibe-s1255")
	waitFor(t, "yhteys", func() bool { return s.Status().Online })
	s.client.mu.Lock()
	s.client.tr.Close() // link drops between polls
	s.client.mu.Unlock()
	waitFor(t, "katkos", func() bool { return !s.Status().Online })
	waitFor(t, "palautuminen", func() bool { return s.Status().Online })
}

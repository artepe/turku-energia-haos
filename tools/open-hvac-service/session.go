package main

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ConnectRequest is what the connection form sends.
type ConnectRequest struct {
	Model     string `json:"model"`
	Transport string `json:"transport"` // tcp, rtu or demo
	Host      string `json:"host"`
	Port      int    `json:"port"`
	Serial    string `json:"serial"`
	Baud      int    `json:"baud"`
	Parity    string `json:"parity"`
	Unit      int    `json:"unit"`
	WordSwap  bool   `json:"wordSwap"`
}

// Value is the latest reading of a register.
type Value struct {
	Value *float64  `json:"value"` // nil: no sensor
	Text  string    `json:"text"`
	Error string    `json:"error,omitempty"`
	Time  time.Time `json:"time"`
}

type LogEntry struct {
	Time time.Time `json:"time"`
	Kind string    `json:"kind"` // info, write, alarm, error
	Text string    `json:"text"`
}

type Sample struct {
	T int64               `json:"t"` // Unix milliseconds
	V map[string]*float64 `json:"v"`
}

type Card struct {
	Role
	ID    string `json:"id"`
	Title string `json:"title"`
	Value
}

type Status struct {
	Connected bool       `json:"connected"` // a session exists
	Online    bool       `json:"online"`    // the last poll succeeded
	Demo      bool       `json:"demo"`
	Error     string     `json:"error,omitempty"`
	Model     *Model     `json:"model,omitempty"`
	Target    string     `json:"target,omitempty"`
	Unlocked  bool       `json:"unlocked"`
	Cards     []Card     `json:"cards"`
	Alarms    []string   `json:"alarms"`
	ResetID   string     `json:"resetId"`
	Log       []LogEntry `json:"log"`
	ReadDone  int        `json:"readDone"`
	ReadTotal int        `json:"readTotal"`
	Updated   time.Time  `json:"updated"`
}

var pollInterval = 5 * time.Second

const maxSamples = 17280 // 24 h at one per 5 s

type Session struct {
	model   Model
	prof    profile
	client  *client
	regs    []*Register
	byID    map[string]*Register
	poll    []*Register
	target  string
	demo    bool
	cancel  context.CancelFunc
	ctx     context.Context
	wg      sync.WaitGroup
	onClose func()

	mu          sync.Mutex
	values      map[string]Value
	unsupported map[string]bool
	history     []Sample
	log         []LogEntry
	online      bool
	lastErr     string
	unlocked    bool
	readDone    int
	readTotal   int
	updated     time.Time
	alarmKey    string
}

func openSession(req ConnectRequest) (*Session, error) {
	m, ok := findModel(req.Model)
	if !ok {
		return nil, errors.New("valitse pumppumalli")
	}
	if req.Unit < 1 || req.Unit > 247 {
		return nil, errors.New("Modbus-osoitteen pitää olla 1–247")
	}
	regs, err := loadRegisters(m)
	if err != nil {
		return nil, err
	}
	s := &Session{model: m, prof: profileFor(m, req.WordSwap), regs: regs, byID: map[string]*Register{},
		values: map[string]Value{}, unsupported: map[string]bool{}}
	for _, r := range regs {
		s.byID[r.ID] = r
	}
	c := &client{unit: byte(req.Unit), pace: s.prof.pace}
	switch req.Transport {
	case "demo":
		sim, err := startSimulator(m, regs, s.prof)
		if err != nil {
			return nil, err
		}
		s.demo, s.target, s.onClose = true, "simulaattori", sim.Close
		c.pace = 0 // no real bus to protect
		addr := sim.Addr()
		c.dial = func() (transport, error) { return dialTCP(addr, s.prof.timeout) }
	case "tcp":
		if req.Host == "" || req.Port < 1 || req.Port > 65535 {
			return nil, errors.New("anna pumpun IP-osoite ja portti")
		}
		s.target = joinHostPort(req.Host, req.Port)
		c.dial = func() (transport, error) { return dialTCP(s.target, s.prof.timeout) }
	case "rtu":
		if req.Serial == "" || req.Baud <= 0 {
			return nil, errors.New("valitse sarjaportti ja nopeus")
		}
		s.target = fmt.Sprintf("%s %d 8%s1", req.Serial, req.Baud, req.Parity)
		c.dial = func() (transport, error) { return dialRTU(req.Serial, req.Baud, req.Parity, s.prof.timeout) }
	default:
		return nil, errors.New("tuntematon yhteystapa")
	}
	s.client = c
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.poll = s.pollSet()

	// Prove that the unit answers before reporting success. A Modbus exception
	// proves it too.
	if err := s.probe(); err != nil {
		s.Close()
		return nil, err
	}
	s.addLog("info", "Yhdistetty: "+m.Brand+" "+m.Name+", "+s.target)
	s.wg.Add(1)
	go s.pollLoop()
	return s, nil
}

func (s *Session) probe() error {
	r := s.byID[roles[0].candidates(s.model)[0]]
	_, err := s.client.read(r.readFC(), r.addr, 1)
	var ex modbusException
	if errors.As(err, &ex) {
		if ex.code == 10 || ex.code == 11 {
			return err // gateway answered, pump did not
		}
		return nil
	}
	return err
}

func (s *Session) Close() {
	s.cancel()
	s.client.Close()
	s.wg.Wait()
	if s.onClose != nil {
		s.onClose()
	}
}

func (s *Session) pollSet() []*Register {
	seen := map[string]bool{}
	var out []*Register
	add := func(r *Register) {
		if r != nil && !seen[r.ID] {
			seen[r.ID] = true
			out = append(out, r)
		}
	}
	for _, role := range roles {
		for _, id := range role.candidates(s.model) {
			add(s.byID[id])
		}
	}
	if s.model.Series == "Genesis" {
		for _, r := range s.regs {
			if isThermiaAlarm(r) {
				add(r)
			}
		}
	}
	return out
}

func isThermiaAlarm(r *Register) bool {
	return r.Kind == "dinput" && r.addr < 86 && (r.addr < 5 || strings.Contains(strings.ToLower(r.Title), "alarm"))
}

func (s *Session) addLog(kind, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.addLogLocked(kind, text)
}

func (s *Session) addLogLocked(kind, text string) {
	s.log = append(s.log, LogEntry{time.Now(), kind, text})
	if len(s.log) > 500 {
		s.log = s.log[len(s.log)-500:]
	}
}

func (s *Session) pollLoop() {
	defer s.wg.Done()
	for {
		start := time.Now()
		s.mu.Lock()
		var regs []*Register
		for _, r := range s.poll {
			if !s.unsupported[r.ID] {
				regs = append(regs, r)
			}
		}
		s.mu.Unlock()
		err := s.readRegs(regs, nil)
		if s.ctx.Err() != nil {
			return
		}
		s.finishPoll(err)
		select {
		case <-s.ctx.Done():
			return
		case <-time.After(max(pollInterval-time.Since(start), pollInterval/10)):
		}
	}
}

func (s *Session) finishPoll(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		if s.online || s.lastErr == "" {
			s.addLogLocked("error", "Yhteysvirhe: "+err.Error())
		}
		s.online, s.lastErr = false, err.Error()
		return
	}
	if s.lastErr != "" {
		s.addLogLocked("info", "Yhteys palautui")
	}
	s.online, s.lastErr, s.updated = true, "", time.Now()
	sample := Sample{T: s.updated.UnixMilli(), V: map[string]*float64{}}
	for _, c := range s.cardsLocked() {
		sample.V[c.Key] = c.Value.Value
	}
	s.history = append(s.history, sample)
	if len(s.history) > maxSamples {
		s.history = s.history[len(s.history)-maxSamples:]
	}
	key := strings.Join(s.alarmsLocked(), "; ")
	if key != s.alarmKey {
		if key != "" {
			s.addLogLocked("alarm", key)
		} else {
			s.addLogLocked("info", "Hälytykset poistuneet")
		}
		s.alarmKey = key
	}
}

// readRegs reads the registers in batches. It returns an error only when the
// link itself fails; rejected registers are recorded individually.
func (s *Session) readRegs(regs []*Register, progress func(int)) error {
	for _, b := range batches(regs, s.prof.maxWords) {
		if err := s.ctx.Err(); err != nil {
			return err
		}
		if err := s.readBatch(b); err != nil {
			return err
		}
		if progress != nil {
			progress(len(b))
		}
	}
	return nil
}

func (s *Session) readBatch(b []*Register) error {
	last := b[len(b)-1]
	words, err := s.client.read(b[0].readFC(), b[0].addr, last.addr+last.words()-b[0].addr)
	var ex modbusException
	if errors.As(err, &ex) {
		if ex.code == 10 || ex.code == 11 {
			return err // a gateway speaking for a silent pump
		}
		if len(b) > 1 { // one bad address rejects the lot: read individually
			for _, r := range b {
				if err := s.readBatch([]*Register{r}); err != nil {
					return err
				}
			}
			return nil
		}
		s.mu.Lock()
		if ex.code == 2 {
			s.unsupported[b[0].ID] = true
		}
		s.values[b[0].ID] = Value{Error: ex.Error(), Text: "ei saatavilla", Time: time.Now()}
		s.mu.Unlock()
		return nil
	}
	if err != nil {
		return err
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range b {
		o := r.addr - b[0].addr
		v := Value{Text: "ei anturia", Time: now}
		if x, ok := r.decode(words[o:o+r.words()], s.prof.lowFirst); ok {
			v.Value, v.Text = &x, r.format(x)
		}
		s.values[r.ID] = v
	}
	return nil
}

func (r *Register) format(v float64) string {
	if t := r.Mappings[strconv.FormatFloat(v, 'f', -1, 64)]; t != "" {
		if fi := finnish[t]; fi != "" {
			t = fi
		}
		return t
	}
	t := strings.ReplaceAll(strconv.FormatFloat(v, 'f', -1, 64), ".", ",")
	if r.Unit != "" {
		t += " " + r.Unit
	}
	return t
}

var finnish = map[string]string{"Off": "Pois", "OFF": "Pois", "On": "Päällä", "ON": "Päällä", "Hot Water": "Käyttövesi",
	"Heat": "Lämmitys", "Pool": "Allas", "Pool 2": "Allas 2", "Transfer": "Siirto", "Cooling": "Jäähdytys",
	"Stopped": "Pysähdyksissä", "Starting": "Käynnistyy", "Running": "Käy", "Stopping": "Pysähtyy",
	"Alarm": "Hälytys", "No alarm": "Ei hälytystä"}

func (s *Session) cardsLocked() []Card {
	var out []Card
	for _, role := range roles {
		var best *Card
		for _, id := range role.candidates(s.model) {
			r := s.byID[id]
			if r == nil || s.unsupported[id] {
				continue
			}
			v := s.values[id]
			c := Card{Role: role, ID: id, Title: r.Title, Value: v}
			c.Unit = r.Unit
			if best == nil {
				best = &c
			}
			if v.Value != nil {
				best = &c
				break
			}
		}
		if best != nil {
			out = append(out, *best)
		}
	}
	return out
}

func (s *Session) alarmsLocked() []string {
	out := []string{}
	if s.model.Series == "Genesis" {
		for _, r := range s.poll {
			if v := s.values[r.ID].Value; isThermiaAlarm(r) && v != nil && *v != 0 {
				out = append(out, r.Title+" ("+r.ID+")")
			}
		}
		return out
	}
	id := map[string]string{"F": "45001", "S": "31976"}[s.model.Series]
	if v := s.values[id].Value; v != nil && *v != 0 {
		out = append(out, fmt.Sprintf("Hälytys %.0f", *v))
	}
	return out
}

func (s *Session) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	reset := alarmResetID(s.model)
	if s.byID[reset] == nil {
		reset = ""
	}
	m := s.model
	return Status{Connected: true, Online: s.online, Demo: s.demo, Error: s.lastErr, Model: &m, Target: s.target,
		Unlocked: s.unlocked, Cards: s.cardsLocked(), Alarms: s.alarmsLocked(), ResetID: reset,
		Log: append([]LogEntry(nil), s.log...), ReadDone: s.readDone, ReadTotal: s.readTotal, Updated: s.updated}
}

func (s *Session) Values() map[string]Value {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]Value, len(s.values))
	for k, v := range s.values {
		out[k] = v
	}
	return out
}

func (s *Session) History(since int64) []Sample {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := sort.Search(len(s.history), func(i int) bool { return s.history[i].T > since })
	return append([]Sample{}, s.history[i:]...)
}

func (s *Session) Read(ids []string) error {
	var regs []*Register
	for _, id := range ids {
		r := s.byID[id]
		if r == nil {
			return fmt.Errorf("tuntematon rekisteri %s", id)
		}
		regs = append(regs, r)
	}
	return s.readRegs(regs, nil)
}

// ReadAll reads every register in the background.
func (s *Session) ReadAll() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readTotal > 0 {
		return errors.New("luku on jo käynnissä")
	}
	if s.ctx.Err() != nil {
		return errors.New("yhteys on suljettu")
	}
	s.readDone, s.readTotal = 0, len(s.regs)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		err := s.readRegs(s.regs, func(n int) {
			s.mu.Lock()
			s.readDone += n
			s.mu.Unlock()
		})
		s.mu.Lock()
		defer s.mu.Unlock()
		if err != nil {
			s.addLogLocked("error", fmt.Sprintf("Kaikkien rekisterien luku keskeytyi (%d/%d): %v", s.readDone, s.readTotal, err))
		} else {
			s.addLogLocked("info", fmt.Sprintf("Luettu %d rekisteriä", s.readTotal))
		}
		s.readTotal = 0
	}()
	return nil
}

func (s *Session) Unlock(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.unlocked != on {
		s.unlocked = on
		s.addLogLocked("info", map[bool]string{true: "Kirjoitus sallittu", false: "Kirjoitus lukittu"}[on])
	}
}

// readNow reads one register and fails unless the pump gives its value.
func (s *Session) readNow(id string) (Value, error) {
	if err := s.Read([]string{id}); err != nil {
		return Value{}, err
	}
	v := s.Values()[id]
	if v.Error != "" {
		return v, errors.New(v.Error)
	}
	if v.Value == nil {
		return v, errors.New("pumppu ei anna sille arvoa")
	}
	return v, nil
}

// hotWaterGap is the smallest accepted difference in °C between the Thermia hot
// water start and stop temperatures. It is our own limit: with a smaller one
// the compressor would keep starting and stopping.
const hotWaterGap = 3

// checkHotWater keeps the Thermia start temperature (H22) below the stop
// temperature (H23), which the separate limits of the two do not ensure.
func (s *Session) checkHotWater(id string, v float64) error {
	other := map[string]string{"H22": "H23", "H23": "H22"}[id]
	if other == "" {
		return nil
	}
	o, err := s.readNow(other)
	if err != nil {
		return fmt.Errorf("käyttöveden toista lämpötilarajaa ei saatu luettua, joten mitään ei kirjoitettu: %w", err)
	}
	const tolerance = 1e-9 // decimal fractions are not exact
	if id == "H22" && *o.Value-v < hotWaterGap-tolerance {
		return fmt.Errorf("käynnistyslämpötilan pitää olla vähintään %d °C pysäytyslämpötilaa (%s) alempi", hotWaterGap, o.Text)
	}
	if id == "H23" && v-*o.Value < hotWaterGap-tolerance {
		return fmt.Errorf("pysäytyslämpötilan pitää olla vähintään %d °C käynnistyslämpötilaa (%s) korkeampi", hotWaterGap, o.Text)
	}
	return nil
}

// Write changes one register and reads it back.
func (s *Session) Write(id string, v float64) (Value, error) {
	s.mu.Lock()
	unlocked := s.unlocked
	s.mu.Unlock()
	if !unlocked {
		return Value{}, errors.New("kirjoitus on lukittu")
	}
	r := s.byID[id]
	if r == nil {
		return Value{}, errors.New("tuntematon rekisteri")
	}
	word, err := r.encode(v)
	if err != nil {
		return Value{}, err
	}
	reset := id == alarmResetID(s.model)
	before := "?"
	if !reset {
		cur, err := s.readNow(id)
		if err != nil {
			return Value{}, fmt.Errorf("nykyistä arvoa ei saatu luettua, joten mitään ei kirjoitettu: %w", err)
		}
		before = cur.Text
		if err := s.checkHotWater(id, v); err != nil {
			return Value{}, err
		}
	}
	fc := s.prof.writeFC
	if r.Kind == "coil" {
		fc = fcWriteCoil
	}
	name := r.Title + " (" + id + ")"
	if err := s.client.write(fc, r.addr, word); err != nil {
		var ex modbusException
		if !errors.As(err, &ex) {
			err = fmt.Errorf("kirjoitusta ei kuitattu, joten lopputulos on epävarma – tarkista arvo pumpusta: %w", err)
		}
		s.addLog("error", name+": "+err.Error())
		return Value{}, err
	}
	if reset {
		s.addLog("write", "Hälytysten kuittaus lähetetty")
		return Value{Text: "lähetetty", Time: time.Now()}, nil
	}
	if err := s.Read([]string{id}); err != nil {
		s.addLog("write", fmt.Sprintf("%s: %s → %s (takaisinluku epäonnistui)", name, before, r.format(v)))
		return Value{}, fmt.Errorf("pumppu kuittasi kirjoituksen, mutta takaisinluku epäonnistui: %w", err)
	}
	got := s.Values()[id]
	s.addLog("write", fmt.Sprintf("%s: %s → %s", name, before, got.Text))
	if got.Value == nil || *got.Value != v {
		return got, fmt.Errorf("pumppu kuittasi kirjoituksen, mutta arvo on nyt %s", got.Text)
	}
	return got, nil
}

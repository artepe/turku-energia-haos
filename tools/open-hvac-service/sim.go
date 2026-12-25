package main

import (
	"encoding/binary"
	"io"
	"math"
	"net"
	"strings"
	"sync"
	"time"
)

// simulator is a Modbus TCP server that imitates a heat pump, so that demo
// mode and the tests exercise the same protocol code as a real unit.
type simulator struct {
	ln    net.Listener
	mu    sync.Mutex
	conns map[net.Conn]bool
	mem   map[string]map[uint16]uint16 // kind -> address -> word
	regs  map[string]map[uint16]*Register
	dyn   map[*Register]float64
	max   uint16
	low   bool
	reset uint16
	alarm []*Register
	start time.Time
}

var simValues = map[string]float64{"outdoor": -6.2, "supply": 38.4, "return": 32.1, "calc": 38, "room": 21.3, "dm": -84,
	"hwtop": 51.2, "hwload": 46.8, "brinein": 1.8, "brineout": -1.4, "exhaust": 21.5, "condout": 39.1, "discharge": 74.5,
	"liquid": 33.6, "suction": 3.2, "evap": -4.8, "superheat": 5.4, "subcool": 4.9, "lowp": 7.1, "highp": 24.3,
	"freq": 56, "starts": 4821, "hours": 23140, "addheat": 0}

func startSimulator(m Model, regs []*Register, p profile) (*simulator, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &simulator{ln: ln, conns: map[net.Conn]bool{}, mem: map[string]map[uint16]uint16{}, regs: map[string]map[uint16]*Register{},
		dyn: map[*Register]float64{}, max: p.maxWords, low: p.lowFirst, start: time.Now()}
	if s.max < 2 {
		s.max = 2
	}
	byID := map[string]*Register{}
	for _, r := range regs {
		byID[r.ID] = r
		if s.mem[r.Kind] == nil {
			s.mem[r.Kind], s.regs[r.Kind] = map[uint16]uint16{}, map[uint16]*Register{}
		}
		s.regs[r.Kind][r.addr] = r
		v := 0.0
		if r.Default != nil {
			v = *r.Default
		}
		s.set(r, v)
	}
	s.reset = byID[alarmResetID(m)].addr
	for _, role := range roles {
		c := role.candidates(m)
		var r *Register
		for _, id := range c {
			if r = byID[id]; r != nil {
				break
			}
		}
		if r == nil {
			continue
		}
		switch role.Key {
		case "prio":
			s.set(r, map[bool]float64{true: 4, false: 30}[m.Series == "Genesis"])
		case "cstate":
			s.set(r, 1)
			if r.Mappings["60"] != "" {
				s.set(r, 60)
			}
		case "alarm":
			s.alarm = append(s.alarm, r)
			s.set(r, map[bool]float64{true: 1, false: 163}[r.size == "bit"])
			if m.Series == "Genesis" {
				b := byID["D29"]
				s.alarm = append(s.alarm, b)
				s.set(b, 1)
			}
		default:
			v := simValues[role.Key]
			if role.Key == "freq" && m.Series == "Genesis" {
				v = 3360
			}
			s.set(r, v)
			if role.Unit == "°C" {
				s.dyn[r] = v
			}
		}
	}
	for id, v := range map[string]float64{"H5": 21, "H16": 17, "H22": 44, "H23": 52, "C8": 1, "C9": 1} {
		if r := byID[id]; r != nil {
			s.set(r, v)
		}
	}
	go s.accept()
	return s, nil
}

func (s *simulator) Addr() string { return s.ln.Addr().String() }

func (s *simulator) Close() {
	s.ln.Close()
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.conns {
		c.Close()
	}
}

func (s *simulator) set(r *Register, v float64) {
	raw := uint32(int32(math.Round(v * r.Scale)))
	if r.words() == 1 {
		s.mem[r.Kind][r.addr] = uint16(raw)
		return
	}
	hi, lo := uint16(raw>>16), uint16(raw)
	if s.low || strings.HasSuffix(r.size, "le") {
		hi, lo = lo, hi
	}
	s.mem[r.Kind][r.addr], s.mem[r.Kind][r.addr+1] = hi, lo
}

func (s *simulator) accept() {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.conns[c] = true
		s.mu.Unlock()
		go s.serve(c)
	}
}

func (s *simulator) serve(c net.Conn) {
	defer func() {
		c.Close()
		s.mu.Lock()
		delete(s.conns, c)
		s.mu.Unlock()
	}()
	for {
		h := make([]byte, 7)
		if _, err := io.ReadFull(c, h); err != nil {
			return
		}
		n := int(binary.BigEndian.Uint16(h[4:]))
		if n < 2 || n > 254 {
			return
		}
		pdu := make([]byte, n-1)
		if _, err := io.ReadFull(c, pdu); err != nil {
			return
		}
		resp := s.handle(pdu)
		binary.BigEndian.PutUint16(h[4:], uint16(len(resp)+1))
		if _, err := c.Write(append(h, resp...)); err != nil {
			return
		}
	}
}

func (s *simulator) handle(p []byte) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	exc := func(code byte) []byte { return []byte{p[0] | 0x80, code} }
	if len(p) < 5 {
		return exc(3)
	}
	addr, arg := binary.BigEndian.Uint16(p[1:]), binary.BigEndian.Uint16(p[3:])
	t := time.Since(s.start).Seconds()
	for r, v := range s.dyn {
		s.set(r, v+0.8*math.Sin(t/45+float64(r.addr)))
	}
	kind := map[byte]string{1: "coil", 2: "dinput", 3: "holding", 4: "input", 5: "coil", 6: "holding", 16: "holding"}[p[0]]
	switch p[0] {
	case fcReadCoils, fcReadDiscrete, fcReadHolding, fcReadInput:
		if arg == 0 || arg > s.max {
			return exc(3)
		}
		bits := p[0] <= fcReadDiscrete
		data := make([]byte, int(arg)*2)
		if bits {
			data = make([]byte, (arg+7)/8)
		}
		for i := range arg {
			w, ok := s.mem[kind][addr+i]
			if !ok {
				return exc(2)
			}
			if bits {
				data[i/8] |= byte(w&1) << (i % 8)
			} else {
				binary.BigEndian.PutUint16(data[2*i:], w)
			}
		}
		return append([]byte{p[0], byte(len(data))}, data...)
	case fcWriteCoil, fcWriteSingle, fcWriteMulti:
		if p[0] == fcWriteMulti {
			if arg != 1 || len(p) != 8 {
				return exc(3)
			}
			arg = binary.BigEndian.Uint16(p[6:])
		}
		if s.regs[kind][addr] == nil {
			return exc(2)
		}
		if p[0] == fcWriteCoil {
			arg >>= 15
		}
		if addr == s.reset {
			for _, r := range s.alarm {
				s.set(r, 0)
			}
		} else {
			s.mem[kind][addr] = arg
		}
		return append([]byte(nil), p[:5]...)
	}
	return exc(1)
}

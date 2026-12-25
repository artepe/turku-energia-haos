package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"go.bug.st/serial"
)

// Modbus function codes used by the tool.
const (
	fcReadCoils    = 0x01
	fcReadDiscrete = 0x02
	fcReadHolding  = 0x03
	fcReadInput    = 0x04
	fcWriteCoil    = 0x05
	fcWriteSingle  = 0x06
	fcWriteMulti   = 0x10
)

// modbusException is a valid reply in which the device rejects the request.
// The connection is still good, unlike after any other error.
type modbusException struct{ fc, code byte }

func (e modbusException) Error() string {
	names := map[byte]string{1: "toimintoa ei tueta", 2: "osoitetta ei ole", 3: "arvo ei kelpaa",
		4: "laitevika", 5: "käsittelyssä", 6: "laite varattu", 10: "yhdyskäytävän reitti puuttuu",
		11: "laite ei vastaa yhdyskäytävälle"}
	n := names[e.code]
	if n == "" {
		n = "tuntematon syy"
	}
	return fmt.Sprintf("pumppu hylkäsi pyynnön: %s (Modbus-koodi %d)", n, e.code)
}

// transport carries one request PDU and returns the matching reply PDU.
type transport interface {
	roundTrip(unit byte, pdu []byte) ([]byte, error)
	Close() error
}

// client serialises requests and reopens the link after a failure.
// Requests are never repeated here: a timed-out write may have taken effect.
type client struct {
	mu     sync.Mutex
	unit   byte
	pace   time.Duration // minimum gap between requests
	last   time.Time
	dial   func() (transport, error)
	tr     transport
	closed bool
}

func (c *client) request(pdu []byte) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, errors.New("yhteys on suljettu")
	}
	if c.tr == nil {
		tr, err := c.dial()
		if err != nil {
			return nil, err
		}
		c.tr = tr
	}
	if d := c.pace - time.Since(c.last); d > 0 {
		time.Sleep(d)
	}
	resp, err := c.tr.roundTrip(c.unit, pdu)
	c.last = time.Now()
	if err == nil {
		switch {
		case len(resp) >= 2 && resp[0] == pdu[0]|0x80:
			return nil, modbusException{pdu[0], resp[1]}
		case len(resp) < 2 || resp[0] != pdu[0]:
			err = errors.New("virheellinen Modbus-vastaus")
		}
	}
	if err != nil {
		c.tr.Close()
		c.tr = nil
		return nil, err
	}
	return resp, nil
}

func (c *client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	if c.tr != nil {
		c.tr.Close()
		c.tr = nil
	}
}

// read returns count values; bits come back as 0 or 1.
func (c *client) read(fc byte, addr, count uint16) ([]uint16, error) {
	pdu := binary.BigEndian.AppendUint16([]byte{fc}, addr)
	pdu = binary.BigEndian.AppendUint16(pdu, count)
	resp, err := c.request(pdu)
	if err != nil {
		return nil, err
	}
	bits := fc == fcReadCoils || fc == fcReadDiscrete
	want := int(count) * 2
	if bits {
		want = (int(count) + 7) / 8
	}
	if int(resp[1]) != want || len(resp) != want+2 {
		return nil, errors.New("Modbus-vastauksen pituus on väärä")
	}
	out := make([]uint16, count)
	for i := range out {
		if bits {
			out[i] = uint16(resp[2+i/8]>>(i%8)) & 1
		} else {
			out[i] = binary.BigEndian.Uint16(resp[2+2*i:])
		}
	}
	return out, nil
}

func (c *client) write(fc byte, addr, value uint16) error {
	pdu := binary.BigEndian.AppendUint16([]byte{fc}, addr)
	switch fc {
	case fcWriteCoil:
		if value != 0 {
			value = 0xFF00
		}
		pdu = binary.BigEndian.AppendUint16(pdu, value)
	case fcWriteSingle:
		pdu = binary.BigEndian.AppendUint16(pdu, value)
	case fcWriteMulti:
		pdu = append(pdu, 0, 1, 2)
		pdu = binary.BigEndian.AppendUint16(pdu, value)
	default:
		return errors.New("tuntematon kirjoitustoiminto")
	}
	resp, err := c.request(pdu)
	if err != nil {
		return err
	}
	// All three replies echo the first five bytes of the request.
	if len(resp) != 5 || string(resp) != string(pdu[:5]) {
		return errors.New("pumpun kuittaus ei vastaa kirjoitusta")
	}
	return nil
}

// ---- Modbus TCP ----

type tcpTransport struct {
	conn    net.Conn
	id      uint16
	timeout time.Duration
}

func dialTCP(address string, timeout time.Duration) (transport, error) {
	conn, err := net.DialTimeout("tcp", address, 5*time.Second)
	if err != nil {
		return nil, fmt.Errorf("yhteys osoitteeseen %s ei onnistu: %w", address, err)
	}
	return &tcpTransport{conn: conn, timeout: timeout}, nil
}

func (t *tcpTransport) Close() error { return t.conn.Close() }

func (t *tcpTransport) roundTrip(unit byte, pdu []byte) ([]byte, error) {
	t.id++
	t.conn.SetDeadline(time.Now().Add(t.timeout))
	frame := binary.BigEndian.AppendUint16(nil, t.id)
	frame = append(frame, 0, 0)
	frame = binary.BigEndian.AppendUint16(frame, uint16(len(pdu)+1))
	frame = append(append(frame, unit), pdu...)
	if _, err := t.conn.Write(frame); err != nil {
		return nil, fmt.Errorf("lähetys epäonnistui: %w", err)
	}
	var h [7]byte
	if _, err := io.ReadFull(t.conn, h[:]); err != nil {
		return nil, fmt.Errorf("pumppu ei vastaa: %w", err)
	}
	n := int(binary.BigEndian.Uint16(h[4:]))
	if binary.BigEndian.Uint16(h[:]) != t.id || h[2] != 0 || h[3] != 0 || h[6] != unit || n < 3 || n > 254 {
		return nil, errors.New("virheellinen Modbus TCP -kehys")
	}
	body := make([]byte, n-1)
	if _, err := io.ReadFull(t.conn, body); err != nil {
		return nil, fmt.Errorf("vastaus jäi kesken: %w", err)
	}
	return body, nil
}

// ---- Modbus RTU ----

// rtuPort is the part of serial.Port the framing needs. As in serial.Port, a
// read that times out returns 0, nil.
type rtuPort interface {
	io.ReadWriteCloser
	ResetInputBuffer() error
	SetReadTimeout(time.Duration) error
}

type rtuTransport struct {
	port    rtuPort
	timeout time.Duration
}

func dialRTU(name string, baud int, parity string, timeout time.Duration) (transport, error) {
	mode := &serial.Mode{BaudRate: baud, DataBits: 8, StopBits: serial.OneStopBit, Parity: serial.NoParity}
	switch parity {
	case "E":
		mode.Parity = serial.EvenParity
	case "O":
		mode.Parity = serial.OddParity
	}
	p, err := serial.Open(name, mode)
	if err != nil {
		return nil, fmt.Errorf("porttia %s ei saa auki: %w", name, err)
	}
	return &rtuTransport{port: p, timeout: timeout}, nil
}

func (t *rtuTransport) Close() error { return t.port.Close() }

func crc16(b []byte) uint16 {
	crc := uint16(0xFFFF)
	for _, x := range b {
		crc ^= uint16(x)
		for range 8 {
			if crc&1 != 0 {
				crc = crc>>1 ^ 0xA001
			} else {
				crc >>= 1
			}
		}
	}
	return crc
}

func (t *rtuTransport) readFull(b []byte, deadline time.Time) error {
	for len(b) > 0 {
		left := time.Until(deadline)
		if left <= 0 {
			return errors.New("pumppu ei vastaa sarjaväylässä (aikakatkaisu)")
		}
		if err := t.port.SetReadTimeout(left); err != nil {
			return err
		}
		n, err := t.port.Read(b)
		if err != nil {
			return fmt.Errorf("sarjaportin luku epäonnistui: %w", err)
		}
		b = b[n:]
	}
	return nil
}

func (t *rtuTransport) roundTrip(unit byte, pdu []byte) ([]byte, error) {
	frame := append([]byte{unit}, pdu...)
	frame = binary.LittleEndian.AppendUint16(frame, crc16(frame))
	if err := t.port.ResetInputBuffer(); err != nil {
		return nil, err
	}
	if _, err := t.port.Write(frame); err != nil {
		return nil, fmt.Errorf("sarjaportin kirjoitus epäonnistui: %w", err)
	}
	deadline := time.Now().Add(t.timeout)
	head := make([]byte, 3)
	if err := t.readFull(head, deadline); err != nil {
		return nil, err
	}
	if head[0] != unit || head[1]&0x7F != pdu[0] {
		return nil, errors.New("odottamaton vastaus sarjaväylässä")
	}
	total := 8 // write acknowledgement
	if head[1]&0x80 != 0 {
		total = 5
	} else if pdu[0] <= fcReadInput {
		total = 5 + int(head[2])
	}
	buf := append(head, make([]byte, total-3)...)
	if err := t.readFull(buf[3:], deadline); err != nil {
		return nil, err
	}
	if crc16(buf[:total-2]) != binary.LittleEndian.Uint16(buf[total-2:]) {
		return nil, errors.New("tarkistussumma ei täsmää – tarkista kaapelointi ja väylän asetukset")
	}
	return buf[1 : total-2], nil
}

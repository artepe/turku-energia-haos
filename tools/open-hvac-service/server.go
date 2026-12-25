package main

import (
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.bug.st/serial"
)

//go:embed web/index.html
var indexHTML []byte

//go:embed THIRD_PARTY.md
var thirdParty []byte

func joinHostPort(h string, p int) string {
	return net.JoinHostPort(strings.TrimSpace(h), strconv.Itoa(p))
}

// server exposes the session to the local window only. Every API call needs
// the random token from the start URL, and the Host header must match, so
// other web pages cannot reach the pump through the browser.
type server struct {
	host, token string
	mux         *http.ServeMux

	connMu sync.Mutex // serialises connect and disconnect
	mu     sync.Mutex
	sess   *Session

	windows   int
	seen      bool
	lastLeave time.Time
}

func newServer(host string) *server {
	s := &server{host: host, token: rand.Text(), mux: http.NewServeMux()}
	s.mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(indexHTML)
	})
	s.mux.HandleFunc("GET /api/info", func(w http.ResponseWriter, r *http.Request) {
		reply(w, map[string]any{"version": version, "models": models, "ports": serialPorts()})
	})
	s.mux.HandleFunc("GET /api/licenses", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write(thirdParty)
		for _, f := range []string{"thermia-LICENSE", "nibe/LICENSE"} {
			b, _ := dataFS.ReadFile("data/" + f)
			fmt.Fprintf(w, "\n\n===== %s =====\n\n%s", f, b)
		}
	})
	s.mux.HandleFunc("POST /api/connect", s.connect)
	s.mux.HandleFunc("POST /api/disconnect", func(w http.ResponseWriter, r *http.Request) {
		s.closeSession()
		reply(w, "ok")
	})
	s.mux.HandleFunc("GET /api/events", s.events)
	s.withSession("GET /api/registers", func(x *Session, r *http.Request) (any, error) { return x.regs, nil })
	s.withSession("GET /api/values", func(x *Session, r *http.Request) (any, error) { return x.Values(), nil })
	s.withSession("GET /api/history", func(x *Session, r *http.Request) (any, error) {
		since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
		return x.History(since), nil
	})
	s.withSession("POST /api/read", func(x *Session, r *http.Request) (any, error) {
		var ids []string
		if err := json.NewDecoder(r.Body).Decode(&ids); err != nil {
			return nil, err
		}
		if len(ids) > 200 {
			return nil, errors.New("liian monta rekisteriä kerralla")
		}
		if err := x.Read(ids); err != nil {
			return nil, err
		}
		return x.Values(), nil
	})
	s.withSession("POST /api/readall", func(x *Session, r *http.Request) (any, error) { return "ok", x.ReadAll() })
	s.withSession("POST /api/unlock", func(x *Session, r *http.Request) (any, error) {
		var on bool
		err := json.NewDecoder(r.Body).Decode(&on)
		if err == nil {
			x.Unlock(on)
		}
		return "ok", err
	})
	s.withSession("POST /api/write", func(x *Session, r *http.Request) (any, error) {
		var q struct {
			ID    string
			Value *float64
		}
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			return nil, err
		}
		if q.Value == nil {
			return nil, errors.New("arvo puuttuu")
		}
		return x.Write(q.ID, *q.Value)
	})
	s.mux.HandleFunc("GET /api/export/{what}", s.export)
	return s
}

func serialPorts() []string {
	p, _ := serial.GetPortsList()
	if p == nil {
		p = []string{}
	}
	return p
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; img-src data:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	if r.Host != s.host {
		http.Error(w, "väärä isäntänimi", http.StatusForbidden)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		t := r.Header.Get("X-Token")
		if t == "" && r.Method == http.MethodGet { // EventSource and downloads cannot set headers
			t = r.URL.Query().Get("t")
		}
		if subtle.ConstantTimeCompare([]byte(t), []byte(s.token)) != 1 {
			http.Error(w, "käyttöoikeus puuttuu", http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	}
	s.mux.ServeHTTP(w, r)
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

func (s *server) session() *Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sess
}

func (s *server) withSession(pattern string, f func(*Session, *http.Request) (any, error)) {
	s.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		x := s.session()
		if x == nil {
			fail(w, errors.New("ei yhteyttä pumppuun"))
			return
		}
		v, err := f(x, r)
		if err != nil {
			fail(w, err)
			return
		}
		reply(w, v)
	})
}

func (s *server) connect(w http.ResponseWriter, r *http.Request) {
	var q ConnectRequest
	if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
		fail(w, err)
		return
	}
	s.connMu.Lock()
	defer s.connMu.Unlock()
	s.dropSession()
	x, err := openSession(q)
	if err != nil {
		fail(w, err)
		return
	}
	s.mu.Lock()
	s.sess = x
	s.mu.Unlock()
	reply(w, "ok")
}

func (s *server) closeSession() {
	s.connMu.Lock()
	defer s.connMu.Unlock()
	s.dropSession()
}

func (s *server) dropSession() {
	s.mu.Lock()
	x := s.sess
	s.sess = nil
	s.mu.Unlock()
	if x != nil {
		x.Close()
	}
}

// events streams the status once a second and tells whether a window is open.
func (s *server) events(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.windows++
	s.seen = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.windows--
		s.lastLeave = time.Now()
		s.mu.Unlock()
	}()
	w.Header().Set("Content-Type", "text/event-stream")
	fl, ok := w.(http.Flusher)
	if !ok {
		return
	}
	for {
		st := Status{Cards: []Card{}, Alarms: []string{}, Log: []LogEntry{}}
		if x := s.session(); x != nil {
			st = x.Status()
		}
		b, _ := json.Marshal(st)
		if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
			return
		}
		fl.Flush()
		select {
		case <-r.Context().Done():
			return
		case <-time.After(time.Second):
		}
	}
}

// waitIdle returns when no window has connected within first, or all have
// been gone for grace (long enough for a page reload).
func (s *server) waitIdle(first, grace time.Duration) {
	start := time.Now()
	for range time.Tick(time.Second) {
		s.mu.Lock()
		idle := !s.seen && time.Since(start) > first || s.seen && s.windows == 0 && time.Since(s.lastLeave) > grace
		s.mu.Unlock()
		if idle {
			return
		}
	}
}

// export writes CSV that opens directly in a Finnish Excel.
func (s *server) export(w http.ResponseWriter, r *http.Request) {
	x := s.session()
	if x == nil {
		fail(w, errors.New("ei yhteyttä pumppuun"))
		return
	}
	what := r.PathValue("what")
	if what != "registers" && what != "history" {
		http.NotFound(w, r)
		return
	}
	prefix := ""
	if x.demo {
		prefix = "SIMULOITU-"
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s%s-%s-%s.csv"`, prefix, x.model.ID, what, time.Now().Format("20060102-1504")))
	w.Write([]byte("\uFEFF"))
	c := csv.NewWriter(w)
	c.Comma, c.UseCRLF = ';', true
	defer c.Flush()
	num := func(v *float64) string {
		if v == nil {
			return ""
		}
		return strings.ReplaceAll(strconv.FormatFloat(*v, 'f', -1, 64), ".", ",")
	}
	const layout = "2006-01-02 15:04:05"
	if what == "registers" {
		c.Write([]string{"Rekisteri", "Nimi", "Arvo", "Yksikkö", "Teksti", "Luettu"})
		vals := x.Values()
		for _, g := range x.regs {
			if v, ok := vals[g.ID]; ok {
				c.Write([]string{g.ID, g.Title, num(v.Value), g.Unit, v.Text, v.Time.Format(layout)})
			}
		}
		return
	}
	head, keys := []string{"Aika"}, []string{}
	for _, k := range x.Status().Cards {
		keys = append(keys, k.Key)
		h := k.Label
		if k.Unit != "" {
			h += " [" + k.Unit + "]"
		}
		head = append(head, h)
	}
	c.Write(head)
	for _, p := range x.History(0) {
		row := []string{time.UnixMilli(p.T).Format(layout)}
		for _, k := range keys {
			row = append(row, num(p.V[k]))
		}
		c.Write(row)
	}
}

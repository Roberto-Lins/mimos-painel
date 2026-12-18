//go:build !ajudante

package main

import (
	"context"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const (
	highWater = 384 << 10 // a janela está atrasada: segura a saída desta aba
	lowWater  = 48 << 10
)

// Uma janela aberta do Mimos.
type client struct {
	app     *app
	conn    *websocket.Conn
	queue   chan []byte // quadros binários e textos, na ordem
	closeFn context.CancelFunc
	mu      sync.Mutex
	behind  map[uint32]int
	visible bool
}

func (c *client) sendOutput(id uint32, data []byte) (slow bool) {
	msg := make([]byte, 5+len(data))
	msg[0] = 1
	binary.LittleEndian.PutUint32(msg[1:], id)
	copy(msg[5:], data)
	c.mu.Lock()
	c.behind[id] += len(data)
	slow = c.behind[id] > highWater
	c.mu.Unlock()
	c.push(msg)
	return slow
}

func (c *client) outstanding(id uint32) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.behind[id]
}

func (c *client) push(msg []byte) {
	select {
	case c.queue <- msg:
	default:
		c.closeFn() // a janela travou; ela reconecta sozinha e recebe tudo de novo
	}
}

func (c *client) sendJSON(v any) {
	c.push(append([]byte{0}, mustJSON(v)...))
}

func (a *app) broadcast(v any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for c := range a.clients {
		c.sendJSON(v)
	}
}

func (a *app) notice(msg string) { a.broadcast(map[string]any{"ev": "notice", "text": msg}) }

func (a *app) tabList() []tab {
	out := make([]tab, 0, len(a.tabs))
	for _, t := range a.tabs {
		out = append(out, tab{ID: t.ID, Title: t.Title, Cwd: t.Cwd, Busy: t.Busy, Exit: t.Exit, Claude: t.Claude})
	}
	return out
}

func (a *app) sendTabs() {
	a.mu.Lock()
	list := a.tabList()
	a.mu.Unlock()
	a.broadcast(map[string]any{"ev": "tabs", "tabs": list})
}

func (a *app) statusMessage() map[string]any {
	m := map[string]any{"ev": "status", "phase": a.phase, "detail": a.detail, "hello": a.hello, "version": version}
	if a.pending != nil {
		m["restart"] = map[string]any{"reason": a.pending.Reason, "byClaude": a.pending.ByClaude, "ms": time.Until(a.pending.At).Milliseconds()}
	}
	return m
}

func (a *app) sendStatus() {
	a.mu.Lock()
	m := a.statusMessage()
	a.mu.Unlock()
	a.broadcast(m)
}

// ---------- servidor local ----------

type server struct {
	app  *app
	host string // 127.0.0.1:porta
}

func (a *app) listen(port int) (net.Listener, error) {
	l, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		l, err = net.Listen("tcp4", "127.0.0.1:0")
	}
	return l, err
}

func (a *app) serve(l net.Listener) error {
	s := &server{app: a, host: l.Addr().String()}
	static, _ := fs.Sub(webFiles, "web")
	mux := http.NewServeMux()
	files := http.FileServerFS(static)
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /ws", s.socket)
	mux.HandleFunc("POST /api/tool", s.tool)
	mux.HandleFunc("POST /api/ping", func(w http.ResponseWriter, r *http.Request) {
		if s.authorized(r) {
			io.WriteString(w, "mimos")
		} else {
			http.Error(w, "", http.StatusForbidden)
		}
	})
	srv := &http.Server{Handler: s.guard(mux), ReadHeaderTimeout: 5 * time.Second}
	return srv.Serve(l)
}

// Só aceita pedidos feitos para o endereço exato do Mimos. Isso barra sites que
// tentem alcançar o app por um nome que aponta para este computador.
func (s *server) guard(next http.Handler) http.Handler {
	csp := "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; font-src 'self'; img-src 'self' data:; manifest-src 'self'; connect-src 'self' ws://" + s.host + "; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != s.host {
			http.Error(w, "endereço recusado", http.StatusForbidden)
			return
		}
		if o := r.Header.Get("Origin"); o != "" && o != "http://"+s.host {
			http.Error(w, "origem recusada", http.StatusForbidden)
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

func (s *server) keyMatches(k string) bool {
	return subtle.ConstantTimeCompare([]byte(k), []byte(s.app.token)) == 1
}

func (s *server) authorized(r *http.Request) bool {
	return s.keyMatches(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
}

func (s *server) tool(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r) {
		http.Error(w, "chave recusada", http.StatusForbidden)
		return
	}
	var c toolCall
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&c); err != nil {
		http.Error(w, "pedido inválido", http.StatusBadRequest)
		return
	}
	c.Session = 0
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(s.app.runTool(c))
}

func (s *server) socket(w http.ResponseWriter, r *http.Request) {
	key := ""
	for _, p := range strings.Split(r.Header.Get("Sec-WebSocket-Protocol"), ",") {
		if k, ok := strings.CutPrefix(strings.TrimSpace(p), "k."); ok {
			key = k
		}
	}
	if r.Header.Get("Origin") == "" || !s.keyMatches(key) {
		http.Error(w, "chave recusada", http.StatusForbidden)
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"mimos"}, CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		return
	}
	conn.SetReadLimit(4 << 20)
	ctx, cancel := context.WithCancel(context.Background())
	c := &client{app: s.app, conn: conn, queue: make(chan []byte, 4096), closeFn: cancel, behind: map[uint32]int{}, visible: true}
	s.app.join(c)
	go c.writeLoop(ctx)
	c.readLoop(ctx)
	cancel()
	conn.CloseNow()
	s.app.leave(c)
}

func (a *app) join(c *client) {
	a.mu.Lock()
	defer a.mu.Unlock()
	c.sendJSON(a.statusMessage())
	c.sendJSON(map[string]any{"ev": "tabs", "tabs": a.tabList(), "fresh": true})
	for _, t := range a.tabs {
		if len(t.history) > 0 {
			c.sendOutput(t.ID, t.history)
		}
	}
	for _, p := range a.cards {
		c.sendJSON(map[string]any{"ev": "progress", "card": p})
	}
	ids := make([]uint64, 0)
	for id := range a.askList {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		c.sendJSON(map[string]any{"ev": "approval", "ask": a.askList[id]})
	}
	a.clients[c] = true
}

func (a *app) leave(c *client) {
	a.mu.Lock()
	delete(a.clients, c)
	ids := []uint32{}
	for _, t := range a.tabs {
		ids = append(ids, t.ID)
	}
	a.mu.Unlock()
	for _, id := range ids {
		a.releaseIfDrained(id)
	}
}

func (c *client) writeLoop(ctx context.Context) {
	defer c.closeFn()
	for {
		select {
		case <-ctx.Done():
			return
		case m := <-c.queue:
			kind := websocket.MessageText
			if m[0] == 1 {
				kind = websocket.MessageBinary
			}
			w, cancel := context.WithTimeout(ctx, 20*time.Second)
			err := c.conn.Write(w, kind, m[1:])
			cancel()
			if err != nil {
				return
			}
		}
	}
}

func (c *client) readLoop(ctx context.Context) {
	for {
		kind, b, err := c.conn.Read(ctx)
		if err != nil {
			return
		}
		if kind == websocket.MessageBinary {
			if len(b) > 4 {
				c.app.input(binary.LittleEndian.Uint32(b), b[4:])
			}
			continue
		}
		var r request
		if json.Unmarshal(b, &r) != nil {
			continue
		}
		switch r.Op {
		case "ack":
			var p struct {
				ID uint32 `json:"id"`
				N  int    `json:"n"`
			}
			json.Unmarshal(r.Args, &p)
			c.mu.Lock()
			c.behind[p.ID] = max(0, c.behind[p.ID]-p.N)
			c.mu.Unlock()
			c.app.releaseIfDrained(p.ID)
		case "visible":
			var v bool
			json.Unmarshal(r.Args, &v)
			c.mu.Lock()
			c.visible = v
			c.mu.Unlock()
		default:
			go func() {
				data, err := c.app.uiCall(r.Op, r.Args)
				res := map[string]any{"id": r.ID, "data": data}
				if err != nil {
					res["error"] = err.Error()
				}
				c.sendJSON(res)
			}()
		}
	}
}

// Uso da máquina: só consulta enquanto alguma janela estiver à vista.
func (a *app) statsLoop() {
	for range time.Tick(2 * time.Second) {
		a.mu.Lock()
		watching := false
		for c := range a.clients {
			c.mu.Lock()
			watching = watching || c.visible
			c.mu.Unlock()
		}
		ok := watching && a.phase == "pronto"
		a.mu.Unlock()
		if !ok {
			continue
		}
		if b, err := a.askFor("stats", nil, 5*time.Second); err == nil {
			a.broadcast(map[string]any{"ev": "stats", "stats": b})
		}
	}
}

var errUnknownOp = errors.New("O Mimos não conhece essa ação.")

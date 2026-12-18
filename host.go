//go:build !ajudante

package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed web
var webFiles embed.FS

//go:embed embutido/ajudante
var agentBinary []byte

const scrollbackLimit = 512 << 10

// Uma aba do Mimos. Ela sobrevive ao reinício do WSL; o processo dentro dela, não.
type tab struct {
	ID      uint32 `json:"id"`
	Title   string `json:"title"`
	Cwd     string `json:"cwd"`
	Busy    bool   `json:"busy"`
	Exit    int    `json:"exit"`
	Claude  bool   `json:"claude"`
	cols    uint16
	rows    uint16
	history []byte
	paused  bool
}

type app struct {
	dir   string // pasta de dados no Windows
	token string

	mu      sync.Mutex
	tabs    []*tab
	nextTab uint32
	clients map[*client]bool
	link    *agentLink
	phase   string // ligando, pronto, parado, desligando, restaurando, sem-ubuntu
	detail  string
	hello   json.RawMessage
	pending *restart
	lastEnd time.Time
	cards   map[string]progressCard
	asks    map[uint64]chan bool
	askList map[uint64]approval
	nextAsk uint64
	quit    chan struct{}

	quitOnce sync.Once
}

type agentLink struct {
	cmd     *exec.Cmd
	out     *frameWriter
	stdin   io.Closer
	mu      sync.Mutex
	waiting map[uint64]chan response
	next    atomic.Uint64
	ready   chan struct{}
	done    chan struct{}
}

func newApp(dir string) (*app, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return &app{
		dir: dir, token: hex.EncodeToString(key), nextTab: 1,
		clients: map[*client]bool{}, phase: "ligando",
		cards: map[string]progressCard{}, asks: map[uint64]chan bool{}, askList: map[uint64]approval{},
		quit: make(chan struct{}),
	}, nil
}

// ---------- ligação com o Ubuntu ----------

func agentName() string {
	sum := sha256.Sum256(agentBinary)
	return "mimos-" + hex.EncodeToString(sum[:6])
}

func (a *app) installAgent(ctx context.Context) error {
	name, size := agentName(), strconv.Itoa(len(agentBinary))
	// Conferir o tamanho evita aceitar para sempre um arquivo que chegou pela metade.
	check := wslCommand(ctx, "sh", "-c", "cd $HOME/.mimos/bin && test -x "+name+" && test $(wc -c < "+name+") -eq "+size+" && ln -sfn "+name+" mimos && echo tem")
	out, err := check.Output()
	if err == nil && strings.Contains(string(out), "tem") {
		return nil
	}
	if errors.Is(err, exec.ErrNotFound) {
		return errors.New("O WSL não está instalado neste Windows.")
	}
	put := wslCommand(ctx, "sh", "-c",
		"mkdir -p $HOME/.mimos/bin && cd $HOME/.mimos/bin && cat > "+name+".tmp && test $(wc -c < "+name+".tmp) -eq "+size+" && chmod 700 "+name+".tmp && mv "+name+".tmp "+name+" && ln -sfn "+name+" mimos")
	put.Stdin = strings.NewReader(string(agentBinary))
	if msg, err := put.CombinedOutput(); err != nil {
		return fmt.Errorf("O Ubuntu não respondeu ao Mimos. Detalhe: %s", cleanWindowsText(msg, err))
	}
	return nil
}

func cleanWindowsText(b []byte, err error) string {
	s := strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(string(b), ""), "\x00", ""))
	if s == "" && err != nil {
		s = err.Error()
	}
	if len(s) > 300 {
		s = strings.ToValidUTF8(s[:300], "") + "..."
	}
	return s
}

func (a *app) connect() error {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := a.installAgent(ctx); err != nil {
		return err
	}
	cmd := wslCommand(context.Background(), "sh", "-c", "exec $HOME/.mimos/bin/"+agentName()+" serve")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	l := &agentLink{cmd: cmd, out: &frameWriter{w: stdin}, stdin: stdin, waiting: map[uint64]chan response{}, ready: make(chan struct{}), done: make(chan struct{})}
	a.mu.Lock()
	a.link = l
	a.mu.Unlock()
	go a.readAgent(l, stdout)
	select {
	case <-l.ready:
		return nil
	case <-l.done:
		return errors.New("O ajudante do Mimos fechou logo ao abrir no Ubuntu.")
	case <-ctx.Done():
		cmd.Process.Kill()
		return errors.New("O Ubuntu demorou demais para responder.")
	}
}

func (a *app) readAgent(l *agentLink, r io.Reader) {
	br := bufio.NewReaderSize(r, 128<<10)
	for {
		f, err := readFrame(br)
		if err != nil {
			break
		}
		switch f.kind {
		case frameData:
			a.onOutput(f.session, f.payload)
		case frameResponse:
			var res response
			if json.Unmarshal(f.payload, &res) == nil {
				l.mu.Lock()
				ch := l.waiting[res.ID]
				delete(l.waiting, res.ID)
				l.mu.Unlock()
				if ch != nil {
					ch <- res
				}
			}
		case frameEvent:
			a.onEvent(l, f.payload)
		case frameToolCall:
			var c toolCall
			if json.Unmarshal(f.payload, &c) == nil {
				go func() {
					res := a.runTool(c)
					res.ID = c.ID
					l.out.writeJSON(frameToolReply, 0, res)
				}()
			}
		}
	}
	l.cmd.Wait()
	close(l.done)
	l.mu.Lock()
	for id, ch := range l.waiting {
		ch <- response{ID: id, Error: "O Ubuntu parou."}
		delete(l.waiting, id)
	}
	l.mu.Unlock()
	a.mu.Lock()
	lost := a.link == l && a.phase == "pronto"
	if a.link == l {
		a.link = nil
	}
	a.mu.Unlock()
	if lost {
		a.setPhase("parado", "O Ubuntu foi desligado por fora do Mimos.")
	}
}

func (a *app) onEvent(l *agentLink, payload []byte) {
	var e struct {
		Ev    string       `json:"ev"`
		ID    uint32       `json:"id"`
		Exit  int          `json:"exit"`
		State sessionState `json:"state"`
	}
	if json.Unmarshal(payload, &e) != nil {
		return
	}
	switch e.Ev {
	case "hello":
		a.mu.Lock()
		a.hello = append(json.RawMessage(nil), payload...)
		a.mu.Unlock()
		close(l.ready)
	case "state":
		a.mu.Lock()
		if t := a.tab(e.State.ID); t != nil {
			t.Cwd, t.Busy, t.Exit, t.Claude = e.State.Cwd, e.State.Busy, e.State.Exit, e.State.Claude
		}
		a.mu.Unlock()
		a.sendTabs()
	case "closed":
		a.mu.Lock()
		keep := a.phase == "desligando" || a.phase == "parado"
		if !keep {
			a.removeTab(e.ID)
		}
		a.mu.Unlock()
		a.sendTabs()
	}
}

func (a *app) ask(op string, args any) (json.RawMessage, error) {
	return a.askFor(op, args, 130*time.Second)
}

func (a *app) askFor(op string, args any, wait time.Duration) (json.RawMessage, error) {
	a.mu.Lock()
	l := a.link
	a.mu.Unlock()
	if l == nil {
		return nil, errors.New("O Ubuntu está desligado agora.")
	}
	id := l.next.Add(1)
	ch := make(chan response, 1)
	l.mu.Lock()
	l.waiting[id] = ch
	l.mu.Unlock()
	if err := l.out.writeJSON(frameRequest, 0, request{ID: id, Op: op, Args: mustJSON(args)}); err != nil {
		return nil, errors.New("O Ubuntu parou de responder.")
	}
	select {
	case r := <-ch:
		if r.Error != "" {
			return nil, errors.New(r.Error)
		}
		return r.Data, nil
	case <-l.done:
		return nil, errors.New("O Ubuntu parou.")
	case <-time.After(wait):
		return nil, errors.New("O Ubuntu demorou demais para responder.")
	}
}

func (a *app) runInUbuntu(argv []string, cwd string, seconds int) (runResult, error) {
	b, err := a.ask("run", map[string]any{"argv": argv, "cwd": cwd, "seconds": seconds})
	if err != nil {
		return runResult{}, err
	}
	var r runResult
	return r, json.Unmarshal(b, &r)
}

// ---------- abas ----------

func (a *app) tab(id uint32) *tab {
	for _, t := range a.tabs {
		if t.ID == id {
			return t
		}
	}
	return nil
}

func (a *app) removeTab(id uint32) {
	for i, t := range a.tabs {
		if t.ID == id {
			a.tabs = append(a.tabs[:i:i], a.tabs[i+1:]...)
			return
		}
	}
}

func (a *app) openTab(title, cwd, command string, cols, rows uint16) (uint32, error) {
	if strings.ContainsAny(command, "\n\r\x00\x1b") {
		return 0, errors.New("O comando precisa caber em uma linha.")
	}
	a.mu.Lock()
	if len(a.tabs) >= 24 {
		a.mu.Unlock()
		return 0, errors.New("Há 24 sessões abertas. Feche alguma antes de abrir outra.")
	}
	t := &tab{ID: a.nextTab, Title: title, Cwd: cwd, Busy: command != "", cols: cols, rows: rows}
	a.nextTab++
	a.tabs = append(a.tabs, t)
	a.mu.Unlock()
	if err := a.startTab(t, command); err != nil {
		a.mu.Lock()
		a.removeTab(t.ID)
		a.mu.Unlock()
		return 0, err
	}
	a.sendTabs()
	return t.ID, nil
}

func (a *app) startTab(t *tab, command string) error {
	a.mu.Lock()
	args := openArgs{ID: t.ID, Cwd: t.Cwd, Command: command, Cols: t.cols, Rows: t.rows}
	a.mu.Unlock()
	_, err := a.askFor("open", args, 20*time.Second)
	return err
}

func (a *app) onOutput(id uint32, data []byte) {
	a.mu.Lock()
	t := a.tab(id)
	if t == nil {
		a.mu.Unlock()
		return
	}
	t.history = append(t.history, data...)
	if len(t.history) > scrollbackLimit*5/4 {
		cut := t.history[len(t.history)-scrollbackLimit:]
		if i := strings.IndexByte(string(cut[:min(len(cut), 8192)]), '\n'); i >= 0 {
			cut = cut[i+1:]
		}
		t.history = append(make([]byte, 0, scrollbackLimit*5/4+32<<10), cut...)
	}
	pause := false
	for c := range a.clients {
		if c.sendOutput(id, data) {
			pause = true
		}
	}
	if pause && !t.paused {
		t.paused = true
		a.signal("pause", id)
	}
	a.mu.Unlock()
}

// Segura ou solta a saída de uma aba. Quem chama já segura a.mu: assim "pause" e
// "resume" chegam ao ajudante na mesma ordem em que foram decididos.
func (a *app) signal(op string, id uint32) {
	if l := a.link; l != nil {
		l.out.writeJSON(frameRequest, 0, request{ID: l.next.Add(1), Op: op, Args: mustJSON(map[string]any{"id": id})})
	}
}

func (a *app) releaseIfDrained(id uint32) {
	a.mu.Lock()
	t := a.tab(id)
	free := t != nil && t.paused
	for c := range a.clients {
		if c.outstanding(id) > lowWater {
			free = false
		}
	}
	if free {
		t.paused = false
		a.signal("resume", id)
	}
	a.mu.Unlock()
}

func (a *app) input(id uint32, data []byte) {
	a.mu.Lock()
	l, ok := a.link, a.phase == "pronto"
	a.mu.Unlock()
	if l != nil && ok {
		l.out.write(frameData, id, data)
	}
}

// ---------- estado para a janela ----------

func (a *app) setPhase(phase, detail string) {
	a.mu.Lock()
	a.phase, a.detail = phase, detail
	a.mu.Unlock()
	a.sendStatus()
}

func (a *app) start() {
	go func() {
		a.setPhase("ligando", "")
		if err := a.connect(); err != nil {
			a.setPhase("sem-ubuntu", err.Error())
			return
		}
		a.setPhase("pronto", "")
		a.recoverAfterCrash()
	}()
}

func (a *app) logf(format string, v ...any) { log.Printf(format, v...) }

func (a *app) save(name string, v any) { saveJSON(a.dir, name, v) }

func saveJSON(dir, name string, v any) {
	b, _ := json.MarshalIndent(v, "", "  ")
	tmp := filepath.Join(dir, name+".tmp")
	if os.WriteFile(tmp, b, 0o600) == nil {
		os.Rename(tmp, filepath.Join(dir, name))
	}
}

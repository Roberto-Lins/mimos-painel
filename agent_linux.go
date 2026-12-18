package main

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/creack/pty"
)

//go:embed shell.bash
var shellIntegration []byte

type ptySession struct {
	id      uint32
	file    *os.File
	cmd     *exec.Cmd
	mu      sync.Mutex
	state   sessionState
	pending string // comando a digitar quando o prompt aparecer
	gate    sync.Cond
	paused  bool
	closed  bool
	carry   []byte
	keys    chan []byte // o que foi digitado e ainda não entrou no programa
}

type agent struct {
	out      *frameWriter
	home     string
	shell    string
	dataDir  string
	mu       sync.Mutex
	sessions map[uint32]*ptySession
	tools    map[uint64]chan response
	nextTool uint64
	prevCPU  [2]uint64
	cpuAt    time.Time
	cpu      float64
}

func runAgent() error {
	u, err := user.Current()
	if err != nil {
		return err
	}
	a := &agent{
		out:      &frameWriter{w: os.Stdout},
		home:     u.HomeDir,
		shell:    loginShell(u.Username),
		dataDir:  filepath.Join(u.HomeDir, ".mimos"),
		sessions: map[uint32]*ptySession{},
		tools:    map[uint64]chan response{},
	}
	// Se quem abriu o ajudante mandou ignorar Ctrl+C, os terminais herdariam isso.
	// Registrar os sinais aqui devolve o comportamento normal a cada programa aberto.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGINT, syscall.SIGQUIT, syscall.SIGHUP, syscall.SIGTSTP, syscall.SIGTTIN, syscall.SIGTTOU)
	if err := os.MkdirAll(a.dataDir, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(a.dataDir, "shell.bash"), shellIntegration, 0o600); err != nil {
		return err
	}
	if err := a.listenTools(); err != nil {
		return err
	}
	host, _ := os.Hostname()
	a.out.writeJSON(frameEvent, 0, map[string]any{"ev": "hello", "user": u.Username, "home": a.home, "host": host, "distro": distroName()})
	go a.watchSessions()

	in := bufio.NewReaderSize(os.Stdin, 64<<10)
	for {
		f, err := readFrame(in)
		if err != nil {
			a.closeAll()
			return nil
		}
		switch f.kind {
		case frameData:
			if s := a.session(f.session); s != nil {
				s.send(f.payload)
			}
		case frameRequest:
			var r request
			if json.Unmarshal(f.payload, &r) != nil {
				continue
			}
			switch r.Op {
			case "pause", "resume":
				a.handle(r.Op, r.Args) // sem resposta; a ordem importa
			case "resize", "open":
				a.answer(r)
			default:
				go a.answer(r)
			}
		case frameToolReply:
			var r response
			if json.Unmarshal(f.payload, &r) == nil {
				a.mu.Lock()
				ch := a.tools[r.ID]
				delete(a.tools, r.ID)
				a.mu.Unlock()
				if ch != nil {
					ch <- r
				}
			}
		}
	}
}

func (a *agent) answer(r request) {
	data, err := a.handle(r.Op, r.Args)
	res := response{ID: r.ID}
	if err != nil {
		res.Error = err.Error()
	} else if data != nil {
		res.Data = mustJSON(data)
	}
	a.out.writeJSON(frameResponse, 0, res)
}

func (a *agent) handle(op string, raw json.RawMessage) (any, error) {
	var p struct {
		openArgs
		PID    int      `json:"pid"`
		Path   string   `json:"path"`
		Name   string   `json:"name"`
		With   string   `json:"with"`
		Argv   []string `json:"argv"`
		Second int      `json:"seconds"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
	}
	s := a.session(p.ID)
	switch op {
	case "open":
		return nil, a.open(p.openArgs)
	case "resize":
		if s != nil && p.Cols > 0 && p.Rows > 0 {
			return nil, pty.Setsize(s.file, &pty.Winsize{Cols: p.Cols, Rows: p.Rows})
		}
	case "pause", "resume":
		if s != nil {
			s.mu.Lock()
			s.paused = op == "pause"
			s.mu.Unlock()
			s.gate.Broadcast()
		}
	case "kill":
		if s != nil {
			s.hangup()
		}
	case "sessions":
		a.refreshSessions()
		return a.states(), nil
	case "stats":
		return a.stats(), nil
	case "procs":
		return listProcesses(), nil
	case "stop":
		if p.PID <= 1 || p.PID == os.Getpid() {
			return nil, errors.New("Esse processo mantém o Ubuntu ou o Mimos funcionando.")
		}
		return nil, syscall.Kill(p.PID, syscall.SIGTERM)
	case "ls":
		return a.list(p.Path)
	case "mkdir":
		if err := validName(p.Name); err != nil {
			return nil, err
		}
		dir := a.abs(p.Path)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
		return nil, friendly(os.Mkdir(filepath.Join(dir, p.Name), 0o755))
	case "rename":
		if err := validName(p.Name); err != nil {
			return nil, err
		}
		from := a.abs(p.Path)
		to := filepath.Join(filepath.Dir(from), p.Name)
		if _, err := os.Lstat(to); err == nil {
			return nil, errors.New("Já existe algo com esse nome aqui. Escolha outro.")
		}
		return nil, friendly(os.Rename(from, to))
	case "reveal":
		return nil, a.reveal(a.abs(p.Path), p.With)
	case "run":
		if len(p.Argv) == 0 {
			return nil, errors.New("nada para rodar")
		}
		return a.run(p.Argv, a.abs(p.Cwd), p.Second), nil
	default:
		return nil, fmt.Errorf("operação desconhecida: %s", op)
	}
	return nil, nil
}

func validName(n string) error {
	if n == "" || n == "." || n == ".." || strings.ContainsAny(n, "/\x00\n\r") || len(n) > 200 {
		return errors.New("Use um nome sem barras nem quebras de linha.")
	}
	return nil
}

func friendly(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, os.ErrExist):
		return errors.New("Já existe algo com esse nome aqui. Escolha outro.")
	case errors.Is(err, os.ErrNotExist):
		return errors.New("Essa pasta não existe mais. Atualize a lista.")
	case errors.Is(err, os.ErrPermission):
		return errors.New("O Ubuntu não deixa mexer nessa pasta com o teu usuário.")
	}
	return err
}

func (a *agent) abs(p string) string {
	if p == "" || p == "~" {
		return a.home
	}
	if strings.HasPrefix(p, "~/") {
		p = filepath.Join(a.home, p[2:])
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(a.home, p)
	}
	return filepath.Clean(p)
}

// ---------- sessões ----------

func (a *agent) session(id uint32) *ptySession {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sessions[id]
}

func (a *agent) open(o openArgs) error {
	if a.session(o.ID) != nil {
		return errors.New("essa sessão já está aberta")
	}
	cwd := a.abs(o.Cwd)
	if st, err := os.Stat(cwd); err != nil || !st.IsDir() {
		cwd = a.home
	}
	if o.Cols == 0 {
		o.Cols, o.Rows = 120, 32
	}
	isBash := filepath.Base(a.shell) == "bash"
	var cmd *exec.Cmd
	if isBash {
		cmd = exec.Command(a.shell, "--rcfile", filepath.Join(a.dataDir, "shell.bash"), "-i")
	} else {
		cmd = exec.Command(a.shell, "-l")
	}
	cmd.Dir = cwd
	cmd.Env = append(cleanEnv(os.Environ()),
		"TERM=xterm-256color", "COLORTERM=truecolor", "TERM_PROGRAM=Mimos",
		"SHELL="+a.shell, "PWD="+cwd,
		"MIMOS_SESSION="+strconv.Itoa(int(o.ID)))
	if os.Getenv("LANG") == "" {
		cmd.Env = append(cmd.Env, "LANG=C.UTF-8")
	}
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: o.Cols, Rows: o.Rows})
	if err != nil {
		return err
	}
	s := &ptySession{id: o.ID, file: f, cmd: cmd, pending: o.Command, keys: make(chan []byte, 512), state: sessionState{ID: o.ID, Cwd: cwd, Busy: o.Command != ""}}
	s.gate.L = &s.mu
	a.mu.Lock()
	a.sessions[o.ID] = s
	a.mu.Unlock()
	if !isBash && o.Command != "" {
		time.AfterFunc(900*time.Millisecond, func() { s.typePending() })
	}
	go s.typeLoop()
	go a.pump(s)
	return nil
}

// Um programa que não lê o teclado só pode travar a própria aba, nunca as outras.
func (s *ptySession) typeLoop() {
	for b := range s.keys {
		if _, err := s.file.Write(b); err != nil {
			break
		}
	}
	for range s.keys {
	}
}

func (s *ptySession) send(b []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	select {
	case s.keys <- b:
	default:
	}
}

func cleanEnv(env []string) []string {
	out := env[:0:0]
	for _, e := range env {
		k, _, _ := strings.Cut(e, "=")
		switch k {
		case "TERM", "COLORTERM", "TERM_PROGRAM", "TERM_PROGRAM_VERSION", "MIMOS_SESSION", "SHELL", "PWD", "OLDPWD", "SHLVL",
			"CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_SESSION_ID":
			continue
		}
		out = append(out, e)
	}
	return out
}

func (s *ptySession) typePending() {
	s.mu.Lock()
	c := s.pending
	s.pending = ""
	s.mu.Unlock()
	if c != "" {
		s.send([]byte(c + "\r"))
	}
}

func (s *ptySession) hangup() {
	s.mu.Lock()
	s.paused = false
	s.mu.Unlock()
	s.gate.Broadcast()
	pid := s.cmd.Process.Pid
	if pg := foreground(s.file); pg > 0 && pg != pid {
		syscall.Kill(-pg, syscall.SIGHUP)
	}
	syscall.Kill(-pid, syscall.SIGHUP)
	time.AfterFunc(2*time.Second, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.closed {
			syscall.Kill(-pid, syscall.SIGKILL)
		}
	})
}

func (a *agent) closeAll() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, s := range a.sessions {
		syscall.Kill(-s.cmd.Process.Pid, syscall.SIGHUP)
	}
}

// Leva a saída do terminal para o app assim que chega, sem esperar juntar mais.
func (a *agent) pump(s *ptySession) {
	buf := make([]byte, 32<<10)
	for {
		s.mu.Lock()
		for s.paused {
			s.gate.Wait()
		}
		s.mu.Unlock()
		n, err := s.file.Read(buf)
		if n > 0 {
			a.out.write(frameData, s.id, buf[:n])
			a.scanMarkers(s, buf[:n])
		}
		if err != nil {
			break
		}
	}
	werr := s.cmd.Wait()
	code := 0
	var ee *exec.ExitError
	if errors.As(werr, &ee) {
		code = ee.ExitCode()
	}
	s.mu.Lock()
	s.closed = true
	close(s.keys)
	s.mu.Unlock()
	a.mu.Lock()
	delete(a.sessions, s.id)
	a.mu.Unlock()
	s.file.Close()
	a.out.writeJSON(frameEvent, s.id, map[string]any{"ev": "closed", "id": s.id, "exit": code})
}

var markerStart = []byte("\x1b]777;mimos;")

// O shell avisa, por uma sequência invisível, quando começa e termina um comando.
func (a *agent) scanMarkers(s *ptySession, chunk []byte) {
	data := append(s.carry, chunk...)
	s.carry = nil
	for {
		i := bytes.Index(data, markerStart)
		if i < 0 {
			keep := len(markerStart) - 1
			if len(data) > keep {
				data = data[len(data)-keep:]
			}
			s.carry = append([]byte(nil), data...)
			return
		}
		rest := data[i+len(markerStart):]
		end := bytes.IndexByte(rest, 7)
		if end < 0 {
			if len(rest) < 5000 {
				s.carry = append([]byte(nil), data[i:]...)
			}
			return
		}
		a.applyMarker(s, string(rest[:end]))
		data = rest[end+1:]
	}
}

func (a *agent) applyMarker(s *ptySession, m string) {
	parts := strings.SplitN(m, ";", 3)
	s.mu.Lock()
	switch parts[0] {
	case "busy":
		s.state.Busy = true
	case "idle":
		if len(parts) == 3 {
			s.state.Exit, _ = strconv.Atoi(parts[1])
			s.state.Cwd = parts[2]
		}
		s.state.Busy = s.pending != ""
	}
	first := parts[0] == "idle" && s.pending != ""
	st := s.state
	s.mu.Unlock()
	if first {
		// O aviso chega um instante antes de o prompt estar pronto para receber texto.
		time.AfterFunc(60*time.Millisecond, s.typePending)
	}
	a.out.writeJSON(frameEvent, s.id, map[string]any{"ev": "state", "state": st})
}

func (a *agent) states() []sessionState {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []sessionState{}
	for _, s := range a.sessions {
		s.mu.Lock()
		out = append(out, s.state)
		s.mu.Unlock()
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func foreground(f *os.File) int {
	var pg int32
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), syscall.TIOCGPGRP, uintptr(unsafe.Pointer(&pg))); e != 0 {
		return 0
	}
	return int(pg)
}

func isClaude(pid int) bool {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil {
		return false
	}
	for i, arg := range strings.Split(string(b), "\x00") {
		if i > 1 {
			break
		}
		if filepath.Base(arg) == "claude" {
			return true
		}
	}
	return false
}

func (a *agent) refreshSessions() {
	a.mu.Lock()
	list := make([]*ptySession, 0, len(a.sessions))
	for _, s := range a.sessions {
		list = append(list, s)
	}
	a.mu.Unlock()
	for _, s := range list {
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			continue
		}
		pg := foreground(s.file)
		before := s.state
		s.state.Claude = pg > 0 && isClaude(pg)
		if s.state.Claude {
			if d, err := os.Readlink(fmt.Sprintf("/proc/%d/cwd", pg)); err == nil {
				s.state.Cwd = d
			}
		}
		st, changed := s.state, s.state != before
		s.mu.Unlock()
		if changed {
			a.out.writeJSON(frameEvent, s.id, map[string]any{"ev": "state", "state": st})
		}
	}
}

func (a *agent) watchSessions() {
	for range time.Tick(1500 * time.Millisecond) {
		a.refreshSessions()
	}
}

// ---------- pastas ----------

type entry struct {
	Name string `json:"name"`
	Dir  bool   `json:"dir"`
}

func (a *agent) list(path string) (any, error) {
	dir := a.abs(path)
	items, err := os.ReadDir(dir)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return nil, friendly(err)
	}
	out := []entry{}
	for _, it := range items {
		if strings.HasPrefix(it.Name(), ".") {
			continue
		}
		isDir := it.IsDir()
		if it.Type()&os.ModeSymlink != 0 {
			if st, err := os.Stat(filepath.Join(dir, it.Name())); err == nil {
				isDir = st.IsDir()
			}
		}
		out = append(out, entry{it.Name(), isDir})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	more := 0
	if len(out) > 400 {
		more = len(out) - 400
		out = out[:400]
	}
	return map[string]any{"path": dir, "entries": out, "more": more, "missing": missing}, nil
}

func (a *agent) reveal(path, with string) error {
	if with == "vscode" {
		r := a.run([]string{"code", path}, a.home, 20)
		if r.Code != 0 {
			return errors.New("Não consegui abrir o VS Code. Teste o comando \"code .\" em um terminal.")
		}
		return nil
	}
	w := a.run([]string{"wslpath", "-w", path}, a.home, 5)
	if w.Code != 0 {
		return errors.New("Não consegui achar essa pasta pelo Windows.")
	}
	a.run([]string{"explorer.exe", strings.TrimSpace(w.Out)}, a.home, 10) // o Explorer sempre devolve 1
	return nil
}

func (a *agent) run(argv []string, cwd string, seconds int) runResult {
	if seconds <= 0 || seconds > 120 {
		seconds = 15
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(seconds)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = cwd
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "NO_COLOR=1", "GIT_OPTIONAL_LOCKS=0")
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if len(out) > 256<<10 {
		out = out[:256<<10]
	}
	code := 0
	if err != nil {
		code = 1
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else if len(out) == 0 {
			out = []byte(err.Error())
			code = 127
		}
	}
	return runResult{strings.ToValidUTF8(string(out), ""), code}
}

// ---------- ponte com o Claude (MCP) ----------

func toolSocket(home string) string { return filepath.Join(home, ".mimos", "mimos.sock") }

// O conector fala com o ajudante por um soquete que só o próprio usuário consegue abrir.
func (a *agent) listenTools() error {
	path := toolSocket(a.home)
	os.Remove(path)
	old := syscall.Umask(0o177)
	l, err := net.Listen("unix", path)
	syscall.Umask(old)
	if err != nil {
		return err
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go a.serveTool(c)
		}
	}()
	return nil
}

func (a *agent) serveTool(c net.Conn) {
	defer c.Close()
	var call toolCall
	if json.NewDecoder(c).Decode(&call) != nil {
		return
	}
	ch := make(chan response, 1)
	a.mu.Lock()
	a.nextTool++
	call.ID = a.nextTool
	a.tools[call.ID] = ch
	a.mu.Unlock()
	a.out.writeJSON(frameToolCall, call.Session, call)
	select {
	case r := <-ch:
		json.NewEncoder(c).Encode(r)
	case <-time.After(5 * time.Minute):
		json.NewEncoder(c).Encode(response{Error: "O Mimos não respondeu."})
	}
}

func callThroughSocket(call toolCall) (response, error) {
	u, err := user.Current()
	if err != nil {
		return response{}, err
	}
	c, err := net.DialTimeout("unix", toolSocket(u.HomeDir), 2*time.Second)
	if err != nil {
		return response{}, errors.New("O Mimos está fechado. Peça para o usuário abrir o app.")
	}
	defer c.Close()
	if n, err := strconv.Atoi(os.Getenv("MIMOS_SESSION")); err == nil {
		call.Session = uint32(n)
	}
	if err := json.NewEncoder(c).Encode(call); err != nil {
		return response{}, err
	}
	var r response
	if err := json.NewDecoder(c).Decode(&r); err != nil {
		return response{}, errors.New("O Mimos fechou antes de responder.")
	}
	return r, nil
}

// ---------- informações do Ubuntu ----------

func loginShell(name string) string {
	b, _ := os.ReadFile("/etc/passwd")
	for _, l := range strings.Split(string(b), "\n") {
		p := strings.Split(l, ":")
		if len(p) == 7 && p[0] == name {
			if _, err := os.Stat(p[6]); err == nil && !strings.HasSuffix(p[6], "nologin") {
				return p[6]
			}
		}
	}
	return "/bin/bash"
}

func distroName() string {
	b, _ := os.ReadFile("/etc/os-release")
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "PRETTY_NAME="); ok {
			return strings.Trim(v, `"`)
		}
	}
	return "Linux"
}

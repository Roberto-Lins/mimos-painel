//go:build !ajudante

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
)

const projectsDir = "~/projetos"

var (
	aptName    = regexp.MustCompile(`^[a-z0-9][a-z0-9+.\-]{1,100}$`)
	wingetID   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+\-]{1,120}$`)
	searchText = regexp.MustCompile(`^[\p{L}0-9 ._+\-]{2,60}$`)
	dockerID   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.\-]{0,127}$`)
)

func installCommand(source, id string) (string, error) {
	switch {
	case source == "ubuntu" && aptName.MatchString(id):
		return "sudo apt install -y " + id, nil
	case source == "windows" && wingetID.MatchString(id):
		return "cd /mnt/c && cmd.exe /c winget install --exact --id " + id, nil
	}
	return "", errors.New("Esse nome de app não parece válido.")
}

// Pedidos que vêm da janela.
func (a *app) uiCall(op string, raw json.RawMessage) (any, error) {
	var p struct {
		ID      uint32 `json:"id"`
		Title   string `json:"title"`
		Cwd     string `json:"cwd"`
		Command string `json:"command"`
		Cols    uint16 `json:"cols"`
		Rows    uint16 `json:"rows"`
		Text    string `json:"text"`
		Source  string `json:"source"`
		Item    string `json:"item"`
		Reason  string `json:"reason"`
		Message string `json:"message"`
		Ask     uint64 `json:"ask"`
		Allow   bool   `json:"allow"`
		On      bool   `json:"on"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, errors.New("Pedido inválido.")
		}
	}
	switch op {
	case "open":
		return a.openTab(p.Title, p.Cwd, p.Command, p.Cols, p.Rows)
	case "resize":
		a.mu.Lock()
		if t := a.tab(p.ID); t != nil {
			t.cols, t.rows = p.Cols, p.Rows
		}
		a.mu.Unlock()
		return a.ask("resize", map[string]any{"id": p.ID, "cols": p.Cols, "rows": p.Rows})
	case "close":
		a.mu.Lock()
		down := a.link == nil
		if down {
			a.removeTab(p.ID)
		}
		a.mu.Unlock()
		if down {
			a.sendTabs()
			return nil, nil
		}
		return a.ask("kill", map[string]any{"id": p.ID})
	case "title":
		a.mu.Lock()
		if t := a.tab(p.ID); t != nil {
			t.Title = clip(p.Title, 60)
		}
		a.mu.Unlock()
		a.sendTabs()
		return nil, nil
	case "claude":
		return a.askClaude(p.ID, p.Cwd, p.Text, p.Cols, p.Rows)
	case "ls", "mkdir", "rename", "reveal", "procs", "stop":
		return a.ask(op, raw)
	case "restart":
		return nil, a.scheduleRestart(&restart{Reason: clip(p.Reason, 300), Message: clip(p.Message, 3000), Session: p.ID})
	case "restart-cancel":
		a.cancelRestart()
		return nil, nil
	case "restart-now":
		a.hurryRestart()
		return nil, nil
	case "wake":
		return nil, a.wakeUp()
	case "decide":
		a.decide(p.Ask, p.Allow)
		return nil, nil
	case "dismiss":
		a.mu.Lock()
		delete(a.cards, p.Title)
		a.mu.Unlock()
		a.broadcast(map[string]any{"ev": "progress-gone", "title": p.Title})
		return nil, nil
	case "search":
		return a.searchApps(p.Source, strings.TrimSpace(p.Text))
	case "install":
		cmd, err := installCommand(p.Source, p.Item)
		if err != nil {
			return nil, err
		}
		return a.openTab("Instalar "+p.Item, "~", cmd, p.Cols, p.Rows)
	case "handy":
		return a.handyInfo(), nil
	case "handy-install":
		return a.installHandy(p.Cols, p.Rows)
	case "handy-open":
		return nil, startHandy(false)
	case "handy-auto":
		a.save(extensionsFile, extensionPrefs{OpenHandy: p.On})
		if p.On {
			a.openExtensions()
		}
		return nil, nil
	case "git":
		return a.gitInfo(p.Cwd)
	case "docker":
		return a.dockerInfo()
	case "docker-do":
		if !dockerID.MatchString(p.Item) || (p.Command != "start" && p.Command != "stop") {
			return nil, errors.New("Ação do Docker inválida.")
		}
		r, err := a.runInUbuntu([]string{"docker", p.Command, p.Item}, "~", 60)
		if err == nil && r.Code != 0 {
			err = errors.New(strings.TrimSpace(r.Out))
		}
		return nil, err
	case "tools":
		return a.toolVersions()
	case "connect-info":
		return map[string]any{"command": exePath(), "claudeCode": "claude mcp add --scope user mimos -- ~/.mimos/bin/mimos mcp"}, nil
	case "shortcut":
		return nil, createShortcut(a.dir)
	case "quit":
		a.broadcast(map[string]any{"ev": "bye"})
		a.quitOnce.Do(func() { close(a.quit) })
		return nil, nil
	}
	return nil, errUnknownOp
}

func clip(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > n {
		return string(r[:n]) + "..."
	}
	return string(r)
}

// Manda um texto para o Claude da aba atual, ou abre um Claude novo já com ele.
func (a *app) askClaude(id uint32, cwd, text string, cols, rows uint16) (uint32, error) {
	a.refreshTabs()
	a.mu.Lock()
	t := a.tab(id)
	running := t != nil && t.Claude
	a.mu.Unlock()
	text = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || r >= 32 && r != 127 && !(r >= 0x80 && r < 0xa0) {
			return r
		}
		return -1
	}, text))
	if running {
		if text == "" {
			return id, nil
		}
		a.input(id, []byte("\x1b[200~"+text+"\x1b[201~"))
		time.Sleep(180 * time.Millisecond) // o Claude precisa terminar de receber antes do Enter
		a.input(id, []byte("\r"))
		return id, nil
	}
	command := "claude"
	if text != "" {
		command += " " + shellQuote(text)
	}
	if len(command) > 100_000 {
		return 0, errors.New("O texto é grande demais. Salve em um arquivo e peça para o Claude ler.")
	}
	return a.openTab("", cwd, command, cols, rows)
}

type appResult struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
	Command   string `json:"command"`
}

func (a *app) searchApps(source, q string) (any, error) {
	if !searchText.MatchString(q) {
		return nil, errors.New("Digite pelo menos 2 letras, sem símbolos.")
	}
	list := []appResult{}
	if source == "windows" {
		out, err := wingetSearch(q)
		if err != nil {
			return nil, err
		}
		list = parseWinget(out)
	} else {
		r, err := a.runInUbuntu(append([]string{"apt-cache", "search", "--names-only", "--"}, strings.Fields(strings.ToLower(q))...), "~", 20)
		if err != nil {
			return nil, err
		}
		names := []string{}
		for _, l := range strings.Split(r.Out, "\n") {
			id, desc, ok := strings.Cut(l, " - ")
			if ok && aptName.MatchString(id) {
				list = append(list, appResult{ID: id, Name: desc})
			}
		}
		// O nome exato primeiro, depois os mais curtos: quase sempre é o programa principal.
		lq := strings.ToLower(strings.Fields(q)[0])
		sort.SliceStable(list, func(i, j int) bool {
			ei, ej := list[i].ID == lq, list[j].ID == lq
			if ei != ej {
				return ei
			}
			return len(list[i].ID) < len(list[j].ID)
		})
		if len(list) > 30 {
			list = list[:30]
		}
		for _, x := range list {
			names = append(names, x.ID)
		}
		if len(names) > 0 {
			r, err := a.runInUbuntu(append([]string{"dpkg-query", "-W", "-f", "${Package} ${db:Status-Status}\n"}, names...), "~", 10)
			if err == nil {
				for i := range list {
					list[i].Installed = strings.Contains("\n"+r.Out, "\n"+list[i].ID+" installed")
				}
			}
		}
	}
	for i := range list {
		list[i].Command, _ = installCommand(source, list[i].ID)
	}
	return list, nil
}

var gap = regexp.MustCompile(` {2,}`)

// O winget responde em tabela, com títulos no idioma do Windows. O que não muda é
// a linha de traços e o id, sem espaços, na segunda coluna.
func parseWinget(out string) []appResult {
	list := []appResult{}
	body := false
	for _, l := range strings.Split(strings.ReplaceAll(out, "\r", "\n"), "\n") {
		l = strings.TrimRight(l, " ")
		if strings.HasPrefix(l, "-----") {
			body = true
			continue
		}
		if !body || l == "" {
			continue
		}
		f := gap.Split(l, -1)
		id := ""
		name := f[0]
		if len(f) > 1 {
			id, _, _ = strings.Cut(f[1], " ")
		}
		if strings.Contains(id, "…") || !wingetID.MatchString(id) {
			continue
		}
		list = append(list, appResult{ID: id, Name: name})
		if len(list) == 30 {
			break
		}
	}
	return list
}

func (a *app) gitInfo(cwd string) (any, error) {
	type change struct {
		Code string `json:"code"`
		File string `json:"file"`
	}
	info := struct {
		Repo    bool     `json:"repo"`
		Root    string   `json:"root"`
		Branch  string   `json:"branch"`
		Remote  string   `json:"remote"`
		Ahead   int      `json:"ahead"`
		Behind  int      `json:"behind"`
		Changes []change `json:"changes"`
		Login   bool     `json:"login"`
		Error   string   `json:"error"`
	}{Changes: []change{}}
	auth, err := a.runInUbuntu([]string{"gh", "auth", "status", "-h", "github.com"}, "~", 15)
	if err != nil {
		return nil, err
	}
	info.Login = auth.Code == 0
	root, err := a.runInUbuntu([]string{"git", "rev-parse", "--show-toplevel"}, cwd, 10)
	if err != nil {
		return nil, err
	}
	if root.Code != 0 {
		return info, nil
	}
	info.Repo, info.Root = true, strings.TrimSpace(root.Out)
	st, err := a.runInUbuntu([]string{"git", "status", "--porcelain=v1", "-b", "-z"}, cwd, 20)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(st.Out, "\x00")
	for i := 0; i < len(parts); i++ {
		l := parts[i]
		if h, ok := strings.CutPrefix(l, "## "); ok {
			info.Branch, _, _ = strings.Cut(strings.TrimPrefix(h, "No commits yet on "), "...")
			fmt.Sscanf(after(h, "ahead "), "%d", &info.Ahead)
			fmt.Sscanf(after(h, "behind "), "%d", &info.Behind)
		} else if len(l) > 3 {
			info.Changes = append(info.Changes, change{strings.TrimSpace(l[:2]), l[3:]})
			if l[0] == 'R' || l[0] == 'C' {
				i++ // o próximo item é o nome antigo
			}
		}
	}
	if rm, err := a.runInUbuntu([]string{"git", "remote", "get-url", "origin"}, cwd, 5); err == nil && rm.Code == 0 {
		info.Remote = strings.TrimSpace(rm.Out)
		if i := strings.LastIndex(info.Remote, "@"); i >= 0 && strings.HasPrefix(info.Remote, "http") {
			info.Remote = "https://" + info.Remote[i+1:] // nunca mostra uma chave embutida no endereço
		}
	}
	return info, nil
}

func after(s, mark string) string {
	_, r, _ := strings.Cut(s, mark)
	return r
}

func (a *app) dockerInfo() (any, error) {
	r, err := a.runInUbuntu([]string{"docker", "ps", "-a", "--format", "{{json .}}"}, "~", 15)
	if err != nil {
		return nil, err
	}
	if r.Code == 127 {
		return nil, errors.New("O Docker não está instalado no Ubuntu.")
	}
	if r.Code != 0 {
		return nil, errors.New("O Docker não respondeu. Ele pode estar desligado.")
	}
	type box struct{ Names, Image, Status, State, Ports string }
	list := []box{}
	for _, l := range strings.Split(r.Out, "\n") {
		var b box
		if json.Unmarshal([]byte(l), &b) == nil && b.Names != "" {
			list = append(list, b)
		}
	}
	return list, nil
}

func (a *app) toolVersions() (any, error) {
	script := `for c in git gh node python3 docker claude ollama; do
p=$(command -v $c 2>/dev/null) && printf '%s|%s\n' "$c" "$($c --version 2>/dev/null | head -1)" || printf '%s|\n' "$c"; done`
	r, err := a.runInUbuntu([]string{"bash", "-lic", script}, "~", 40)
	if err != nil {
		return nil, err
	}
	out := []map[string]string{}
	num := regexp.MustCompile(`\d+(\.\d+)+`)
	for _, l := range strings.Split(r.Out, "\n") {
		n, v, ok := strings.Cut(l, "|")
		if ok && !strings.ContainsAny(n, " :") {
			out = append(out, map[string]string{"name": n, "version": num.FindString(v)})
		}
	}
	mcp, err := a.runInUbuntu([]string{"bash", "-lic", "claude mcp get mimos"}, "~", 30)
	return map[string]any{"tools": out, "connected": err == nil && mcp.Code == 0}, nil
}

func folderName(cwd string) string {
	b := path.Base(cwd)
	if b == "." || b == "/" || b == "~" {
		return "início"
	}
	return b
}

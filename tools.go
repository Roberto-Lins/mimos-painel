//go:build !ajudante

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

type progressCard struct {
	Title   string `json:"title"`
	Step    string `json:"step"`
	Percent *int   `json:"percent"`
	State   string `json:"state"`
}

type approval struct {
	ID      uint64 `json:"id"`
	Title   string `json:"title"`
	Command string `json:"command"`
	Cwd     string `json:"cwd"`
}

// Ferramentas que o Claude usa pelo conector.
func (a *app) runTool(c toolCall) response {
	msg, err := a.tool(c)
	if err != nil {
		return response{Error: err.Error()}
	}
	return response{Data: mustJSON(msg)}
}

func (a *app) tool(c toolCall) (string, error) {
	var p struct {
		Sessao     uint32 `json:"sessao"`
		Linhas     int    `json:"linhas"`
		Pasta      string `json:"pasta"`
		Comando    string `json:"comando"`
		Titulo     string `json:"titulo"`
		Origem     string `json:"origem"`
		ID         string `json:"id"`
		Etapa      string `json:"etapa"`
		Percentual *int   `json:"percentual"`
		Estado     string `json:"estado"`
		Motivo     string `json:"motivo"`
		Continuar  string `json:"continuar"`
	}
	if err := json.Unmarshal(c.Args, &p); err != nil {
		return "", errors.New("Os dados enviados não estão no formato esperado.")
	}
	switch c.Tool {
	case "ver_sistema":
		return a.describeSystem()
	case "ler_sessao":
		return a.readTab(p.Sessao, p.Linhas)
	case "abrir_sessao":
		cmd := strings.TrimSpace(p.Comando)
		if cmd != "" {
			if err := a.requestApproval("O Claude quer rodar um comando", cmd, p.Pasta); err != nil {
				return "", err
			}
		}
		id, err := a.openTab(clip(p.Titulo, 60), p.Pasta, cmd, 0, 0)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Sessão %d aberta. Use ler_sessao para acompanhar.", id), nil
	case "instalar_app":
		cmd, err := installCommand(p.Origem, p.ID)
		if err != nil {
			return "", err
		}
		if err := a.requestApproval("O Claude quer instalar "+p.ID, cmd, "~"); err != nil {
			return "", err
		}
		id, err := a.openTab("Instalar "+p.ID, "~", cmd, 0, 0)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Instalação iniciada na sessão %d. O usuário pode precisar digitar a senha nela. Use ler_sessao para ver o resultado antes de dizer que instalou.", id), nil
	case "mostrar_progresso":
		return a.showProgress(progressCard{clip(p.Titulo, 80), clip(p.Etapa, 200), p.Percentual, p.Estado})
	case "reiniciar_wsl":
		if strings.TrimSpace(p.Continuar) == "" {
			return "", errors.New("Explique em 'continuar' onde você parou, para não perder o fio ao voltar.")
		}
		err := a.scheduleRestart(&restart{Reason: clip(p.Motivo, 300), Message: clip(p.Continuar, 3000), Session: c.Session, ByClaude: true})
		if err != nil {
			return "", err
		}
		return "Reinício marcado para daqui a 8 segundos. O usuário pode cancelar. Encerre sua resposta agora, sem iniciar mais nada: ao voltar, você recebe o texto de 'continuar' nesta conversa.", nil
	}
	return "", errors.New("O Mimos não tem a ferramenta " + c.Tool + ".")
}

func (a *app) requestApproval(title, command, cwd string) error {
	if strings.ContainsAny(command, "\n\r\x00\x1b") {
		return errors.New("O comando precisa caber em uma linha.")
	}
	a.mu.Lock()
	if len(a.clients) == 0 {
		a.mu.Unlock()
		return errors.New("A janela do Mimos está fechada, então ninguém pode permitir. Peça para o usuário abrir.")
	}
	a.nextAsk++
	ask := approval{a.nextAsk, title, command, cwd}
	ch := make(chan bool, 1)
	a.asks[ask.ID], a.askList[ask.ID] = ch, ask
	a.mu.Unlock()
	a.broadcast(map[string]any{"ev": "approval", "ask": ask})
	var err error
	select {
	case ok := <-ch:
		if !ok {
			err = errors.New("O usuário não permitiu. Pergunte o que ele prefere em vez de repetir o pedido.")
		}
	case <-time.After(2 * time.Minute):
		err = errors.New("O usuário não respondeu ao pedido no Mimos em 2 minutos.")
	}
	a.mu.Lock()
	delete(a.asks, ask.ID)
	delete(a.askList, ask.ID)
	a.mu.Unlock()
	a.broadcast(map[string]any{"ev": "approval-gone", "id": ask.ID})
	return err
}

func (a *app) decide(id uint64, allow bool) {
	a.mu.Lock()
	ch := a.asks[id]
	delete(a.asks, id)
	a.mu.Unlock()
	if ch != nil {
		ch <- allow
	}
}

func (a *app) showProgress(c progressCard) (string, error) {
	if c.Title == "" {
		return "", errors.New("Dê um título para a tarefa.")
	}
	if c.State != "pronto" && c.State != "erro" {
		c.State = "andando"
	}
	if c.Percent != nil {
		v := min(100, max(0, *c.Percent))
		c.Percent = &v
	}
	a.mu.Lock()
	if _, ok := a.cards[c.Title]; !ok && len(a.cards) >= 6 {
		a.mu.Unlock()
		return "", errors.New("Já há 6 tarefas na tela. Conclua alguma antes.")
	}
	a.cards[c.Title] = c
	a.mu.Unlock()
	a.broadcast(map[string]any{"ev": "progress", "card": c})
	if c.State == "pronto" {
		time.AfterFunc(15*time.Second, func() {
			a.mu.Lock()
			gone := a.cards[c.Title] == c
			if gone {
				delete(a.cards, c.Title)
			}
			a.mu.Unlock()
			if gone {
				a.broadcast(map[string]any{"ev": "progress-gone", "title": c.Title})
			}
		})
	}
	return "Mostrado no Mimos.", nil
}

func gb(n uint64) string {
	return strings.Replace(fmt.Sprintf("%.1f GB", float64(n)/(1<<30)), ".", ",", 1)
}

func (a *app) describeSystem() (string, error) {
	raw, err := a.ask("stats", nil)
	if err != nil {
		return "", err
	}
	var s struct {
		MemUsed, MemTotal, DiskFree, GpuUsed, GpuTotal uint64
		CPU                                            float64
		Uptime                                         int64
	}
	json.Unmarshal(raw, &s)
	a.refreshTabs()
	var b strings.Builder
	fmt.Fprintf(&b, "Memória do WSL: %s de %s em uso\nProcessador: %.0f%%\nDisco livre: %s\n", gb(s.MemUsed), gb(s.MemTotal), s.CPU, gb(s.DiskFree))
	if s.GpuTotal > 0 {
		fmt.Fprintf(&b, "Placa de vídeo: %s de %s em uso\n", gb(s.GpuUsed), gb(s.GpuTotal))
	}
	fmt.Fprintf(&b, "WSL ligado há %s\n\nSessões abertas no Mimos:\n", (time.Duration(s.Uptime) * time.Second).String())
	a.mu.Lock()
	for _, t := range a.tabs {
		what := "parada no prompt"
		if t.Claude {
			what = "Claude Code aberto"
		} else if t.Busy {
			what = "rodando um comando"
		}
		name := t.Title
		if name == "" {
			name = folderName(t.Cwd)
		}
		fmt.Fprintf(&b, "- %d: %s, em %s, %s\n", t.ID, name, t.Cwd, what)
	}
	if len(a.tabs) == 0 {
		b.WriteString("- nenhuma\n")
	}
	a.mu.Unlock()
	if raw, err = a.ask("procs", nil); err == nil {
		var ps []struct {
			PID  int
			Name string
			Mem  uint64
			CPU  float64
		}
		json.Unmarshal(raw, &ps)
		b.WriteString("\nProcessos que mais usam memória:\n")
		for i, p := range ps {
			if i == 12 {
				break
			}
			fmt.Fprintf(&b, "- %s (PID %d): %d MB, %.0f%% de um núcleo\n", p.Name, p.PID, p.Mem>>20, p.CPU)
		}
	}
	return b.String(), nil
}

var escapes = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[PX^_][^\x1b]*\x1b\\|\x1b\[[0-?]*[ -/]*[@-~]|\x1b[ -/]*[0-~]`)

func plainText(b []byte) string {
	s := strings.ToValidUTF8(escapes.ReplaceAllString(string(b), ""), "")
	var out []string
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimRight(l, "\r ")
		if i := strings.LastIndexByte(l, '\r'); i >= 0 {
			l = l[i+1:] // barras de progresso reescrevem a mesma linha
		}
		l = strings.Map(func(r rune) rune {
			if r < 32 && r != '\t' || r == 127 {
				return -1
			}
			return r
		}, l)
		if l == "" && len(out) > 0 && out[len(out)-1] == "" {
			continue
		}
		out = append(out, l)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func (a *app) readTab(id uint32, lines int) (string, error) {
	if lines <= 0 {
		lines = 80
	}
	lines = min(lines, 400)
	a.mu.Lock()
	t := a.tab(id)
	if t == nil {
		a.mu.Unlock()
		return "", errors.New("Essa sessão não existe. Use ver_sistema para ver as abertas.")
	}
	h := append([]byte(nil), t.history[max(0, len(t.history)-128<<10):]...)
	busy, exit := t.Busy, t.Exit
	a.mu.Unlock()
	all := strings.Split(plainText(h), "\n")
	state := fmt.Sprintf("parada, último comando terminou com código %d", exit)
	if busy {
		state = "comando em andamento"
	}
	return fmt.Sprintf("Sessão %d (%s):\n\n%s", id, state, strings.Join(all[max(0, len(all)-lines):], "\n")), nil
}

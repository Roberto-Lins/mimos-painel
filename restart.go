//go:build !ajudante

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var restartDelay = 8 * time.Second

// Pedido de reinício do WSL, feito pelo botão ou pelo Claude.
type restart struct {
	Reason   string    `json:"reason"`
	Message  string    `json:"message"`
	Session  uint32    `json:"session"`  // aba que deve receber a mensagem
	ByClaude bool      `json:"byClaude"` // pedido feito pelo conector
	At       time.Time `json:"at"`
	Updated  string    `json:"updated,omitempty"` // versão nova, quando quem reiniciou foi só o Mimos
	timer    *time.Timer
}

type savedTab struct {
	ID     uint32 `json:"id"`
	Title  string `json:"title"`
	Cwd    string `json:"cwd"`
	Claude bool   `json:"claude"`
	Busy   bool   `json:"busy"`
}

type savedRestart struct {
	Restart restart    `json:"restart"`
	Tabs    []savedTab `json:"tabs"`
}

const restartFile = "reinicio.json"

func (a *app) scheduleRestart(r *restart) error {
	a.mu.Lock()
	switch {
	case a.pending != nil:
		a.mu.Unlock()
		return errors.New("Já existe um reinício marcado.")
	case a.phase != "pronto":
		a.mu.Unlock()
		return errors.New("O Ubuntu não está ligado agora, então não dá para reiniciar.")
	case r.ByClaude && time.Since(a.lastEnd) < time.Minute:
		a.mu.Unlock()
		return errors.New("O WSL acabou de reiniciar. Confira se o problema persiste antes de pedir outro reinício.")
	}
	r.At = time.Now().Add(restartDelay)
	a.pending = r
	r.timer = time.AfterFunc(restartDelay, func() { a.doRestart(r) })
	a.mu.Unlock()
	a.sendStatus()
	return nil
}

func (a *app) cancelRestart() {
	a.mu.Lock()
	r := a.pending
	if r == nil || !r.timer.Stop() {
		a.mu.Unlock()
		return
	}
	a.pending = nil
	a.mu.Unlock()
	a.sendStatus()
	if r.ByClaude && r.Session != 0 {
		a.notice("O reinício foi cancelado. Avise o Claude se ele estiver esperando.")
	}
}

func (a *app) hurryRestart() {
	a.mu.Lock()
	r := a.pending
	ok := r != nil && r.timer.Stop()
	a.mu.Unlock()
	if ok {
		go a.doRestart(r)
	}
}

func (a *app) doRestart(r *restart) {
	a.refreshTabs()
	a.mu.Lock()
	if a.pending != r {
		a.mu.Unlock()
		return
	}
	saved := savedRestart{Restart: *r}
	for _, t := range a.tabs {
		saved.Tabs = append(saved.Tabs, savedTab{t.ID, t.Title, t.Cwd, t.Claude, t.Busy})
	}
	l := a.link
	a.phase, a.detail, a.pending = "desligando", r.Reason, nil
	a.mu.Unlock()
	a.save(restartFile, saved) // se o Mimos cair no meio, ele retoma daqui
	a.sendStatus()

	if l != nil {
		l.stdin.Close()
		select {
		case <-l.done:
		case <-time.After(3 * time.Second):
			l.cmd.Process.Kill()
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	out, err := wslShutdown(ctx).CombinedOutput()
	cancel()
	if err != nil {
		a.logf("wsl --shutdown: %v %s", err, cleanWindowsText(out, err))
	}
	a.bringBack(saved)
}

func (a *app) bringBack(saved savedRestart) {
	a.setPhase("ligando", "")
	var err error
	for try := 0; try < 4; try++ {
		if err = a.connect(); err == nil {
			break
		}
		time.Sleep(time.Duration(try+1) * time.Second)
	}
	if err != nil {
		a.setPhase("sem-ubuntu", err.Error())
		return
	}
	a.setPhase("restaurando", "")
	a.restoreTabs(saved)
	os.Remove(filepath.Join(a.dir, restartFile))
	a.mu.Lock()
	a.lastEnd = time.Now()
	a.mu.Unlock()
	a.setPhase("pronto", "")
	a.notice("O WSL reiniciou e as sessões voltaram.")
}

func (a *app) restoreTabs(saved savedRestart) {
	target := saved.Restart.Session
	if target == 0 && saved.Restart.Message != "" {
		for _, s := range saved.Tabs {
			if s.Claude {
				target = s.ID
				break
			}
		}
	}
	// Na mesma pasta, "claude --continue" volta à conversa mais recente. Só uma aba
	// pode usá-lo: a que recebe a mensagem tem prioridade; as outras escolhem na lista.
	continued := map[string]uint32{}
	for _, s := range saved.Tabs {
		if s.Claude && (continued[s.Cwd] == 0 || s.ID == target) {
			continued[s.Cwd] = s.ID
		}
	}
	for _, s := range saved.Tabs {
		a.mu.Lock()
		t := a.tab(s.ID)
		if t == nil {
			t = &tab{ID: s.ID, Title: s.Title, Cwd: s.Cwd, cols: 120, rows: 32}
			a.tabs = append(a.tabs, t)
			if s.ID >= a.nextTab {
				a.nextTab = s.ID + 1
			}
		}
		t.paused, t.Busy, t.Claude = false, s.Claude, false
		exit := leaveFullScreen(t.history)
		a.mu.Unlock()
		note := "WSL reiniciado às " + time.Now().Format("15:04")
		if saved.Restart.Updated != "" {
			note = "Mimos atualizado para a versão " + saved.Restart.Updated + " às " + time.Now().Format("15:04")
		}
		if s.Busy && !s.Claude {
			note += ". O comando que estava rodando aqui foi encerrado"
		}
		a.onOutput(s.ID, []byte(exit+"\x1b[?25h\x1b[?1000l\x1b[?1002l\x1b[?1003l\x1b[?1006l\x1b[?2004l\x1b[?1004l\x1b[<u\x1b[>4m\x1b[0m\r\n\r\n\x1b[2m"+note+".\x1b[0m\r\n"))
		command := ""
		if s.Claude {
			command = "claude --continue"
			if continued[s.Cwd] != s.ID {
				command = "claude --resume"
			} else if s.ID == target {
				command += " " + shellQuote(welcomeBack(saved.Restart))
			}
		}
		if err := a.startTab(t, command); err != nil {
			a.logf("restaurar aba %d: %v", s.ID, err)
			a.mu.Lock()
			a.removeTab(s.ID)
			a.mu.Unlock()
		}
	}
	a.sendTabs()
}

// Sai da tela cheia só se o programa estava nela: fora dela, essa sequência
// moveria o cursor para cima do texto que já existe.
func leaveFullScreen(h []byte) string {
	if bytes.LastIndex(h, []byte("\x1b[?1049h")) > bytes.LastIndex(h, []byte("\x1b[?1049l")) {
		return "\x1b[?1049l"
	}
	return ""
}

func welcomeBack(r restart) string {
	if r.Updated != "" {
		return fmt.Sprintf("[Mimos] O Mimos foi atualizado para a versão %s e você voltou às %s. Você parou aqui: %s", r.Updated, time.Now().Format("15:04"), r.Message)
	}
	who := "pelo botão do Mimos"
	if r.ByClaude {
		who = "a seu pedido"
	}
	m := fmt.Sprintf("[Mimos] O WSL foi reiniciado %s e você voltou às %s.", who, time.Now().Format("15:04"))
	if r.Reason != "" {
		m += " Motivo: " + strings.TrimRight(r.Reason, ". ") + "."
	}
	if r.Message != "" {
		m += " Você parou aqui: " + r.Message
	}
	return m + " Confira se o reinício resolveu e continue."
}

// Aspas simples do shell. Quebras de linha e controles viram espaço, porque o
// texto é digitado no terminal.
func shellQuote(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 || (r >= 0x80 && r < 0xa0) {
			return ' '
		}
		return r
	}, s)
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (a *app) refreshTabs() {
	b, err := a.askFor("sessions", nil, 3*time.Second)
	if err != nil {
		return
	}
	var list []sessionState
	json.Unmarshal(b, &list)
	a.mu.Lock()
	for _, s := range list {
		if t := a.tab(s.ID); t != nil {
			t.Cwd, t.Busy, t.Claude = s.Cwd, s.Busy, s.Claude
		}
	}
	a.mu.Unlock()
}

// Liga o Ubuntu de novo depois que ele caiu por fora, com as mesmas abas.
func (a *app) wakeUp() error {
	a.mu.Lock()
	if a.phase != "parado" && a.phase != "sem-ubuntu" {
		a.mu.Unlock()
		return nil
	}
	saved := savedRestart{Restart: restart{Reason: "ele foi desligado por fora do Mimos"}}
	for _, t := range a.tabs {
		saved.Tabs = append(saved.Tabs, savedTab{t.ID, t.Title, t.Cwd, t.Claude, t.Busy})
	}
	a.phase = "ligando"
	a.mu.Unlock()
	go a.bringBack(saved)
	return nil
}

func (a *app) recoverAfterCrash() {
	b, err := os.ReadFile(filepath.Join(a.dir, restartFile))
	if err != nil {
		return
	}
	os.Remove(filepath.Join(a.dir, restartFile))
	var saved savedRestart
	if json.Unmarshal(b, &saved) != nil || time.Since(saved.Restart.At) > 30*time.Minute {
		return
	}
	a.restoreTabs(saved)
	if saved.Restart.Updated != "" {
		a.notice("Mimos atualizado para a versão " + saved.Restart.Updated + ".")
	}
}

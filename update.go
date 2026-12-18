//go:build !ajudante

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/coder/websocket"
)

// Atualização feita pela versão nova, porque um programa aberto não pode se trocar.
// Ela avisa, guarda as abas, fecha a antiga, troca o arquivo e abre. Se a nova não
// funcionar, a antiga volta.

const oldSuffix = ".antigo"

func newer(a, b string) bool {
	var x, y [3]int
	if n, _ := fmt.Sscanf(a, "%d.%d.%d", &x[0], &x[1], &x[2]); n != 3 {
		return false
	}
	if n, _ := fmt.Sscanf(b, "%d.%d.%d", &y[0], &y[1], &y[2]); n != 3 {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}

func swapExe(src, dst string) error {
	if _, err := os.Stat(src); err != nil {
		return err
	}
	os.Remove(dst + oldSuffix)
	if err := os.Rename(dst, dst+oldSuffix); err != nil {
		return err
	}
	err := copyFile(src, dst)
	if err == nil {
		err = os.Chmod(dst, 0o755)
	}
	if err != nil {
		return errors.Join(err, rollbackExe(dst))
	}
	return nil
}

func rollbackExe(dst string) error {
	if _, err := os.Stat(dst + oldSuffix); err != nil {
		return err
	}
	if err := os.Remove(dst); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Rename(dst+oldSuffix, dst)
}

type snapshot struct {
	phase string
	tabs  []tab
}

// Entra no Mimos aberto como uma janela, lê o estado e, se pedido, manda encerrar.
func look(r running, quit bool) (snapshot, error) {
	var s snapshot
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws://"+r.Address+"/ws", &websocket.DialOptions{
		HTTPClient:   &http.Client{Transport: &http.Transport{Proxy: nil}},
		HTTPHeader:   http.Header{"Origin": {"http://" + r.Address}},
		Subprotocols: []string{"mimos", "k." + r.Token},
	})
	if err != nil {
		return s, err
	}
	defer conn.CloseNow()
	conn.SetReadLimit(4 << 20)
	for {
		kind, b, err := conn.Read(ctx)
		if err != nil {
			return s, err
		}
		if kind != websocket.MessageText {
			continue
		}
		var m struct {
			Ev    string `json:"ev"`
			Phase string `json:"phase"`
			Tabs  []tab  `json:"tabs"`
		}
		if json.Unmarshal(b, &m) != nil {
			continue
		}
		if m.Ev == "status" {
			s.phase = m.Phase
		}
		if m.Ev == "tabs" {
			s.tabs = m.Tabs
			break
		}
	}
	if quit {
		if err := conn.Write(ctx, websocket.MessageText, mustJSON(request{Op: "quit"})); err != nil {
			return s, err
		}
		conn.Read(ctx) // espera o pedido chegar antes de desligar
	}
	return s, nil
}

func waitFor(limit time.Duration, ok func() bool) bool {
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
		if ok() {
			return true
		}
	}
	return ok()
}

// O sistema não deixa escrever em um programa que ainda está rodando.
func exeFree(p string) bool {
	f, err := os.OpenFile(p, os.O_WRONLY, 0)
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	f.Close()
	return true
}

func closeRunning(r running, dst string) error {
	if _, err := look(r, true); err != nil {
		return err
	}
	if !waitFor(20*time.Second, func() bool { return exeFree(dst) }) {
		return errors.New("o Mimos aberto não encerrou")
	}
	return nil
}

func runUpdate(dir, dst, message string) error {
	src := exePath()
	r, open := alreadyRunning(dir)
	if dst == "" {
		dst = r.Exe
	}
	if dst == "" {
		return errors.New("Não sei qual Mimos atualizar. Informe o caminho do Mimos.exe em uso.")
	}
	if _, err := os.Stat(dst); err != nil {
		return errors.New("Não encontrei o Mimos em " + dst)
	}
	if sameFile(src, dst) {
		return errors.New("Este já é o Mimos em uso.")
	}
	saved := savedRestart{Restart: restart{Updated: version, Message: clip(message, 3000)}}
	if open {
		s, err := look(r, false)
		if err != nil {
			return errors.New("Não consegui falar com o Mimos aberto: " + err.Error())
		}
		busy := 0
		for _, t := range s.tabs {
			if t.Busy && !t.Claude {
				busy++
			}
		}
		q := fmt.Sprintf("Precisamos fechar o Mimos para atualizar para a versão %s.\n\nAs sessões voltam nas mesmas pastas e cada Claude retoma a conversa dele.", version)
		if busy > 0 {
			q += fmt.Sprintf("\n\nComandos em andamento que serão encerrados: %d.", busy)
		}
		if !askYesNo("Atualizar o Mimos", q+"\n\nAtualizar agora?") {
			return nil
		}
		if s, err = look(r, false); err != nil { // as abas podem ter mudado durante a pergunta
			return err
		}
		for _, t := range s.tabs {
			saved.Tabs = append(saved.Tabs, savedTab{t.ID, t.Title, t.Cwd, t.Claude, t.Busy})
		}
	}
	keep := func() {
		saved.Restart.At = time.Now()
		saveJSON(dir, restartFile, saved)
	}
	if open {
		keep()
		if err := closeRunning(r, dst); err != nil {
			os.Remove(filepath.Join(dir, restartFile))
			return errors.New("Nada foi trocado: " + err.Error())
		}
	}
	if err := swapExe(src, dst); err != nil {
		startDetached(dst)
		return errors.New("Não consegui trocar o programa, e a versão anterior voltou: " + err.Error())
	}
	err := startDetached(dst)
	if err == nil && waitFor(90*time.Second, func() bool {
		now, ok := alreadyRunning(dir)
		if !ok || now.Version != version {
			return false
		}
		s, err := look(now, false)
		return err == nil && s.phase == "pronto"
	}) {
		return nil
	}
	if now, ok := alreadyRunning(dir); ok {
		closeRunning(now, dst)
	}
	if e := rollbackExe(dst); e != nil {
		return fmt.Errorf("A versão nova não abriu e não consegui devolver a anterior. Ela está em %s%s: %w", dst, oldSuffix, e)
	}
	if saved.Restart.Message != "" {
		saved.Restart.Message = "A atualização para a versão " + version + " falhou e a anterior voltou. " + saved.Restart.Message
	}
	saved.Restart.Updated = ""
	if open {
		keep()
	}
	startDetached(dst)
	return errors.New("A versão nova não abriu direito, então devolvi a anterior.")
}

func sameFile(a, b string) bool {
	x, e1 := os.Stat(a)
	y, e2 := os.Stat(b)
	return e1 == nil && e2 == nil && os.SameFile(x, y)
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(to + ".novo")
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, in); err == nil {
		err = out.Close()
	} else {
		out.Close()
	}
	if err != nil {
		return err
	}
	return os.Rename(to+".novo", to)
}

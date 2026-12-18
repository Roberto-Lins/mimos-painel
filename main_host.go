//go:build !ajudante

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

type running struct {
	Address string `json:"address"`
	Token   string `json:"token"`
	Version string `json:"version"`
	Exe     string `json:"exe"`
}

func main() {
	dir := dataDir()
	if len(os.Args) > 1 && os.Args[1] == "mcp" {
		mcpMain(func(c toolCall) (response, error) { return callRunning(dir, c) })
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "atualizar" {
		arg := append(os.Args[2:], "", "")
		update(dir, arg[0], arg[1])
		return
	}
	if r, ok := alreadyRunning(dir); ok {
		if newer(version, r.Version) && !sameFile(exePath(), r.Exe) {
			update(dir, r.Exe, "")
			return
		}
		openWindow(dir, windowURL(r))
		return
	}
	if err := os.MkdirAll(dir, 0o700); err == nil {
		if f, err := os.OpenFile(filepath.Join(dir, "mimos.log"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600); err == nil {
			log.SetOutput(f)
		}
	}
	a, err := newApp(dir)
	if err != nil {
		fatal(err)
	}
	port := 47471
	if p, err := strconv.Atoi(os.Getenv("MIMOS_PORT")); err == nil {
		port = p
	}
	l, err := a.listen(port)
	if err != nil {
		fatal(err)
	}
	r := running{l.Addr().String(), a.token, version, exePath()}
	a.save("aberto.json", r)
	go a.statsLoop()
	a.start()
	go func() {
		if err := a.serve(l); err != nil {
			fatal(err)
		}
	}()
	go a.openExtensions()
	openWindow(dir, windowURL(r))
	<-a.quit
	os.Remove(filepath.Join(dir, "aberto.json"))
	time.Sleep(300 * time.Millisecond)
	a.mu.Lock()
	link := a.link
	a.mu.Unlock()
	if link != nil {
		link.stdin.Close()
		select {
		case <-link.done:
		case <-time.After(2 * time.Second):
		}
	}
}

func update(dir, dst, message string) {
	if err := runUpdate(dir, dst, message); err != nil {
		showError("Atualizar o Mimos", err.Error())
		os.Exit(1)
	}
}

func fatal(err error) {
	log.Print(err)
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

// A chave vai depois do #, parte do endereço que o navegador não envia pela rede.
func windowURL(r running) string { return "http://" + r.Address + "/#k=" + r.Token }

func readRunning(dir string) (running, error) {
	var r running
	b, err := os.ReadFile(filepath.Join(dir, "aberto.json"))
	if err != nil {
		return r, err
	}
	return r, json.Unmarshal(b, &r)
}

func post(r running, path string, body []byte, wait time.Duration) ([]byte, error) {
	req, err := http.NewRequest("POST", "http://"+r.Address+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+r.Token)
	c := &http.Client{Timeout: wait, Transport: &http.Transport{Proxy: nil}}
	res, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err == nil && res.StatusCode != 200 {
		err = errors.New(res.Status)
	}
	return b, err
}

func alreadyRunning(dir string) (running, bool) {
	r, err := readRunning(dir)
	if err != nil {
		return r, false
	}
	b, err := post(r, "/api/ping", nil, 1500*time.Millisecond)
	return r, err == nil && string(b) == "mimos"
}

func callRunning(dir string, c toolCall) (response, error) {
	var out response
	r, err := readRunning(dir)
	if err == nil {
		var b []byte
		if b, err = post(r, "/api/tool", mustJSON(c), 5*time.Minute); err == nil {
			err = json.Unmarshal(b, &out)
		}
	}
	if err != nil {
		return out, errors.New("O Mimos está fechado. Peça para o usuário abrir o app.")
	}
	return out, nil
}

func exePath() string {
	p, err := os.Executable()
	if err != nil {
		return "Mimos.exe"
	}
	return p
}

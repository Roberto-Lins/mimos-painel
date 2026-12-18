//go:build !ajudante

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// Extensões são programas opcionais que o Mimos instala e abre junto. A lista é fechada
// no código de propósito: uma extensão roda comandos na máquina.

const (
	handyID        = "cjpais.Handy"
	handySettings  = "settings_store.json"
	extensionsFile = "extensoes.json"
)

type extensionPrefs struct {
	OpenHandy bool `json:"abrirHandy"`
}

type handyInfo struct {
	Installed bool   `json:"installed"`
	Model     bool   `json:"model"`    // já escolheu um modelo de voz
	Shortcut  string `json:"shortcut"` // vazio quando não dá para saber
	Auto      bool   `json:"auto"`
	Command   string `json:"command"`
}

func (a *app) prefs() extensionPrefs {
	var p extensionPrefs
	if b, err := os.ReadFile(filepath.Join(a.dir, extensionsFile)); err == nil {
		json.Unmarshal(b, &p)
	}
	return p
}

func (a *app) handyInfo() handyInfo {
	i := handyInfo{Installed: handyExe() != "", Auto: a.prefs().OpenHandy}
	i.Shortcut, i.Model = readHandy(handyDataDir())
	i.Command, _ = installCommand("windows", handyID)
	return i
}

// Deixa a colagem pronta para o terminal antes da primeira abertura. O Handy completa o
// que falta com os padrões dele. Se o arquivo já existe, a pessoa já usa o Handy.
func prepareHandy(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file := filepath.Join(dir, handySettings)
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = f.Write(mustJSON(map[string]any{"settings": map[string]any{"paste_method": "shift_insert", "autostart_enabled": false}}))
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		os.Remove(file)
	}
	return err
}

// Só lê. O formato é do Handy e pode mudar: sem entender, devolve vazio.
func readHandy(dir string) (shortcut string, model bool) {
	var s struct {
		Settings struct {
			Model    string `json:"selected_model"`
			Bindings map[string]struct {
				Current string `json:"current_binding"`
			} `json:"bindings"`
		} `json:"settings"`
	}
	b, err := os.ReadFile(filepath.Join(dir, handySettings))
	if err != nil || json.Unmarshal(b, &s) != nil {
		return "", false
	}
	return s.Settings.Bindings["transcribe"].Current, s.Settings.Model != ""
}

func (a *app) installHandy(cols, rows uint16) (uint32, error) {
	cmd, err := installCommand("windows", handyID)
	if err != nil {
		return 0, err
	}
	if err := prepareHandy(handyDataDir()); err != nil {
		return 0, errors.New("Não consegui preparar os ajustes do Handy: " + err.Error())
	}
	id, err := a.openTab("Instalar Handy", "~", cmd, cols, rows)
	if err == nil {
		a.save(extensionsFile, extensionPrefs{OpenHandy: true})
	}
	return id, err
}

// Uma extensão com problema nunca impede o Mimos de abrir.
func (a *app) openExtensions() {
	if !a.prefs().OpenHandy || handyExe() == "" || handyRunning() {
		return
	}
	if err := startHandy(true); err != nil {
		a.logf("abrir o Handy: %v", err)
	}
}

func startHandy(hide bool) error {
	exe := handyExe()
	if exe == "" {
		return errors.New("O Handy não está instalado.")
	}
	args := []string{}
	if hide {
		args = append(args, "--start-hidden")
	}
	return startDetached(exe, args...)
}

//go:build !ajudante

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAspasDoShell(t *testing.T) {
	for _, s := range []string{"simples", "it's", "$(rm -rf /); `x` !! \\", "ação \"dupla\""} {
		out, err := exec.Command("bash", "-c", "printf %s "+shellQuote(s)).Output()
		if err != nil || string(out) != s {
			t.Errorf("%q virou %q (%v)", s, out, err)
		}
	}
	if strings.ContainsAny(shellQuote("a\nb\x1b[0m\u009b"), "\n\x1b\u009b") {
		t.Error("caractere de controle passou")
	}
}

func TestQuadros(t *testing.T) {
	var b bytes.Buffer
	w := &frameWriter{w: &b}
	w.write(frameData, 7, []byte("olá"))
	f, err := readFrame(bufio.NewReader(&b))
	if err != nil || f.kind != frameData || f.session != 7 || string(f.payload) != "olá" {
		t.Fatalf("%+v %v", f, err)
	}
}

func TestInstalacaoRecusaNomePerigoso(t *testing.T) {
	for _, id := range []string{"", "-rf", "a b", "x;y", "x&y", "$(x)", "../x"} {
		for _, src := range []string{"ubuntu", "windows"} {
			if c, err := installCommand(src, id); err == nil {
				t.Errorf("%s aceitou %q: %s", src, id, c)
			}
		}
	}
}

func TestTabelaDoWinget(t *testing.T) {
	r := parseWinget("Nome      ID               Versão  Origem\n------------------------\nFirefox   Mozilla.Firefox  150.0   winget\nGrande    Alguma.Coisa…    1.0     winget\n")
	if len(r) != 1 || r[0].ID != "Mozilla.Firefox" {
		t.Fatalf("%+v", r)
	}
}

func TestTextoSemCores(t *testing.T) {
	got := plainText([]byte("\x1b]0;titulo\x07\x1b[32mok\x1b[0m\r\n10%\r50%\r100%\r\n"))
	if got != "ok\n100%" {
		t.Fatalf("%q", got)
	}
}

func TestPreparaHandySoNaPrimeiraVez(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "com.pais.handy")
	if err := prepareHandy(dir); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, handySettings)
	b, _ := os.ReadFile(file)
	var got map[string]map[string]any
	if json.Unmarshal(b, &got) != nil || len(got["settings"]) != 2 || got["settings"]["paste_method"] != "shift_insert" || got["settings"]["autostart_enabled"] != false {
		t.Fatalf("ajustes iniciais errados: %s", b)
	}
	mine := []byte(`{"settings":{"paste_method":"ctrl_v"}}`)
	os.WriteFile(file, mine, 0o600)
	if err := prepareHandy(dir); err != nil {
		t.Fatal(err)
	}
	if b, _ = os.ReadFile(file); !bytes.Equal(b, mine) {
		t.Fatalf("mudou os ajustes de quem já usa o Handy: %s", b)
	}
}

func TestLeAjustesDoHandy(t *testing.T) {
	for _, c := range []struct {
		text, shortcut string
		model          bool
	}{
		{`{"settings":{"selected_model":"x.gguf","bindings":{"transcribe":{"current_binding":"mousex1"}}}}`, "mousex1", true},
		{`{"settings":{"selected_model":""}}`, "", false},
		{`{"settings":{"selected_model":7}}`, "", false},
		{`quebrado`, "", false},
		{``, "", false},
	} {
		dir := t.TempDir()
		if c.text != "" {
			os.WriteFile(filepath.Join(dir, handySettings), []byte(c.text), 0o600)
		}
		if s, m := readHandy(dir); s != c.shortcut || m != c.model {
			t.Errorf("%q deu %q %v", c.text, s, m)
		}
	}
}

func TestTrocaEVoltaDoPrograma(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "novo"), filepath.Join(dir, "Mimos.exe")
	read := func(p string) string { b, _ := os.ReadFile(p); return string(b) }
	os.WriteFile(src, []byte("2"), 0o700)
	os.WriteFile(dst, []byte("1"), 0o700)
	os.WriteFile(dst+".antigo", []byte("0"), 0o700)
	if err := swapExe(src, dst); err != nil || read(dst) != "2" || read(dst+".antigo") != "1" {
		t.Fatalf("troca: %v %q %q", err, read(dst), read(dst+".antigo"))
	}
	if err := rollbackExe(dst); err != nil || read(dst) != "1" {
		t.Fatalf("volta: %v %q", err, read(dst))
	}
	if err := swapExe(filepath.Join(dir, "nao-existe"), dst); err == nil || read(dst) != "1" {
		t.Fatalf("cópia que falhou deixou o app sem programa: %v %q", err, read(dst))
	}
}

func TestVersaoMaisNova(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"1.1.0", "1.0.0", true}, {"1.10.0", "1.9.0", true}, {"1.0.0", "1.0.0", false}, {"1.0.0", "1.1.0", false}, {"1.1.0", "", false}} {
		if newer(c.a, c.b) != c.want {
			t.Errorf("newer(%s, %s)", c.a, c.b)
		}
	}
}

func TestMensagemDepoisDeAtualizar(t *testing.T) {
	m := welcomeBack(restart{Updated: "1.1.0", Message: "testar a aba"})
	if !strings.Contains(m, "atualizado para a versão 1.1.0") || !strings.Contains(m, "testar a aba") || strings.Contains(m, "WSL") {
		t.Fatal(m)
	}
}

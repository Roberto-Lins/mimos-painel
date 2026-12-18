package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image/jpeg"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const ajuda = `tela ligar [horas]         liga o controle (padrão 12, máximo 168) e mantém o computador acordado
tela desligar | estado
tela ver                   fotografa a tela
tela clicar X Y            opções: -duplo -direito
tela mover X Y | arrastar X1 Y1 X2 Y2
tela rolar X Y N           N positivo desce, negativo sobe
tela digitar               cola o texto da entrada padrão
tela tecla ctrl+l
tela janelas | focar TEXTO
Opções, sempre antes dos números: -r x,y,l,a (foto ampliada de uma região; o clique usa a mesma região), -espera ms, -sem-foto,
-j TEXTO (só age se a janela da frente tiver TEXTO no título)`

type modo struct {
	Ate    time.Time `json:"ate"`
	Sessao string    `json:"sessao"`
	Fim    string    `json:"fim,omitempty"`
}

func pasta() string { return filepath.Join(os.Getenv("LOCALAPPDATA"), "Mimos", "tela") }

func lerModo() modo {
	var m modo
	if b, err := os.ReadFile(filepath.Join(pasta(), "modo.json")); err == nil {
		json.Unmarshal(b, &m)
	}
	return m
}

func (m modo) ligado() bool { return m.Fim == "" && time.Now().Before(m.Ate) }

func (m modo) gravar() error {
	b, _ := json.Marshal(m)
	tmp := filepath.Join(pasta(), "modo.tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(pasta(), "modo.json"))
}

func encerrar(sessao, motivo string) {
	if m := lerModo(); m.Sessao == sessao && m.Fim == "" {
		m.Fim = motivo
		m.gravar()
	}
}

func ligar(horas int) error {
	if horas < 1 || horas > 168 {
		return errors.New("as horas precisam ficar entre 1 e 168")
	}
	fotos := filepath.Join(pasta(), "fotos")
	if err := os.MkdirAll(fotos, 0o700); err != nil {
		return err
	}
	velhas, _ := os.ReadDir(fotos)
	for _, d := range velhas { // as fotos mostram a tela: não ficam guardadas para sempre
		if t, err := time.ParseInLocation("20060102-150405", d.Name(), time.Local); err == nil && time.Since(t) > 7*24*time.Hour {
			os.RemoveAll(filepath.Join(fotos, d.Name()))
		}
	}
	agora := time.Now()
	m := modo{Ate: agora.Add(time.Duration(horas) * time.Hour), Sessao: agora.Format("20060102-150405")}
	if err := os.MkdirAll(filepath.Join(fotos, m.Sessao), 0o700); err != nil {
		return err
	}
	if err := m.gravar(); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	c := exec.Command(exe, "vigia", m.Sessao)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000 | syscall.CREATE_NEW_PROCESS_GROUP}
	if err := c.Start(); err != nil {
		encerrar(m.Sessao, "o vigia não abriu")
		return err
	}
	c.Process.Release()
	fmt.Println("Ligado até", m.Ate.Format("02/01 15:04")+". Para parar na hora: Ctrl+Alt+F12 ou o mouse parado no canto superior esquerdo por 2 segundos.")
	return nil
}

// O vigia mantém a tela acordada e obedece à parada de emergência.
func vigia(sessao string) {
	canto, volta := 0, 0
	for {
		if volta%10 == 0 {
			if m := lerModo(); m.Sessao != sessao || !m.ligado() {
				manterAcordado(false)
				return
			}
			manterAcordado(true)
		}
		volta++
		if x, y, ok := cursor(); ok && x <= 1 && y <= 1 {
			canto++
		} else {
			canto = 0
		}
		if canto >= 10 {
			encerrar(sessao, "parada pelo mouse no canto")
		} else if apertada(0x11) && apertada(0x12) && apertada(0x7B) {
			encerrar(sessao, "parada pelo teclado")
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func registrar(m modo, linha string) {
	f, err := os.OpenFile(filepath.Join(pasta(), "fotos", m.Sessao, "acoes.txt"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err == nil {
		fmt.Fprintln(f, time.Now().Format("15:04:05"), linha)
		f.Close()
	}
}

func fotografar(m modo, a area) error {
	img, err := capturar(a)
	if err != nil {
		return err
	}
	nome := filepath.Join(pasta(), "fotos", m.Sessao, time.Now().Format("20060102-150405.000")+".jpg")
	f, err := os.OpenFile(nome, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	err = jpeg.Encode(f, img, &jpeg.Options{Quality: 85})
	if e := f.Close(); err == nil {
		err = e
	}
	fmt.Println(nome)
	return err
}

func rodar(cmd string, args []string) error {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	regiao := fs.String("r", "", "")
	espera := fs.Int("espera", 900, "")
	semFoto := fs.Bool("sem-foto", false, "")
	duplo := fs.Bool("duplo", false, "")
	direito := fs.Bool("direito", false, "")
	naFrente := fs.String("j", "", "")
	// "rolar X Y -5" tem número negativo depois dos pontos: o flag para no primeiro número.
	if err := fs.Parse(args); err != nil {
		return err
	}
	args = fs.Args()
	nums := func(n int) ([]int, error) {
		if len(args) != n {
			return nil, fmt.Errorf("%s precisa de %d números", cmd, n)
		}
		out := make([]int, n)
		for i, s := range args {
			v, err := strconv.Atoi(s)
			if err != nil {
				return nil, errors.New("número inválido: " + s)
			}
			out[i] = v
		}
		return out, nil
	}

	switch cmd {
	case "ligar":
		h := 12
		if len(args) > 0 {
			n, err := nums(1)
			if err != nil {
				return err
			}
			h = n[0]
		}
		return ligar(h)
	case "desligar":
		encerrar(lerModo().Sessao, "desligado")
		fmt.Println("Desligado.")
		return nil
	case "estado":
		m := lerModo()
		if m.ligado() {
			fmt.Println("Ligado até", m.Ate.Format("02/01 15:04"), "sessão", m.Sessao)
		} else {
			fmt.Println("Desligado.", m.Fim)
		}
		if err := telaAcessivel(); err != nil {
			fmt.Println(err)
		}
		return nil
	case "vigia":
		if len(args) == 1 {
			vigia(args[0])
		}
		return nil
	}

	m := lerModo()
	if !m.ligado() {
		return errors.New("o controle está desligado. " + m.Fim)
	}
	if err := telaAcessivel(); err != nil {
		return err
	}
	tela := telaInteira()
	alvo, err := lerRegiao(*regiao, tela)
	if err != nil {
		return err
	}
	if *naFrente != "" {
		if t := tituloDaFrente(); !strings.Contains(strings.ToLower(t), strings.ToLower(*naFrente)) {
			return errors.New("não agi: a janela da frente é \"" + t + "\"")
		}
	}
	ponto := func(n []int) (int, int, error) { return alvo.paraTela(n[0], n[1]) }

	switch cmd {
	case "ver":
		return fotografar(m, alvo)
	case "janelas":
		for _, j := range janelas() {
			fmt.Println(j.titulo)
		}
		return nil
	case "focar":
		err = focar(strings.Join(args, " "))
	case "mover", "clicar":
		n, e := nums(2)
		if e != nil {
			return e
		}
		x, y, e := ponto(n)
		if e != nil {
			return e
		}
		if err = mover(x, y); err == nil && cmd == "clicar" {
			vezes := 1
			if *duplo {
				vezes = 2
			}
			err = clicar(*direito, vezes)
		}
	case "arrastar":
		n, e := nums(4)
		if e != nil {
			return e
		}
		x1, y1, e := ponto(n[:2])
		if e != nil {
			return e
		}
		x2, y2, e := ponto(n[2:])
		if e != nil {
			return e
		}
		err = arrastar(x1, y1, x2, y2)
	case "rolar":
		n, e := nums(3)
		if e != nil {
			return e
		}
		x, y, e := ponto(n[:2])
		if e != nil {
			return e
		}
		if err = mover(x, y); err == nil {
			err = rolar(n[2])
		}
	case "digitar":
		b, e := io.ReadAll(io.LimitReader(os.Stdin, 64<<10))
		if e != nil {
			return e
		}
		texto := strings.TrimSuffix(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
		args = []string{fmt.Sprint(len([]rune(texto)), " letras")} // o texto não vai para o registro
		err = digitar(texto)
	case "tecla":
		vks, e := lerAtalho(strings.Join(args, ""))
		if e != nil {
			return e
		}
		err = atalho(vks)
	default:
		return errors.New("não conheço " + cmd + "\n" + ajuda)
	}
	if err != nil {
		registrar(m, cmd+" falhou: "+err.Error())
		return err
	}
	registrar(m, cmd+" "+strings.Join(args, " ")+" "+*regiao)
	if *semFoto {
		return nil
	}
	time.Sleep(time.Duration(min(max(*espera, 0), 60000)) * time.Millisecond)
	return fotografar(m, tela)
}

func main() {
	if len(os.Args) < 2 {
		fmt.Println(ajuda)
		return
	}
	pixelsReais()
	if err := rodar(os.Args[1], os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "erro:", err)
		os.Exit(1)
	}
}

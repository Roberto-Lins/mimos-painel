package main

import (
	"errors"
	"image"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	pSendInput    = user32.NewProc("SendInput")
	pSetCursorPos = user32.NewProc("SetCursorPos")
	pGetCursorPos = user32.NewProc("GetCursorPos")
	pGetMetrics   = user32.NewProc("GetSystemMetrics")
	pGetWindowTxt = user32.NewProc("GetWindowTextW")
	pIsVisible    = user32.NewProc("IsWindowVisible")
	pIsIconic     = user32.NewProc("IsIconic")
	pShowWindow   = user32.NewProc("ShowWindow")
	pSetForegr    = user32.NewProc("SetForegroundWindow")
	pGetForegr    = user32.NewProc("GetForegroundWindow")
)

type ponto struct{ X, Y int32 }

// Sem isto, o zoom de 125% do Windows desloca os cliques.
func pixelsReais() {
	user32.NewProc("SetProcessDpiAwarenessContext").Call(^uintptr(3)) // por monitor, versão 2
}

func telaInteira() area {
	w, _, _ := pGetMetrics.Call(0)
	h, _, _ := pGetMetrics.Call(1)
	return area{0, 0, int(w), int(h)}
}

// Com a tela bloqueada, o Windows troca de área de trabalho e nega o acesso a ela.
func telaAcessivel() error {
	h, _, _ := user32.NewProc("OpenInputDesktop").Call(0, 0, 0x0100|0x0001)
	if h == 0 {
		return errors.New("o Windows está bloqueado ou mostrando um aviso de administrador; alguém precisa desbloquear no local")
	}
	user32.NewProc("CloseDesktop").Call(h)
	return nil
}

func cursor() (int, int, bool) {
	var p ponto
	r, _, _ := pGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	return int(p.X), int(p.Y), r != 0
}

func apertada(vk uintptr) bool {
	r, _, _ := user32.NewProc("GetAsyncKeyState").Call(vk)
	return r&0x8000 != 0
}

func manterAcordado(sim bool) {
	runtime.LockOSThread() // o pedido vale para a thread que o fez
	f := uintptr(0x80000000)
	if sim {
		f |= 0x1 | 0x2 // computador e tela
	}
	kernel32.NewProc("SetThreadExecutionState").Call(f)
}

// ---------- foto ----------

type cabecalhoBitmap struct {
	Size          uint32
	Width, Height int32
	Planes, Bits  uint16
	Compression   uint32
	SizeImage     uint32
	XPels, YPels  int32
	Used, Import  uint32
	_             [4]uint32
}

type dadosCursor struct {
	Size, Flags uint32
	Cursor      uintptr
	Pos         ponto
}

type dadosIcone struct {
	Icon        int32
	HotX, HotY  uint32
	Mask, Color uintptr
}

func capturar(a area) (image.Image, error) {
	tela, _, _ := user32.NewProc("GetDC").Call(0)
	if tela == 0 {
		return nil, errors.New("o Windows não deu acesso à tela")
	}
	defer user32.NewProc("ReleaseDC").Call(0, tela)
	dc, _, _ := gdi32.NewProc("CreateCompatibleDC").Call(tela)
	defer gdi32.NewProc("DeleteDC").Call(dc)
	w, h := larguraFoto, a.alturaFoto()
	bi := cabecalhoBitmap{Size: 40, Width: int32(w), Height: int32(-h), Planes: 1, Bits: 32}
	var bits unsafe.Pointer
	bmp, _, _ := gdi32.NewProc("CreateDIBSection").Call(dc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 {
		return nil, errors.New("sem memória para a foto")
	}
	defer gdi32.NewProc("DeleteObject").Call(bmp)
	old, _, _ := gdi32.NewProc("SelectObject").Call(dc, bmp)
	defer gdi32.NewProc("SelectObject").Call(dc, old)
	gdi32.NewProc("SetStretchBltMode").Call(dc, 4) // média dos pixels: texto legível ao reduzir
	gdi32.NewProc("SetBrushOrgEx").Call(dc, 0, 0, 0)
	r, _, _ := gdi32.NewProc("StretchBlt").Call(dc, 0, 0, uintptr(w), uintptr(h), tela, uintptr(a.X), uintptr(a.Y), uintptr(a.W), uintptr(a.H), 0x00CC0020|0x40000000)
	if r == 0 {
		return nil, errors.New("o Windows recusou a foto")
	}
	desenharCursor(dc, a)
	gdi32.NewProc("GdiFlush").Call()
	src := unsafe.Slice((*byte)(bits), w*h*4)
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(src); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = src[i+2], src[i+1], src[i], 255
	}
	return img, nil
}

func desenharCursor(dc uintptr, a area) {
	ci := dadosCursor{}
	ci.Size = uint32(unsafe.Sizeof(ci))
	if r, _, _ := user32.NewProc("GetCursorInfo").Call(uintptr(unsafe.Pointer(&ci))); r == 0 || ci.Flags&1 == 0 {
		return
	}
	var ii dadosIcone
	if r, _, _ := user32.NewProc("GetIconInfo").Call(ci.Cursor, uintptr(unsafe.Pointer(&ii))); r != 0 {
		gdi32.NewProc("DeleteObject").Call(ii.Mask)
		if ii.Color != 0 {
			gdi32.NewProc("DeleteObject").Call(ii.Color)
		}
	}
	x := (int(ci.Pos.X)-a.X)*larguraFoto/a.W - int(ii.HotX)
	y := (int(ci.Pos.Y)-a.Y)*larguraFoto/a.W - int(ii.HotY)
	user32.NewProc("DrawIconEx").Call(dc, uintptr(x), uintptr(y), ci.Cursor, 0, 0, 0, 0, 3)
}

// ---------- mouse e teclado ----------

// INPUT do Windows em 64 bits: 4 bytes de tipo, 4 de alinhamento e 32 de conteúdo.
type entradaMouse struct {
	Tipo, _         uint32
	DX, DY          int32
	Data, Flags, Tm uint32
	Extra           uintptr
}

type entradaTecla struct {
	Tipo, _   uint32
	VK, Scan  uint16
	Flags, Tm uint32
	Extra     uintptr
	_         [8]byte
}

func enviar(p unsafe.Pointer, n int) error {
	if r, _, _ := pSendInput.Call(uintptr(n), uintptr(p), 40); int(r) != n {
		return errors.New("o Windows recusou o comando; a janela da frente pode ser de administrador")
	}
	return nil
}

func mouse(flags, data uint32) error {
	e := entradaMouse{Flags: flags, Data: data}
	return enviar(unsafe.Pointer(&e), 1)
}

func tecla(vk, scan uint16, flags uint32) error {
	e := entradaTecla{Tipo: 1, VK: vk, Scan: scan, Flags: flags}
	return enviar(unsafe.Pointer(&e), 1)
}

// Desliza em vez de saltar: alguns menus só reagem ao movimento.
func mover(x, y int) error {
	x0, y0, _ := cursor()
	for i := 1; i <= 12; i++ {
		pSetCursorPos.Call(uintptr(x0+(x-x0)*i/12), uintptr(y0+(y-y0)*i/12))
		time.Sleep(8 * time.Millisecond)
	}
	if err := mouse(0x0001, 0); err != nil { // movimento zero: avisa a janela que o mouse chegou
		return err
	}
	time.Sleep(60 * time.Millisecond)
	if cx, cy, _ := cursor(); cx != x || cy != y {
		return errors.New("o mouse não parou no ponto pedido; alguém pode estar mexendo nele")
	}
	return nil
}

func clicar(direito bool, vezes int) error {
	baixo, cima := uint32(0x2), uint32(0x4)
	if direito {
		baixo, cima = 0x8, 0x10
	}
	for i := 0; i < vezes; i++ {
		if err := mouse(baixo, 0); err != nil {
			return err
		}
		time.Sleep(40 * time.Millisecond)
		if err := mouse(cima, 0); err != nil {
			return err
		}
		time.Sleep(70 * time.Millisecond)
	}
	return nil
}

func arrastar(x1, y1, x2, y2 int) error {
	if err := mover(x1, y1); err != nil {
		return err
	}
	if err := mouse(0x2, 0); err != nil {
		return err
	}
	time.Sleep(120 * time.Millisecond)
	err := mover(x2, y2)
	if e := mouse(0x4, 0); err == nil { // solta o botão mesmo se o caminho falhou
		err = e
	}
	return err
}

func rolar(n int) error {
	passo, total := -120, n
	if n < 0 {
		passo, total = 120, -n
	}
	for i := 0; i < min(total, 100); i++ {
		if err := mouse(0x0800, uint32(int32(passo))); err != nil {
			return err
		}
		time.Sleep(25 * time.Millisecond)
	}
	return nil
}

func atalho(vks []uint16) error {
	var err error
	n := 0
	for _, vk := range vks {
		f := uint32(0)
		if estendida(vk) {
			f = 1
		}
		if err = tecla(vk, 0, f); err != nil {
			break
		}
		n++
		time.Sleep(25 * time.Millisecond)
	}
	for i := n - 1; i >= 0; i-- { // nunca deixa Ctrl ou Alt presos
		f := uint32(2)
		if estendida(vks[i]) {
			f |= 1
		}
		if e := tecla(vks[i], 0, f); err == nil {
			err = e
		}
	}
	return err
}

// Cola em vez de enviar letra por letra: o Bloco de Notas do Windows 11 embaralha letras rápidas.
func digitar(s string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	antes, tinha := lerCopiado()
	if err := copiar(strings.ReplaceAll(s, "\n", "\r\n")); err != nil {
		return err
	}
	time.Sleep(80 * time.Millisecond)
	err := atalho([]uint16{0x11, 'V'})
	time.Sleep(500 * time.Millisecond) // o programa da frente lê a cópia depois do atalho
	if tinha {
		copiar(antes)
	}
	return err
}

func abrirCopia() error {
	for i := 0; i < 20; i++ {
		if r, _, _ := user32.NewProc("OpenClipboard").Call(0); r != 0 {
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	return errors.New("outro programa está usando a área de transferência")
}

func fecharCopia() { user32.NewProc("CloseClipboard").Call() }

func lerCopiado() (string, bool) {
	if abrirCopia() != nil {
		return "", false
	}
	defer fecharCopia()
	h, _, _ := user32.NewProc("GetClipboardData").Call(13)
	if h == 0 {
		return "", false
	}
	n, _, _ := kernel32.NewProc("GlobalSize").Call(h)
	p, _, _ := kernel32.NewProc("GlobalLock").Call(h)
	if p == 0 || n < 2 {
		return "", false
	}
	defer kernel32.NewProc("GlobalUnlock").Call(h)
	b := make([]uint16, n/2)
	kernel32.NewProc("RtlMoveMemory").Call(uintptr(unsafe.Pointer(&b[0])), p, n/2*2)
	return syscall.UTF16ToString(b), true
}

func copiar(s string) error {
	b, err := syscall.UTF16FromString(s)
	if err != nil {
		return errors.New("o texto tem um caractere inválido")
	}
	if err := abrirCopia(); err != nil {
		return err
	}
	defer fecharCopia()
	user32.NewProc("EmptyClipboard").Call()
	n := uintptr(len(b) * 2)
	h, _, _ := kernel32.NewProc("GlobalAlloc").Call(2, n)
	p, _, _ := kernel32.NewProc("GlobalLock").Call(h)
	if p == 0 {
		return errors.New("sem memória para copiar o texto")
	}
	kernel32.NewProc("RtlMoveMemory").Call(p, uintptr(unsafe.Pointer(&b[0])), n)
	kernel32.NewProc("GlobalUnlock").Call(h)
	if r, _, _ := user32.NewProc("SetClipboardData").Call(13, h); r == 0 {
		kernel32.NewProc("GlobalFree").Call(h)
		return errors.New("o Windows recusou a cópia")
	}
	return nil
}

// ---------- janelas ----------

type janela struct {
	h      uintptr
	titulo string
}

func janelas() []janela {
	var out []janela
	cb := syscall.NewCallback(func(h, _ uintptr) uintptr {
		if v, _, _ := pIsVisible.Call(h); v != 0 {
			var b [512]uint16
			pGetWindowTxt.Call(h, uintptr(unsafe.Pointer(&b[0])), 512)
			if t := syscall.UTF16ToString(b[:]); t != "" && t != "Program Manager" {
				out = append(out, janela{h, t})
			}
		}
		return 1
	})
	user32.NewProc("EnumWindows").Call(cb, 0)
	return out
}

func tituloDaFrente() string {
	h, _, _ := pGetForegr.Call()
	var b [512]uint16
	pGetWindowTxt.Call(h, uintptr(unsafe.Pointer(&b[0])), 512)
	return syscall.UTF16ToString(b[:])
}

func focar(texto string) error {
	if strings.TrimSpace(texto) == "" {
		return errors.New("diga parte do título da janela")
	}
	for _, j := range janelas() {
		if !strings.Contains(strings.ToLower(j.titulo), strings.ToLower(texto)) {
			continue
		}
		if v, _, _ := pIsIconic.Call(j.h); v != 0 {
			pShowWindow.Call(j.h, 9)
		}
		// O Windows só deixa trocar a janela da frente quem acabou de receber uma tecla.
		atalho([]uint16{0xE8}) // tecla sem função: Alt abriria o menu do programa
		pSetForegr.Call(j.h)
		time.Sleep(200 * time.Millisecond)
		if f, _, _ := pGetForegr.Call(); f != j.h {
			return errors.New("o Windows não trouxe a janela para a frente; clique nela")
		}
		return nil
	}
	return errors.New("nenhuma janela com " + texto + " no título")
}

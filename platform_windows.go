//go:build !ajudante

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const noWindow = 0x08000000

func hidden(cmd *exec.Cmd) *exec.Cmd {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: noWindow}
	return cmd
}

func wslPath() string {
	if p := os.Getenv("MIMOS_WSL"); p != "" {
		return p
	}
	if root := os.Getenv("SystemRoot"); root != "" {
		p := filepath.Join(root, "System32", "wsl.exe")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return "wsl.exe"
}

func wslCommand(ctx context.Context, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, wslPath(), append([]string{"--cd", "~", "-e"}, args...)...)
	c.Env = append(os.Environ(), "WSL_UTF8=1")
	return hidden(c)
}

func wslShutdown(ctx context.Context) *exec.Cmd {
	return hidden(exec.CommandContext(ctx, wslPath(), "--shutdown"))
}

func dataDir() string {
	if d := os.Getenv("MIMOS_DATA"); d != "" {
		return d
	}
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base, _ = os.UserCacheDir()
	}
	return filepath.Join(base, "Mimos")
}

// Abre uma janela própria, sem abas nem barra de endereço. Usa o navegador que já
// existe na máquina, e por isso o Mimos não precisa carregar um navegador inteiro.
func openWindow(dir, url string) {
	if os.Getenv("MIMOS_NO_WINDOW") != "" {
		return
	}
	pf, pf86, local := os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("LOCALAPPDATA")
	for _, p := range []string{
		filepath.Join(pf, `BraveSoftware\Brave-Browser\Application\brave.exe`),
		filepath.Join(local, `BraveSoftware\Brave-Browser\Application\brave.exe`),
		filepath.Join(pf86, `Microsoft\Edge\Application\msedge.exe`),
		filepath.Join(pf, `Microsoft\Edge\Application\msedge.exe`),
		filepath.Join(pf, `Google\Chrome\Application\chrome.exe`),
	} {
		if _, err := os.Stat(p); err == nil {
			if exec.Command(p, "--app="+url, "--window-size=1280,800").Start() == nil {
				return
			}
		}
	}
	hidden(exec.Command("rundll32", "url.dll,FileProtocolHandler", url)).Start()
}

func wingetSearch(q string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	out, err := hidden(exec.CommandContext(ctx, "winget", "search", "--query", q, "--source", "winget", "--count", "30", "--disable-interactivity")).Output()
	if errors.Is(err, exec.ErrNotFound) {
		return "", errors.New("O winget não está instalado neste Windows.")
	}
	return string(out), nil // sem resultado, o winget sai com erro e sem tabela
}

// Guarda uma cópia do app em um lugar fixo e cria os atalhos.
func createShortcut(dir string) error {
	target := filepath.Join(dir, "Mimos.exe")
	src := exePath()
	if !sameFile(src, target) {
		if err := copyFile(src, target); err != nil {
			return errors.New("Não consegui copiar o Mimos para a pasta dele: " + err.Error())
		}
	}
	script := `$s = New-Object -ComObject WScript.Shell
foreach ($d in [Environment]::GetFolderPath('Desktop'), [Environment]::GetFolderPath('Programs')) {
  $l = $s.CreateShortcut((Join-Path $d 'Mimos.lnk')); $l.TargetPath = $env:MIMOS_TARGET; $l.WorkingDirectory = Split-Path $env:MIMOS_TARGET; $l.Save()
}`
	c := hidden(exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script))
	c.Env = append(os.Environ(), "MIMOS_TARGET="+target)
	if out, err := c.CombinedOutput(); err != nil {
		return errors.New("Não consegui criar o atalho: " + cleanWindowsText(out, err))
	}
	return nil
}

func startDetached(exe string, args ...string) error {
	c := exec.Command(exe, args...)
	c.Dir = filepath.Dir(exe)
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
	if err := c.Start(); err != nil {
		return err
	}
	return c.Process.Release()
}

var messageBox = syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW")

func box(title, text string, flags uintptr) uintptr {
	t, _ := syscall.UTF16PtrFromString(title)
	m, _ := syscall.UTF16PtrFromString(strings.ReplaceAll(text, "\x00", ""))
	const front = 0x10000 | 0x40000 // traz para a frente das outras janelas
	r, _, _ := messageBox.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), flags|front)
	return r
}

func askYesNo(title, text string) bool { return box(title, text, 0x4|0x20) == 6 }
func showError(title, text string)     { box(title, text, 0x10) }

// ---------- Handy ----------

func handyDataDir() string {
	if d := os.Getenv("MIMOS_HANDY_DATA"); d != "" {
		return d
	}
	return filepath.Join(os.Getenv("APPDATA"), "com.pais.handy")
}

func handyExe() string {
	places := []string{os.Getenv("LOCALAPPDATA"), os.Getenv("ProgramFiles")}
	if d := os.Getenv("MIMOS_HANDY"); d != "" {
		places = []string{d}
	}
	for _, d := range places {
		p := filepath.Join(d, "Handy", "handy.exe")
		if _, err := os.Stat(p); d != "" && err == nil {
			return p
		}
	}
	return ""
}

func handyRunning() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, _ := hidden(exec.CommandContext(ctx, "tasklist", "/FI", "IMAGENAME eq handy.exe", "/FO", "CSV", "/NH")).Output()
	return strings.Contains(strings.ToLower(string(out)), "handy.exe")
}

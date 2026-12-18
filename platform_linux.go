//go:build !ajudante

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// Versão para desenvolver e testar no Linux. MIMOS_WSL aponta para um programa que
// imita o wsl.exe.

func wslCommand(ctx context.Context, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, os.Getenv("MIMOS_WSL"), append([]string{"--cd", "~", "-e"}, args...)...)
}

func wslShutdown(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, os.Getenv("MIMOS_WSL"), "--shutdown")
}

func dataDir() string {
	if d := os.Getenv("MIMOS_DATA"); d != "" {
		return d
	}
	base, _ := os.UserCacheDir()
	return filepath.Join(base, "mimos")
}

func openWindow(_, url string) { os.Stdout.WriteString(url + "\n") }

func wingetSearch(q string) (string, error) {
	if b, err := os.ReadFile(os.Getenv("MIMOS_WINGET_SAMPLE")); err == nil {
		return string(b), nil
	}
	return "", errors.New("O winget só existe no Windows.")
}

func createShortcut(string) error { return errors.New("O atalho só existe no Windows.") }

func startDetached(exe string, args ...string) error {
	c := exec.Command(exe, args...)
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return c.Start()
}

func askYesNo(_, text string) bool {
	os.Stdout.WriteString(text + "\n")
	return os.Getenv("MIMOS_RESPOSTA") == "sim"
}

func showError(title, text string) { os.Stderr.WriteString(title + ": " + text + "\n") }

func handyDataDir() string { return os.Getenv("MIMOS_HANDY_DATA") }

func handyExe() string {
	p := filepath.Join(os.Getenv("MIMOS_HANDY"), "Handy", "handy.exe")
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}

func handyRunning() bool { return false }

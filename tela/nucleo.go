// Tela é o controle remoto do Mimos: fotografa a tela do Windows, move o mouse e digita.
// Cada chamada faz uma coisa e termina, então nada fica na memória quando não há uso.
package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Toda foto tem esta largura. Os cliques usam as coordenadas da foto, não as da tela.
const larguraFoto = 1280

type area struct{ X, Y, W, H int }

func (a area) alturaFoto() int { return (a.H*larguraFoto + a.W/2) / a.W }

// Converte um ponto da foto para o pixel real, mirando no centro do pixel da foto.
func (a area) paraTela(x, y int) (int, int, error) {
	if x < 0 || y < 0 || x >= larguraFoto || y >= a.alturaFoto() {
		return 0, 0, fmt.Errorf("ponto %d,%d fora da foto, que tem %dx%d", x, y, larguraFoto, a.alturaFoto())
	}
	return a.X + (2*x+1)*a.W/(2*larguraFoto), a.Y + (2*y+1)*a.H/(2*a.alturaFoto()), nil
}

// Uma região é dada em coordenadas da foto inteira: x,y,largura,altura.
func lerRegiao(s string, tela area) (area, error) {
	if s == "" {
		return tela, nil
	}
	p := strings.Split(s, ",")
	if len(p) != 4 {
		return area{}, errors.New("região precisa ser x,y,largura,altura")
	}
	var n [4]int
	for i := range p {
		v, err := strconv.Atoi(strings.TrimSpace(p[i]))
		if err != nil {
			return area{}, errors.New("região precisa ter quatro números inteiros")
		}
		n[i] = v
	}
	if n[0] < 0 || n[1] < 0 || n[2] < 20 || n[3] < 20 || n[0]+n[2] > larguraFoto || n[1]+n[3] > tela.alturaFoto() {
		return area{}, errors.New("região fora da foto ou pequena demais")
	}
	return area{tela.X + n[0]*tela.W/larguraFoto, tela.Y + n[1]*tela.W/larguraFoto, n[2] * tela.W / larguraFoto, n[3] * tela.W / larguraFoto}, nil
}

var teclas = map[string]uint16{
	"ctrl": 0x11, "alt": 0x12, "shift": 0x10, "win": 0x5B,
	"enter": 0x0D, "tab": 0x09, "esc": 0x1B, "espaco": 0x20, "backspace": 0x08, "delete": 0x2E, "insert": 0x2D,
	"home": 0x24, "end": 0x23, "pageup": 0x21, "pagedown": 0x22,
	"esquerda": 0x25, "cima": 0x26, "direita": 0x27, "baixo": 0x28,
}

// Teclas que o Windows só distingue do teclado numérico com a marca de "estendida".
func estendida(vk uint16) bool {
	return vk >= 0x21 && vk <= 0x28 || vk == 0x2D || vk == 0x2E || vk == 0x5B
}

func lerAtalho(s string) ([]uint16, error) {
	var out []uint16
	for _, p := range strings.Split(strings.ToLower(s), "+") {
		p = strings.TrimSpace(p)
		vk, ok := teclas[p]
		if !ok && len(p) == 1 && (p[0] >= 'a' && p[0] <= 'z' || p[0] >= '0' && p[0] <= '9') {
			vk, ok = uint16(strings.ToUpper(p)[0]), true
		}
		if n, err := strconv.Atoi(strings.TrimPrefix(p, "f")); !ok && strings.HasPrefix(p, "f") && err == nil && n >= 1 && n <= 12 {
			vk, ok = uint16(0x6F+n), true
		}
		if !ok {
			return nil, errors.New("tecla desconhecida: " + p)
		}
		out = append(out, vk)
	}
	return out, nil
}

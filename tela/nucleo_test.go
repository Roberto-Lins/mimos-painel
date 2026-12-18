package main

import "testing"

func TestParaTela(t *testing.T) {
	tela := area{0, 0, 1920, 1080}
	if tela.alturaFoto() != 720 {
		t.Fatal(tela.alturaFoto())
	}
	for _, c := range [][4]int{{0, 0, 0, 0}, {640, 360, 960, 540}, {1279, 719, 1919, 1079}} {
		x, y, err := tela.paraTela(c[0], c[1])
		if err != nil || x != c[2] || y != c[3] {
			t.Errorf("%v deu %d,%d %v", c, x, y, err)
		}
	}
	if _, _, err := tela.paraTela(1280, 0); err == nil {
		t.Error("aceitou ponto fora da foto")
	}
}

func TestRegiao(t *testing.T) {
	tela := area{0, 0, 1920, 1080}
	r, err := lerRegiao("640,360,320,180", tela)
	if err != nil || r != (area{960, 540, 480, 270}) {
		t.Fatal(r, err)
	}
	if x, y, _ := r.paraTela(640, 360); x != 1200 || y != 675 {
		t.Error(x, y)
	}
	for _, s := range []string{"1,2,3", "a,0,100,100", "1200,0,200,100", "0,0,5,5", "-1,0,100,100"} {
		if _, err := lerRegiao(s, tela); err == nil {
			t.Error("aceitou", s)
		}
	}
}

func TestAtalho(t *testing.T) {
	v, err := lerAtalho("Ctrl+Shift+F5")
	if err != nil || len(v) != 3 || v[0] != 0x11 || v[2] != 0x74 {
		t.Fatal(v, err)
	}
	for _, s := range []string{"", "ctrl+", "f13", "xyz"} {
		if _, err := lerAtalho(s); err == nil {
			t.Error("aceitou", s)
		}
	}
}

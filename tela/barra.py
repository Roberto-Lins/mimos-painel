"""Diz se a foto tem a barra "Claude começou a depurar esse navegador" no topo do Brave.
Ela aparece quando outra sessão usa a extensão e empurra a página 48 px para baixo.
Uso: barra.py foto.jpg   Sai 0 se a barra estiver lá, 1 se não."""
import sys
from PIL import Image

im = Image.open(sys.argv[1]).convert("RGB")
w = im.width / 1280
# quatro pontos do botão azul "Cancelar" (cerca de 65, 78, 205), longe das letras
azul = [im.getpixel((int(x * w), int(y * w))) for x, y in ((728, 91), (780, 91), (754, 80), (754, 101))]
sys.exit(0 if all(r < 120 and g < 130 and b > 170 for r, g, b in azul) else 1)

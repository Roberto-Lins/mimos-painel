# Controle da tela

`tela.exe` fotografa o Windows, move o mouse, clica e cola texto. Cada comando roda e termina; só um vigia (cerca de 10 MB) fica aberto enquanto o controle está ligado, para manter a tela acesa e obedecer à parada.

- Instalar ou atualizar: `tela/instalar.sh`. Não reinicia o Mimos.
- Usar, no Ubuntu: `tela` mostra os comandos. Comece com `tela ligar 12` (horas) e `tela ver`.
- Parar na hora: `Ctrl+Alt+F12`, ou mouse parado 2 segundos no canto superior esquerdo.
- Filme das ações: `tela/video.sh saida.mp4`.
- As fotos ficam em `%LOCALAPPDATA%\Mimos\tela\fotos`. Cada `ligar` apaga as que têm mais de 7 dias.

Nenhuma porta é aberta. Não funciona com o Windows bloqueado nem em janelas de administrador. Fotografa só o monitor principal.

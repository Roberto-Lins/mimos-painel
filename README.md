# Mimos

Painel visual para o terminal do Ubuntu (WSL) no Windows. Gratuito e de código aberto.

*Mimos is a free, open source visual panel for the WSL Ubuntu terminal on Windows, with sessions, projects, Git, Docker and a Claude Code connector.*

## Como abrir

1. Dê dois cliques em `Mimos.exe`.
2. Em **Ajustes**, clique em **Criar atalho** e depois em **Conectar ao Claude Code**.

Fechar a janela não encerra as sessões. Para encerrar de vez: **Ajustes > Encerrar o Mimos**.

## Atalhos

| Tecla | O que faz |
|---|---|
| Ctrl+Shift+T | Nova sessão |
| Ctrl+Shift+W | Fechar sessão |
| Alt+1 a Alt+9 | Trocar de sessão |
| Ctrl+C com texto selecionado | Copiar |
| Ctrl+V ou Shift+Insert | Colar (o Handy usa Shift+Insert) |

Dois cliques em uma sessão mudam o nome dela.

## Extensões

Em **Extensões**, o Mimos instala programas opcionais e abre junto com ele. A primeira é o [Handy](https://github.com/cjpais/Handy), gratuito e de código aberto, para falar em vez de digitar. A aba mostra o passo a passo, do modelo de voz ao atalho.

O Mimos nunca altera os ajustes de quem já usa o Handy.

## Atualizar

Feche o que estiver no meio de uma tarefa e abra o `Mimos.exe` novo, em outra pasta. Ele avisa que precisa fechar o atual, troca o programa e reabre as sessões. Se a versão nova não abrir, a anterior volta. O texto antigo dos terminais não é mantido.

Quem tem a versão 1.0.0 precisa informar o caminho do programa em uso:

```
Mimos.exe atualizar "C:\caminho\do\Mimos.exe"
```

## O que o Claude pode fazer pelo conector

| Ferramenta | Precisa da tua permissão? |
|---|---|
| `ver_sistema`, `ler_sessao` | Não, só leem |
| `mostrar_progresso` | Não |
| `abrir_sessao` com comando, `instalar_app` | Sim, aparece um cartão |
| `reiniciar_wsl` | Dá 8 segundos para você cancelar |

Antes disso, o próprio Claude Code também pode pedir permissão para usar cada ferramenta.

## Como funciona

- `Mimos.exe` roda no Windows e continua vivo quando o WSL reinicia.
- Um ajudante fica em `~/.mimos` no Ubuntu e cuida dos terminais.
- A janela é do Brave (ou do Edge), sem abas nem barra de endereço.
- O app só atende em `127.0.0.1`, com uma chave nova a cada abertura.
- Os dados ficam em `%LOCALAPPDATA%\Mimos`.

## Mexer no código

Precisa do Go 1.26 ou mais novo. `./build.sh` gera o `Mimos.exe` a partir do Ubuntu. Feche o Mimos antes de trocar o arquivo.


## Desinstalar

1. No Mimos: **Ajustes > Encerrar o Mimos**.
2. No Ubuntu: `claude mcp remove mimos -s user`, se conectou ao Claude Code, e `rm -r ~/.mimos`.
3. No Windows: apague a pasta do `Mimos.exe`, a pasta `%LOCALAPPDATA%\Mimos` e os atalhos da área de trabalho e do menu Iniciar.

O Handy é um programa separado e sai em **Configurações > Aplicativos** do Windows.

## Code signing policy

A assinatura digital está em preparação. As versões atuais ainda não são assinadas, e o Controle Inteligente de Aplicativos do Windows pode bloqueá-las.

- Autor, revisor e aprovador: [Roberto Lins](https://github.com/Roberto-Lins).
- Privacy policy: this program will not transfer any information to other networked systems unless specifically requested by the user or the person installing or operating it.

Programas abertos pelo Mimos, como Git, winget, Claude Code e Handy, seguem as próprias políticas.

## Licença

[MIT](LICENSE). Os componentes incluídos estão em [LICENCAS-DE-TERCEIROS.txt](LICENCAS-DE-TERCEIROS.txt).

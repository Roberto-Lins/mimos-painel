# Mimos: regras do projeto

Painel leve para o terminal do WSL. Leveza é o requisito principal: sem Electron, sem framework e sem dependência nova que não seja indispensável.

- `agent_linux.go`, `stats_linux.go`, `shell.bash`: ajudante que roda no Ubuntu.
- `host.go`, `restart.go`, `server.go`, `actions.go`, `tools.go`: app que roda no Windows.
- `extensions.go`: extensões opcionais. `update.go`: troca do programa pela versão nova.
- `mcp.go`: ferramentas do conector. `web/`: interface em HTML, CSS e JavaScript puros.

Regras:
- A compilação do ajudante usa a tag `ajudante`. Compile sempre com `./build.sh`, porque o exe embute o ajudante.
- Antes de entregar: `gofmt -l .`, `go vet .`, `go test .` e `node --check web/app.js`.
- Nunca afrouxe a chave, a conferência de origem, a CSP ou o endereço `127.0.0.1`: quem alcança este app roda comandos na máquina.
- Comando pedido pelo conector só roda com permissão na tela. Texto do usuário dentro de comando passa por `shellQuote`.
- `pause` e `resume` são enviados com `a.mu` travado. Fora disso, a aba pode travar com muita saída.
- Você pode estar rodando dentro do Mimos. Não encerre o app para testar; use outra porta com `MIMOS_PORT` e outra pasta com `MIMOS_DATA`. Isole também o `~/.mimos` (por exemplo, com `unshare` e `mount --bind`): um segundo ajudante apaga o soquete do que está em uso.
- O Mimos nunca escreve nos ajustes do Handy se o arquivo dele já existir.
- Atualize o app em uso só com `Mimos.exe atualizar`, que pede confirmação.

#!/bin/sh
# Gera o ajudante do Ubuntu e o Mimos.exe. Precisa só do Go (https://go.dev).
set -e
cd "$(dirname "$0")"
export CGO_ENABLED=0
v=$(sed -n 's/^const version = "\(.*\)"$/\1/p' version.go)
test -n "$v"
GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w -buildid=" -tags ajudante -o embutido/ajudante .
# Ícone, nome e versão que o Windows mostra nas propriedades do programa.
go run github.com/tc-hib/go-winres@v0.3.3 simply --arch amd64 --out recurso --icon mimos.ico --manifest gui \
  --product-name Mimos --file-description "Mimos" --original-filename Mimos.exe --copyright "Licença MIT" \
  --product-version "$v.0" --file-version "$v.0"
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -H windowsgui" -o Mimos.exe .
ls -l Mimos.exe
# Controle da tela: programa separado, chamado só quando precisa.
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -buildid=" -o tela.exe ./tela

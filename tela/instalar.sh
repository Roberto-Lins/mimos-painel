#!/usr/bin/env bash
# Compila e instala o tela.exe no Windows e o comando "tela" no Ubuntu. Não mexe no Mimos aberto.
set -euo pipefail
cd "$(dirname "$(readlink -f "$0")")/.."
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -buildid=" -o tela.exe ./tela
d=$(echo /mnt/c/Users/*/AppData/Local/Mimos | cut -d' ' -f1)
[ -d "$d" ] || { echo "Não achei a pasta do Mimos no Windows." >&2; exit 1; }
[ -x "$d/tela/tela.exe" ] && "$d/tela/tela.exe" desligar </dev/null >/dev/null 2>&1 && sleep 3
mkdir -p "$d/tela" ~/.local/bin
cp tela.exe "$d/tela/tela.exe"
chmod +x tela/tela.sh; ln -sfn "$PWD/tela/tela.sh" ~/.local/bin/tela
echo "Instalado."

#!/usr/bin/env bash
# Chama o controle da tela a partir do Ubuntu. As fotos saem com caminho do Linux.
set -o pipefail
exe=$(ls /mnt/c/Users/*/AppData/Local/Mimos/tela/tela.exe 2>/dev/null | head -1)
[ -n "$exe" ] || { echo "tela.exe não está instalado; rode tela/instalar.sh" >&2; exit 1; }
cd "$(dirname "$exe")"
case "${1:-}" in digitar) ;; *) exec </dev/null ;; esac
# Antes de clicar, espera sumir a barra "Claude começou a depurar esse navegador", que empurra a página
# 48 px quando outra sessão usa a extensão do Brave. TELA_BARRA=0 desliga; espera no máximo 5 minutos.
aqui=$(dirname "$(readlink -f "$0")")
if [ "${1:-}" = clicar ] && [ "${TELA_BARRA:-1}" != 0 ] && [ -x "$aqui/.venv/bin/python" ]; then
  for i in $(seq 100); do
    f=$("$exe" ver | tr -d '\r' | grep -i '\.jpg$' | tail -1)
    [ -n "$f" ] && "$aqui/.venv/bin/python" "$aqui/barra.py" "$(wslpath -u "$f")" || break
    [ "$i" = 1 ] && echo "barra de depuração na tela: esperando sumir" >&2
    sleep 3
  done
fi
"$exe" "$@" | while IFS= read -r l; do
  l=${l%$'\r'}
  case "$l" in [A-Z]:\\*.jpg) wslpath -u "$l" ;; *) printf '%s\n' "$l" ;; esac
done

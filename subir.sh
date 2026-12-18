#!/usr/bin/env bash
# Guarda tudo e envia ao GitHub. Uso: ./subir.sh ["mensagem do commit"]
# Sem mensagem, descreve sozinho o que mudou. Recusa chave, segredo ou arquivo acima de 50 MB,
# inclusive em commits antigos que ainda não foram enviados.
set -euo pipefail
cd "$(dirname "$(readlink -f "$0")")"; cd "$(git rev-parse --show-toplevel)"
git remote get-url origin >/dev/null 2>&1 || { echo "Este projeto não tem repositório no GitHub (origin)."; exit 1; }
LIMITE=$((50 * 1024 * 1024))
NOMES='(^|/)(\.env(\..+)?|senha[^/]*\.txt|id_(rsa|ed25519|ecdsa)[^/]*|[^/]+\.(jks|keystore|pem|p12|pfx|key))$'
SEGREDOS='-----BEGIN [A-Z ]*PRIVATE KEY-----|gh[pousr]_[A-Za-z0-9]{36}|github_pat_[A-Za-z0-9_]{40}|sk-(proj-|ant-)?[A-Za-z0-9_-]{32}|AIza[A-Za-z0-9_-]{35}|AKIA[A-Z0-9]{16}|xox[abprs]-[A-Za-z0-9-]{20}'

git add -A
arvore=$(git write-tree); alvos=("$arvore"); git rev-parse -q --verify HEAD >/dev/null && alvos+=(HEAD)
lista=$(git rev-list --objects "${alvos[@]}" --not --remotes=origin | git cat-file --batch-check='%(objecttype) %(objectsize) %(objectname) %(rest)')
erros=""
while read -r tipo tam sha nome; do
  [ "$tipo" = blob ] || continue
  if [[ "${nome,,}" =~ $NOMES ]] && [[ "$nome" != *.env.example ]]; then erros+="  chave ou segredo pelo nome: $nome"$'\n'; fi
  if [ "$tam" -gt "$LIMITE" ]; then erros+="  $((tam / 1048576)) MB, acima de 50 MB: $nome"$'\n'
  elif [ "$(git cat-file blob "$sha" | LC_ALL=C grep -acE -e "$SEGREDOS" || true)" != 0 ]; then erros+="  parece conter uma chave: $nome"$'\n'; fi
done <<<"$lista"
if [ -n "$erros" ]; then
  git reset -q; printf 'NÃO ENVIEI. Corrija antes:\n%s' "$erros"
  echo "Seus arquivos não foram alterados. Vídeo grande: ffmpeg -i entrada.mp4 -c:v libx264 -crf 26 -preset veryfast saida.mp4"; exit 1
fi

if git diff --cached --quiet; then echo "Nada novo para guardar."
else
  msg="${1:-}"
  if [ -z "$msg" ]; then
    resumo=$(git -c core.quotePath=false diff --cached --name-status --no-renames | awk -F'\t' '{v=$1=="A"?"adiciona":$1=="D"?"remove":"atualiza"; n[v]++; if(n[v]<=3){f=$2; sub(/.*\//,"",f); l[v]=l[v] (l[v]?", ":"") f}}
      END{s=""; split("adiciona atualiza remove",o," "); for(i=1;i<=3;i++){v=o[i]; if(n[v]){s=s (s?"; ":"") v " " l[v] (n[v]>3?" e mais " n[v]-3:"")}} print s}')
    msg="${resumo^}"
  fi
  git commit -q -m "$msg"; git log -1 --format='Commit %h: %s'
fi
git push -q -u origin HEAD
echo "Enviado: $(git remote get-url origin)"

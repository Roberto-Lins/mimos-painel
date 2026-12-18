#!/usr/bin/env bash
# Junta as fotos de uma sessão em um vídeo. Uso: video.sh saida.mp4 [sessão] [de HHMMSS]
set -euo pipefail
fotos=$(ls -d /mnt/c/Users/*/AppData/Local/Mimos/tela/fotos | head -1)
s=${2:-$(ls "$fotos" | tail -1)}; de=${3:-000000}
ff=$(command -v ffmpeg || ls ~/projetos/*/.venv/lib/python3*/site-packages/imageio_ffmpeg/binaries/ffmpeg-* | head -1)
l=$(mktemp); trap 'rm -f "$l"' EXIT
for f in "$fotos/$s"/*.jpg; do
  h=$(basename "$f"); h=${h:9:6}
  [[ "$h" < "$de" ]] || printf "file '%s'\nduration 1.5\n" "$f" >> "$l"
done
[ -s "$l" ] || { echo "Nenhuma foto nessa sessão." >&2; exit 1; }
"$ff" -v error -y -f concat -safe 0 -i "$l" -vf "scale=1280:720,fps=10,format=yuv420p" -c:v libx264 -crf 24 -movflags +faststart "$1"

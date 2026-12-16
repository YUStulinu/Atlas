#!/usr/bin/env bash
# Downloads what Atlas uses but does not keep in git, checks each file's SHA-256, and unpacks it into
# third_party/: nlohmann/json (the engine's JSON) and the llama.cpp server (b11429; the CUDA 13 build
# on Windows, --cpu for the CPU one; the CPU build on Linux).
#   scripts/fetch-deps.sh [--cpu] [--no-llama]
# The OpenStreetMap data comes from scripts/fetch-osm.sh; the language model (a GGUF file) is yours.
set -euo pipefail
# Git Bash on some Windows images has no unzip; Windows' own tar.exe (bsdtar) reads zip files.
# shortcut: the fallback handles only "unzip -qo ZIP [-d DIR]", the only form used here.
command -v unzip >/dev/null 2>&1 || unzip() {
  local z="$2" d="${4:-.}"; mkdir -p "$d"
  "$SYSTEMROOT/System32/tar.exe" -xf "$(cygpath -w "$z")" -C "$(cygpath -w "$d")"
}
root="$(cd "$(dirname "$0")/.." && pwd)"
dl="$root/third_party/downloads"
mkdir -p "$dl" "$root/third_party/nlohmann"
cpu=0
llama=1
for a in "$@"; do
  case "$a" in
    --cpu) cpu=1 ;;
    --no-llama) llama=0 ;;
  esac
done

fetch() { # url sha256 file
  local url="$1" sha="$2" file="$dl/$3"
  if [ ! -f "$file" ] || ! echo "$sha  $file" | sha256sum -c - >/dev/null 2>&1; then
    echo "downloading $url"
    curl -fsSL --retry 3 -o "$file.part" "$url" || { echo "download failed: $url" >&2; exit 1; }
    echo "$sha  $file.part" | sha256sum -c - >/dev/null || { echo "checksum mismatch: $url" >&2; rm -f "$file.part"; exit 1; }
    mv "$file.part" "$file"
  fi
}

fetch https://github.com/nlohmann/json/releases/download/v3.12.0/json.hpp \
  aaf127c04cb31c406e5b04a63f1ae89369fccde6d8fa7cdda1ed4f32dfc5de63 json-3.12.0.hpp
cp "$dl/json-3.12.0.hpp" "$root/third_party/nlohmann/json.hpp"

if [ $llama = 1 ]; then
  llama="https://github.com/ggml-org/llama.cpp/releases/download/b11429"
  case "$(uname -s)" in
    MINGW* | MSYS* | CYGWIN*)
      if [ $cpu = 1 ]; then
        fetch "$llama/llama-b11429-bin-win-cpu-x64.zip" 1283323272b04cd07905816a597a0da810918102de958f4ff6f7bbaa70ed2efe llama-b11429-bin-win-cpu-x64.zip
        zips="llama-b11429-bin-win-cpu-x64.zip"
      else
        fetch "$llama/llama-b11429-bin-win-cuda-13.4-x64.zip" 76ddc6eff2389570789ed608881efc6977751a722015d8e8c94f302224ff1a3a llama-b11429-bin-win-cuda-13.4-x64.zip
        fetch "$llama/cudart-llama-bin-win-cuda-13.4-x64.zip" 738f8c251ac22b70c3ae6f83a10cf222725df0395246a2cf58f32bdb85fbe668 cudart-llama-bin-win-cuda-13.4-x64.zip
        zips="llama-b11429-bin-win-cuda-13.4-x64.zip cudart-llama-bin-win-cuda-13.4-x64.zip"
      fi
      if [ ! -f "$root/third_party/llama/llama-server.exe" ]; then
        mkdir -p "$root/third_party/llama"
        for z in $zips; do unzip -qo "$dl/$z" -d "$root/third_party/llama"; done
      fi ;;
    Linux)
      fetch "$llama/llama-b11429-bin-ubuntu-x64.tar.gz" f6d25dde8f51133143d1453da4fd5f73b145127177612a283bf7995957af3392 llama-b11429-bin-ubuntu-x64.tar.gz
      if [ ! -x "$root/third_party/llama/llama-server" ]; then
        mkdir -p "$root/third_party/llama"
        tar -xzf "$dl/llama-b11429-bin-ubuntu-x64.tar.gz" -C "$root/third_party/llama" --strip-components=1
      fi ;;
  esac
fi
echo "dependencies are in $root/third_party"

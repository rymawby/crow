#!/usr/bin/env bash
# Installs a per-user Linux desktop handler for crow:// and linkage://.
# Nothing is written unless --install is passed.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
install=0
cli="${CROW_CLI:-}"
for arg in "$@"; do
  case "$arg" in
    --install) install=1 ;;
    -h|--help)
      cat <<'EOF'
Usage: scripts/install-linux-desktop.sh [--install]

Prints the per-user desktop entry and xdg-mime commands by default. Pass
--install to write ~/.local/share/applications/crow-url-handler.desktop and set
the default handler for crow:// and linkage://. Set CROW_CLI to the absolute
path of the portable binary; otherwise build/crow-terminal, build/crow or crow
on PATH is used.

Linux has no portable frontmost-app capture or global hotkey API. To enable
`crow link capture`, set CROW_LINKAGE_CAPTURE_CMD to an explicit adapter that
prints a Linkage reference JSON object. Crow never guesses a browser or client.
Linkage history is available in the TUI with ctrl+l.
EOF
      exit 0
      ;;
    *) echo "unknown argument: $arg" >&2; exit 1 ;;
  esac
done

if [[ -z "$cli" ]]; then
  if [[ -x "$root/build/crow-terminal" ]]; then
    cli="$root/build/crow-terminal"
  elif [[ -x "$root/build/crow" ]]; then
    cli="$root/build/crow"
  else
    cli="$(command -v crow || true)"
  fi
fi
if [[ -z "$cli" ]]; then
  echo "Crow CLI not found. Build it with: (cd tui && go build -o ../build/crow-terminal ./cmd/crow)" >&2
  echo "or set CROW_CLI=/absolute/path/to/crow." >&2
  exit 1
fi
if [[ "$cli" != /* ]]; then
  cli="$(cd "$(dirname "$cli")" && pwd)/$(basename "$cli")"
fi
if [[ ! -x "$cli" ]]; then
  echo "Not executable: $cli" >&2
  exit 1
fi

template="$root/tui/platform/linux/crow-url-handler.desktop.in"
target="${XDG_DATA_HOME:-$HOME/.local/share}/applications/crow-url-handler.desktop"
content="$(cat "$template")"
content="${content//@CROW_CLI@/$cli}"

if [[ "$install" == "0" ]]; then
  echo "Dry run. Would write: $target"
  echo "---- desktop entry ----"
  printf '%s\n' "$content"
  echo "---- commands ----"
  echo "update-desktop-database \"$(dirname "$target")\""
  echo "xdg-mime default crow-url-handler.desktop x-scheme-handler/crow"
  echo "xdg-mime default crow-url-handler.desktop x-scheme-handler/linkage"
  echo "Re-run with --install to apply."
  exit 0
fi

mkdir -p "$(dirname "$target")"
printf '%s\n' "$content" > "$target"
chmod 0644 "$target"
if command -v update-desktop-database >/dev/null; then
  update-desktop-database "$(dirname "$target")" >/dev/null || true
fi
command -v xdg-mime >/dev/null || { echo "xdg-mime is required to set URL handlers." >&2; exit 1; }
xdg-mime default crow-url-handler.desktop x-scheme-handler/crow
xdg-mime default crow-url-handler.desktop x-scheme-handler/linkage
echo "Installed $target and selected it for crow:// and linkage://."

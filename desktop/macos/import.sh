#!/bin/bash
set -euo pipefail
umask 077
source_dir="$1"
target="$HOME/Library/Application Support/LogSentinel"
if [[ -e "$target" || ! -s "$source_dir/logsentinel.db" || ! -s "$source_dir/.secret.key" || -n "${LOGSENTINEL_ENCRYPTION_KEY:-}" ]]; then
    echo "Импорт возможен до первого запуска, из каталога с logsentinel.db и .secret.key, без внешнего ключа." >&2
    exit 1
fi
mkdir -p "$(dirname "$target")"
stage=$(mktemp -d "$target.import.XXXXXXXX")
(
    cd "$stage"
    sqlite3 "$source_dir/logsentinel.db" ".backup logsentinel.db"
    sqlite3 logsentinel.db "PRAGMA journal_mode=DELETE; UPDATE projects SET enabled=0;"
    cp "$source_dir/.secret.key" .secret.key
    chmod 600 .secret.key logsentinel.db
)
mv "$stage" "$target"

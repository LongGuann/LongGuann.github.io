#!/usr/bin/env bash
set -euo pipefail

export PATH="$HOME/.local/go/bin:$HOME/.local/bin:$PATH"

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO_ROOT"

MSG="${1:-Update blog $(date '+%Y-%m-%d %H:%M:%S')}"

echo "==> 1/4 Compiling blog binary..."
mkdir -p bin
go build -o bin/blog ./src

echo "==> 2/4 Running tests..."
go test ./...

echo "==> 3/4 Verifying production static build (public/)..."
./bin/blog

echo "==> 4/4 Syncing to GitHub (origin main)..."
git add -A
if git diff --cached --quiet; then
  echo "No new changes to commit."
else
  git commit -m "$MSG"
fi

git push origin main

if systemctl --user is-active --quiet blog-preview.service 2>/dev/null; then
  echo "==> Restarting local blog-preview.service to refresh binary & git history..."
  systemctl --user restart blog-preview.service
fi

echo "Done! GitHub Actions will now deploy to https://longguann.github.io"

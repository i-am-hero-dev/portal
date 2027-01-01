#!/usr/bin/env bash
set -euo pipefail

echo "Generating templ files..."
templ generate ./internal/...
echo "Templ generation complete."

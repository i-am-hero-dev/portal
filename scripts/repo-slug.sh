#!/bin/sh
# Prints owner/name, in lower case, of the GitHub repo that origin points to;
# nothing when origin is not a GitHub repo.
set -eu
url=$(git remote get-url origin 2>/dev/null) || url=
printf '%s\n' "$url" |
	sed -nE 's#^(git@github\.com:|ssh://git@github\.com/|https://([^@/]*@)?github\.com/)([^/:@]+/[^/:@]+)$#\3#p' |
	sed 's#\.git$##' |
	tr '[:upper:]' '[:lower:]'

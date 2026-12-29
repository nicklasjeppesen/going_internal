#!/usr/bin/env sh
# Prints the folder of the Going version this app builds on (also a local
# replace) and what there is to read in it: the README and the packages under
# super/.
# Usage: going-docs.sh            → folder, README and packages
#        going-docs.sh <package>  → go doc -all for one package, e.g. route or db
set -eu

module=github.com/nicklasjeppesen/going_internal
dir=$(go list -m -f '{{.Dir}}' "$module")

if [ $# -gt 0 ]; then
	exec go doc -all "$module/super/$1"
fi

version=$(go list -m -f '{{.Version}}{{if .Replace}} (local replace: {{.Replace.Path}}){{end}}' "$module")
echo "Going $version"
echo "Folder:   $dir"
echo "Read:     $dir/README.md"
echo "Packages (go doc with: $0 <package>):"
ls "$dir/super"

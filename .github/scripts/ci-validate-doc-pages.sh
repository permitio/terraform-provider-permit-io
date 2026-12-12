#!/usr/bin/env bash
# Validates the doc templates and the generated doc pages with tfplugindocs. The pages
# are validated from a copy without the templates, so the check covers the pages alone.
#
# usage: ci-validate-doc-pages.sh, run from the repository root
# Exit codes: 0 both validate; 1 tfplugindocs rejects one; 2 a template or page is missing.
set -euo pipefail

for file in templates/index.md.tmpl docs/index.md; do
  if [[ ! -f $file ]]; then
    echo "::error title=tfplugindocs validate::No ${file} to validate."
    exit 2
  fi
done
go tool tfplugindocs validate

tool_dir=$(mktemp -d)
trap 'rm -rf "$tool_dir"' EXIT
go build -o "$tool_dir/tfplugindocs" \
  github.com/hashicorp/terraform-plugin-docs/cmd/tfplugindocs
pages="$tool_dir/doc-pages"
mkdir "$pages"
cp -R docs "$pages/"
(cd "$pages" && "$tool_dir/tfplugindocs" validate)

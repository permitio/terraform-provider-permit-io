#!/usr/bin/env bash
# Checks that each file in DECLARING states the Terraform and OpenTofu ranges the offline
# job in WORKFLOW tests, and no other version range, floor, ceiling or tested list. The
# range is Terraform from its lowest leg to the line of its highest (1.5.7 through 1.17),
# and OpenTofu from the line of its lowest leg to that of its highest (1.11 through 1.13).
#
# usage: WORKFLOW=<file> DECLARING="<file> <file> ..." ci-check-declared-versions.sh
# Run it from the repository root, or from a directory that holds the files named.
# Exit codes: 0 every file declares the tested versions, 1 a file declares a version the
# legs do not give, and 2 no Terraform or OpenTofu leg is read.
set -euo pipefail

versions() {
  yq ".jobs.offline.strategy.matrix.include[] | select(.cli == \"$1\") | .version" \
    "$WORKFLOW" | sort -uV
}
lines() {
  sed -E 's/\.[0-9]+$//' | sort -uV
}
# joined prints its arguments as "a, b and c".
joined() {
  local out=$1
  shift
  while (($# > 1)); do
    out+=", $1"
    shift
  done
  if (($# == 1)); then
    out+=" and $1"
  fi
  echo "$out"
}
terraform=$(versions terraform)
tofu=$(versions tofu)
if [[ -z $terraform || -z $tofu ]]; then
  echo "::error title=Declared versions::No Terraform or OpenTofu legs read from" \
    "$WORKFLOW."
  exit 2
fi
# Terraform's floor is the release of its lowest leg; the other versions are lines.
tf_floor=$(head -n 1 <<<"$terraform")
tf_ceiling=$(tail -n 1 <<<"$terraform" | lines)
tofu_floor=$(head -n 1 <<<"$tofu" | lines)
tofu_ceiling=$(tail -n 1 <<<"$tofu" | lines)
# shellcheck disable=SC2046 # one argument for each version
tf_tested=$(joined "$tf_floor" $(sed 1d <<<"$terraform" | lines))
# shellcheck disable=SC2046 # one argument for each version
tofu_tested=$(joined $(lines <<<"$tofu"))
ranges=("$tf_floor through $tf_ceiling" "$tofu_floor through $tofu_ceiling")
# The phrases that declare versions. A range, floor, ceiling or list of tested
# versions must be one the legs give, and an open range is never one.
version='[0-9]+\.[0-9]+(\.[0-9]+)?'
product='((Terraform|OpenTofu) )?'
open=' or later| or newer| and later| and newer| or above| or higher|\+'
patterns=(
  "$product$version through $version"
  "(Terraform|OpenTofu) $version($open)"
  "$product(below|older than|above|newer than) $product$version"
  "run on $product$version((, $version)* and $version)?"
  "required_version = \">= $version\""
)
allowed=$(printf '%s\n' \
  "${ranges[0]}" "Terraform ${ranges[0]}" "${ranges[1]}" "OpenTofu ${ranges[1]}" \
  "below $tf_floor" "Terraform below $tf_floor" \
  "below $tofu_floor" "OpenTofu below $tofu_floor" \
  "above $tf_ceiling" "Terraform above $tf_ceiling" \
  "above $tofu_ceiling" "OpenTofu above $tofu_ceiling" \
  "run on $tf_tested" "run on Terraform $tf_tested" \
  "run on $tofu_tested" "run on OpenTofu $tofu_tested" \
  "required_version = \">= $tf_floor\"")
wrong=""
for file in $DECLARING; do
  # One line, with each Markdown link replaced by its text.
  text=$(tr -s ' \n' ' ' <"$file" | sed -E 's/\[([^]]*)\]\([^)]*\)/\1/g')
  for range in "${ranges[@]}"; do
    if [[ $text != *"$range"* ]]; then
      wrong+="$file lacks \"$range\", "
    fi
  done
  for pattern in "${patterns[@]}"; do
    while IFS= read -r phrase; do
      # "older than" counts as "below", and "Terraform below" as "below Terraform".
      canonical=$(sed -E 's/older than/below/; s/newer than/above/;
        s/^(below|above) (Terraform|OpenTofu) /\2 \1 /' <<<"$phrase")
      if [[ -n $phrase ]] && ! grep -qxF -- "$canonical" <<<"$allowed"; then
        wrong+="$file declares \"$phrase\", "
      fi
    done < <(grep -oE -- "$pattern" <<<"$text" || true)
  done
done
if [[ -n $wrong ]]; then
  echo "::error title=Declared versions::Declare only the tested versions," \
    "Terraform ${ranges[0]} (tests on $tf_tested) and OpenTofu ${ranges[1]}" \
    "(tests on $tofu_tested): ${wrong%, }."
  exit 1
fi
echo "Every file declares Terraform ${ranges[0]} and OpenTofu ${ranges[1]}, and no" \
  "other range, floor, ceiling or tested list."

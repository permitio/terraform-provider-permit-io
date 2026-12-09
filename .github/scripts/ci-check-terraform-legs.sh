#!/usr/bin/env bash
# Checks that the offline job's Terraform legs in WORKFLOW run the floor and
# TERRAFORM_VERSION, and that the linux_amd64 leg of TERRAFORM_VERSION has the checksum
# TERRAFORM_SHA256.
#
# usage: WORKFLOW=<file> TERRAFORM_VERSION=<v> TERRAFORM_SHA256=<sum> ci-check-terraform-legs.sh
# Exit codes: 0 the legs match, 1 they do not, and 2 no Terraform leg is read.
set -euo pipefail

legs='.jobs.offline.strategy.matrix.include[] | select(.cli == "terraform")'
linux='select(.version == strenv(TERRAFORM_VERSION) and .platform == "linux_amd64")'
versions=$(yq "$legs | .version" "$WORKFLOW" | sort -uV)
if [[ -z $versions ]]; then
  echo "::error title=Terraform legs::No Terraform legs read from $WORKFLOW."
  exit 2
fi
count=$(wc -l <<<"$versions")
highest=$(tail -n 1 <<<"$versions")
pinned=$(yq "$legs | $linux | .sha256" "$WORKFLOW")
if [[ $count -ne 2 || $highest != "$TERRAFORM_VERSION" ]]; then
  echo "::error title=Terraform legs::The Terraform legs run ${versions//$'\n'/, };" \
    "expected the floor and ${TERRAFORM_VERSION}."
  exit 1
fi
if [[ $pinned != "$TERRAFORM_SHA256" ]]; then
  echo "::error title=Terraform legs::The linux_amd64 leg of ${TERRAFORM_VERSION}" \
    "has checksum '${pinned}', expected TERRAFORM_SHA256."
  exit 1
fi
echo "The Terraform legs run ${versions//$'\n'/ and }."

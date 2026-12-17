#!/usr/bin/env bash

# Pull CI container images through a Docker Hub mirror and re-tag them under
# their Docker Hub names, so callers can keep using those names unchanged.
#
# An anonymous Docker Hub pull is rate limited per IP address, and a workflow
# that pulls on every job hits that limit when several runs start together. The
# limit cannot be raised on a Dependabot pull request, because such a run reads
# the Dependabot secret store rather than the Actions one, so a registry
# credential placed in Actions secrets is not readable there.
#
# The digest pinned below is Docker Hub's multi-platform manifest digest, so the
# mirror and Docker Hub must supply the same image for the pull to succeed.

set -euo pipefail

if [[ $# -eq 0 ]]; then
  echo "Usage: $0 <image>..." >&2
  exit 1
fi

for image in "$@"; do
  case "$image" in
    library/postgres:16-alpine) digest=sha256:32d89e53fae4fdd5b1dfc4d5b3bab30ddc63bc11828467ac89f80e4fcb9ae585 ;;
    *) echo "No CI digest pinned for $image" >&2; exit 1 ;;
  esac

  ref="${image%:*}@$digest"
  source_image="mirror.gcr.io/$ref"
  if ! docker pull --quiet "$source_image" >&2; then
    source_image="docker.io/$ref"
    docker pull --quiet "$source_image" >&2
  fi
  docker tag "$source_image" "docker.io/$image"
  echo "$source_image"
done

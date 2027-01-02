# Copyright 2026 The canton-dx Authors
# SPDX-License-Identifier: Apache-2.0
#
# Test-only Docker wrapper body used by .github/workflows/container-smoke.yml.
# The workflow prepends a bash header and REAL, EXPECTED_ID and PULL_LOG.
# Only docker pull of the Action's default image is intercepted: it succeeds
# when that local tag points to the candidate image built by this run.
# Other pulls fail. All remaining commands execute the real Docker client.
# The shipped Action itself always pulls its image.

first=""
if [ "$#" -gt 0 ]; then first="$1"; fi
if [ "$first" = "pull" ]; then
  if [ "$#" -ne 2 ] || [ "$2" != "ghcr.io/spinnaker-wind/canton-dx:v0.4.0" ]; then
    echo "unexpected image pull in container test: $*" >&2
    exit 1
  fi
  actual="$("$REAL" image inspect --format '{{.Id}}' "$2")"
  if [ "$actual" != "$EXPECTED_ID" ]; then
    echo "local image does not match the candidate image" >&2
    exit 1
  fi
  echo "use local candidate $2 $actual" >> "$PULL_LOG"
  echo "Using locally built candidate image $2 ($actual)"
  exit 0
fi
exec "$REAL" "$@"

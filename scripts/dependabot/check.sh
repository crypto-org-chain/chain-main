#!/usr/bin/env bash
# Checks that decide whether a Dependabot PR may merge without human review.
# Every subcommand exits 0 only when the PR may auto-merge, so any error holds it.
set -euo pipefail

# Modules that shape no consensus input: not state machine code, node config (cobra, pflag and
# cast read halt and upgrade-skip settings) or init's genesis (mergo, renameio). Any other module
# can reach consensus, even indirectly (go-ethereum through ibc-go), so it waits for a human.
# Each one still compiles into the binary.
AUTO_MERGE_MODULES=(
  github.com/gorilla/mux
  github.com/grpc-ecosystem/grpc-gateway
  github.com/stretchr/testify
)

# Checks that must pass on the PR head before a Go update is approved, as APP_SLUG/CHECK_NAME.
# Advisory databases list a malicious release only once it is reported, so dependabot.yml's gomod
# cooldown gives a release a week to be flagged first.
SCAN_CHECKS=(
  "github-actions/dependency-review"
  "socket-security/Socket Security: Pull Request Alerts"
)

usage() {
  cat >&2 <<'EOF'
usage: check.sh module NAME
       check.sh staged-files < GIT_DIFF_RAW_Z
       check.sh go-mod-scope NAME OLD_GO_MOD NEW_GO_MOD
       check.sh go-files EXPECTED_JSON < COMPARE_JSON
       check.sh docker-files < COMPARE_JSON
       check.sh scans < CHECK_RUNS_PAGES
       check.sh from-tags-only OLD_DOCKERFILE NEW_DOCKERFILE VERSION...
EOF
  exit 2
}

# NAME is exactly one module that may auto-merge.
module() {
  local allowed
  for allowed in "${AUTO_MERGE_MODULES[@]}"; do
    [ "$1" = "$allowed" ] && return
  done
  echo "$1 needs human review" >&2
  return 1
}

# Maps each path in `git diff --cached --raw -z --no-renames --no-abbrev` (stdin) to its new blob,
# "" when deleted.
staged-files() {
  jq -Rsc 'split("\u0000") | .[:-1] | [range(0; length; 2) as $i |
    {key: .[$i + 1], value: (.[$i] | split(" ")[3] | if test("^0+$") then "" else . end)}] | from_entries'
}

# The new go.mod differs from the old one only in NAME's require line, and only by a patch bump:
# the base can be ahead of the version Dependabot proposes, so `go get` alone may downgrade.
go-mod-scope() {
  local old new
  old=$(go mod edit -json "$2")
  new=$(go mod edit -json "$3")
  # Through stdin, not argv, which caps one argument at 128 KiB.
  printf '%s\n%s\n' "$old" "$new" | jq -es --arg name "$1" '
    def others: del(.Require[]? | select(.Path == $name));
    def version: [.Require[]? | select(.Path == $name) | .Version][0];
    def semver: capture("^v(?<major>0|[1-9][0-9]*)\\.(?<minor>0|[1-9][0-9]*)\\.(?<patch>0|[1-9][0-9]*)$");
    (.[0] | others) == (.[1] | others) and
    ((.[0] | version) as $old | (.[1] | version) as $new | $old == $new or
      (($old | semver) as $o | ($new | semver) as $n |
        $o.major == $n.major and $o.minor == $n.minor and ($n.patch | tonumber) > ($o.patch | tonumber)))' > /dev/null || {
    echo "$3 changes more than a patch bump of $1" >&2
    return 1
  }
}

# Every file in the compare result (stdin) has the blob update-all built ("" when it deleted it).
# EXPECTED_JSON maps each path to that blob.
go-files() {
  local unexpected
  unexpected=$(jq -r --argjson want "$1" '.files[] |
    select(.previous_filename != null or
      $want[.filename] != (if .status == "removed" then "" else .sha end)) | .filename')
  if [ -n "$unexpected" ]; then
    echo "files update-all did not build: $unexpected" >&2
    return 1
  fi
}

# The compare result (stdin) only modifies existing Dockerfiles.
docker-files() {
  local unexpected
  unexpected=$(jq -r '.files[] |
    select(.status != "modified" or (.filename | test("(^|/)Dockerfile$") | not)) | .filename')
  if [ -n "$unexpected" ]; then
    echo "not an existing Dockerfile: $unexpected" >&2
    return 1
  fi
}

# Every SCAN_CHECKS check in the check-runs pages (stdin) succeeded. Exits 75 while any is missing
# or running and none has failed, so the caller can wait.
scans() {
  local result
  result=$(jq -rs '[.[].check_runs[]] as $runs | $ARGS.positional[] |
    index("/") as $i | .[:$i] as $app | .[$i + 1:] as $name |
    [$runs[] | select(.app.slug == $app and .name == $name)] as $got |
    if any($got[]; .status == "completed" and .conclusion != "success") then "failed: \($name)"
    elif ($got | length) == 0 or any($got[]; .status != "completed") then "pending: \($name)"
    else empty end' --args "${SCAN_CHECKS[@]}")
  [ -z "$result" ] && return
  echo "$result" >&2
  if grep -q '^failed' <<< "$result"; then
    return 1
  fi
  return 75
}

# Sets name, tag and digest from an image reference; has_tag and has_digest tell an empty tag from none.
# shellcheck disable=SC2016 # awk source, expanded by awk
SPLIT_REF='
  function split_ref(s,   n, p, j) {
    tag = digest = ""; has_tag = has_digest = 0
    if (match(s, /@/)) { digest = substr(s, RSTART + 1); s = substr(s, 1, RSTART - 1); has_digest = 1 }
    n = split(s, p, "/")
    if (match(p[n], /:/)) { tag = substr(p[n], RSTART + 1); p[n] = substr(p[n], 1, RSTART - 1); has_tag = 1 }
    name = p[1]; for (j = 2; j <= n; j++) name = name "/" p[j]
  }
  function image_field(   i) { for (i = 2; i <= NF && $i ~ /^--/; i++) {}; return i }'

# Replaces each FROM image tag and digest with a marker, keeping flags, registry, name and stage.
# Skips continuation lines and images with variables, and stops at the first heredoc or escape
# directive, so a change there is compared raw. Comments and blank lines don't end a continuation.
strip_from_tags() {
  awk "$SPLIT_REF"'
    /^#[ \t]*escape[ \t]*=/ { raw = 1 }
    /<</ { raw = 1 }
    !raw && !cont && toupper($1) == "FROM" {
      i = image_field()
      if (i <= NF && $i !~ /\$/) {
        split_ref($i)
        $i = name (has_tag ? ":T" : "") (has_digest ? "@D" : "")
      }
    }
    /^[ \t]*(#|$)/ { print; next }
    { cont = /\\[ \t\r]*$/; print }'
}

# The two Dockerfiles differ only in FROM image tags and digests, and each changed FROM line
# uses a tag or digest from VERSION... (Dependabot's proposed versions).
from-tags-only() {
  if ! cmp -s <(strip_from_tags < "$1") <(strip_from_tags < "$2"); then
    echo "changes more than FROM tags" >&2
    return 1
  fi
  local versions
  versions=$(printf '%s\n' "${@:3}")
  # Lines differ only inside a FROM image, since the stripped files match.
  VERSIONS=$versions awk "$SPLIT_REF"'
    BEGIN { n = split(ENVIRON["VERSIONS"], v, "\n"); for (k = 1; k <= n; k++) if (v[k] != "") want[v[k]] }
    NR == FNR { old[FNR] = $0; next }
    $0 != old[FNR] {
      i = image_field(); split_ref($i)
      if (!(tag in want) && !(digest in want) && !(sub(/^sha256:/, "", digest) && digest in want)) {
        print $i " is not a version Dependabot proposed" > "/dev/stderr"
        bad = 1
      }
    }
    END { exit bad }' "$1" "$2"
}

case "${1:-}" in
  module) [ $# = 2 ] || usage ;;
  staged-files) [ $# = 1 ] || usage ;;
  go-mod-scope) [ $# = 4 ] || usage ;;
  go-files) [ $# = 2 ] || usage ;;
  docker-files) [ $# = 1 ] || usage ;;
  scans) [ $# = 1 ] || usage ;;
  from-tags-only) [ $# -ge 4 ] || usage ;;
  *) usage ;;
esac
"$@"

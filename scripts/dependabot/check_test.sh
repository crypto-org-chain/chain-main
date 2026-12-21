#!/usr/bin/env bash
set -euo pipefail

check="$(cd "$(dirname "$0")" && pwd)/check.sh"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
failed=0

# expect NAME pass|hold|pending|usage STDIN ARGS...
expect() {
  local name=$1 want=$2 stdin=$3 got=0 result
  shift 3
  "$check" "$@" <<< "$stdin" > /dev/null 2>&1 || got=$?
  case $got in
    0) result=pass ;;
    2) result=usage ;;
    75) result=pending ;;
    *) result=hold ;;
  esac
  if [ "$result" = "$want" ]; then
    echo "ok   $name"
  else
    echo "FAIL $name: got $result (exit $got), want $want"
    failed=1
  fi
}

gomod() {
  local file=$tmp/$1
  printf "module example.com/app\n\ngo %s\n\nrequire (\n" "$2" > "$file"
  printf "\t%s\n" "${@:3}" >> "$file"
  echo ")" >> "$file"
}

gomod base.mod 1.26.11 "github.com/spf13/cast v1.10.0" "google.golang.org/grpc v1.86.0" "golang.org/x/net v0.40.0 // indirect"
gomod named.mod 1.26.11 "github.com/spf13/cast v1.10.1" "google.golang.org/grpc v1.86.0" "golang.org/x/net v0.40.0 // indirect"
gomod transitive.mod 1.26.11 "github.com/spf13/cast v1.10.1" "google.golang.org/grpc v1.86.0" "golang.org/x/net v0.41.0 // indirect"
gomod added.mod 1.26.11 "github.com/spf13/cast v1.10.1" "google.golang.org/grpc v1.86.0" "golang.org/x/net v0.40.0 // indirect" "golang.org/x/sys v0.30.0 // indirect"
gomod go-bump.mod 1.27 "github.com/spf13/cast v1.10.1" "google.golang.org/grpc v1.86.0" "golang.org/x/net v0.40.0 // indirect"
gomod downgrade.mod 1.26.11 "github.com/spf13/cast v1.9.9" "google.golang.org/grpc v1.86.0" "golang.org/x/net v0.40.0 // indirect"
gomod minor.mod 1.26.11 "github.com/spf13/cast v1.11.1" "google.golang.org/grpc v1.86.0" "golang.org/x/net v0.40.0 // indirect"
gomod v0.mod 1.26.11 "github.com/spf13/cast v0.10.0" "google.golang.org/grpc v1.86.0" "golang.org/x/net v0.40.0 // indirect"
gomod major.mod 1.26.11 "github.com/spf13/cast v1.10.1" "google.golang.org/grpc v1.86.0" "golang.org/x/net v0.40.0 // indirect"
gomod patch9.mod 1.26.11 "github.com/spf13/cast v1.10.9" "google.golang.org/grpc v1.86.0" "golang.org/x/net v0.40.0 // indirect"
gomod patch10.mod 1.26.11 "github.com/spf13/cast v1.10.10" "google.golang.org/grpc v1.86.0" "golang.org/x/net v0.40.0 // indirect"
gomod prerelease.mod 1.26.11 "github.com/spf13/cast v1.10.1-rc.1" "google.golang.org/grpc v1.86.0" "golang.org/x/net v0.40.0 // indirect"
gomod dropped.mod 1.26.11 "google.golang.org/grpc v1.86.0" "golang.org/x/net v0.40.0 // indirect"
cp "$tmp/named.mod" "$tmp/replace.mod"
echo 'replace google.golang.org/grpc => example.com/grpc v1.0.0' >> "$tmp/replace.mod"

built='{"go.mod":"aaa","go.sum":"bbb","gone.txt":""}'

dockerfile() {
  printf '%s\n' "${@:2}" > "$tmp/$1"
}

dockerfile base.Dockerfile "FROM golang:1.27-alpine AS build" "RUN make" "FROM --platform=linux/amd64 ghcr.io:443/org/alpine:3.20@sha256:aaa"
dockerfile tags.Dockerfile "FROM golang:1.27.1-alpine AS build" "RUN make" "FROM --platform=linux/amd64 ghcr.io:443/org/alpine:3.21@sha256:bbb"
dockerfile lower-base.Dockerfile "from golang:1.27-alpine AS build"
dockerfile lower-new.Dockerfile "from golang:1.27.1-alpine AS build"
dockerfile image.Dockerfile "FROM golang:1.27-alpine AS build" "RUN make" "FROM --platform=linux/amd64 ghcr.io:443/org/busybox:3.20@sha256:aaa"
dockerfile registry.Dockerfile "FROM golang:1.27-alpine AS build" "RUN make" "FROM --platform=linux/amd64 evil.io:443/org/alpine:3.20@sha256:aaa"
dockerfile stage.Dockerfile "FROM golang:1.27-alpine AS builder" "RUN make" "FROM --platform=linux/amd64 ghcr.io:443/org/alpine:3.20@sha256:aaa"
dockerfile run.Dockerfile "FROM golang:1.27-alpine AS build" "RUN make install" "FROM --platform=linux/amd64 ghcr.io:443/org/alpine:3.20@sha256:aaa"
dockerfile cont-base.Dockerfile "FROM golang:1.27-alpine AS build" "RUN echo \\" "FROM x:1"
dockerfile cont-new.Dockerfile "FROM golang:1.27-alpine AS build" "RUN echo \\" "FROM x:2"
dockerfile heredoc-base.Dockerfile "FROM golang:1.27-alpine AS build" "RUN <<EOF" "FROM x:1" "EOF"
dockerfile heredoc-new.Dockerfile "FROM golang:1.27-alpine AS build" "RUN <<EOF" "FROM x:2" "EOF"
dockerfile var-base.Dockerfile "ARG TAG=1" "FROM golang:\${TAG}"
dockerfile var-new.Dockerfile "ARG TAG=1" "FROM golang:\${EVIL}"
dockerfile escape-base.Dockerfile "# escape=\`" "FROM golang:1.27"
dockerfile escape-new.Dockerfile "# escape=\`" "FROM golang:1.28"
dockerfile untagged-base.Dockerfile "FROM golang:1.27-alpine AS build" "FROM build"
dockerfile untagged-new.Dockerfile "FROM golang:1.27-alpine AS build" "FROM build:3.21"
dockerfile unproposed.Dockerfile "FROM golang:1.26-alpine AS build" "RUN make" "FROM --platform=linux/amd64 ghcr.io:443/org/alpine:3.21@sha256:bbb"
dockerfile comment-cont-base.Dockerfile "RUN echo \\" "# note" "" "FROM x:1"
dockerfile comment-cont-new.Dockerfile "RUN echo \\" "# note" "" "FROM x:2"
dockerfile digest-base.Dockerfile "FROM zondax/zemu@sha256:aaa"
dockerfile digest-new.Dockerfile "FROM zondax/zemu@sha256:bbb"

expect "module: allowed module auto-merges" pass "" module github.com/gorilla/mux
expect "module: node config parser needs review" hold "" module github.com/spf13/cast
expect "module: genesis writer needs review" hold "" module github.com/imdario/mergo
expect "module: genesis file writer needs review" hold "" module github.com/google/renameio
expect "module: cosmos sdk module needs review" hold "" module cosmossdk.io/math
expect "module: unlisted module needs review" hold "" module github.com/ethereum/go-ethereum
expect "module: prefix of an allowed module needs review" hold "" module github.com/gorilla/mux/v2
expect "module: several modules need review" hold "" module "github.com/gorilla/mux, github.com/stretchr/testify"

repo=$tmp/repo
git init -q "$repo"
printf 'a\n' > "$repo/keep"
printf 'b\n' > "$repo/gone"
git -C "$repo" add .
git -C "$repo" -c user.name=t -c user.email=t@t commit -qm base
printf 'c\n' > "$repo/keep"
printf 'd\n' > "$repo/with space"
rm "$repo/gone"
git -C "$repo" add -A
want=$(jq -nc --arg keep "$(git -C "$repo" rev-parse :keep)" --arg new "$(git -C "$repo" rev-parse ":with space")" \
  '{gone: "", keep: $keep, "with space": $new}')
got=$(git -C "$repo" diff --cached --raw -z --no-renames --no-abbrev | "$check" staged-files | jq -cS .)
if [ "$got" = "$(jq -cS . <<< "$want")" ]; then
  echo "ok   staged-files: added, modified and deleted paths"
else
  echo "FAIL staged-files: got $got, want $want"
  failed=1
fi
got=$("$check" staged-files < /dev/null)
if [ "$got" = "{}" ]; then
  echo "ok   staged-files: nothing staged"
else
  echo "FAIL staged-files: nothing staged gave $got"
  failed=1
fi

expect "go-mod-scope: only the named module changes" pass "" go-mod-scope github.com/spf13/cast "$tmp/base.mod" "$tmp/named.mod"
expect "go-mod-scope: no change" pass "" go-mod-scope github.com/spf13/cast "$tmp/base.mod" "$tmp/base.mod"
expect "go-mod-scope: multi-digit patch" pass "" go-mod-scope github.com/spf13/cast "$tmp/patch9.mod" "$tmp/patch10.mod"
expect "go-mod-scope: major bump" hold "" go-mod-scope github.com/spf13/cast "$tmp/v0.mod" "$tmp/major.mod"
expect "go-mod-scope: downgrade" hold "" go-mod-scope github.com/spf13/cast "$tmp/base.mod" "$tmp/downgrade.mod"
expect "go-mod-scope: minor bump" hold "" go-mod-scope github.com/spf13/cast "$tmp/base.mod" "$tmp/minor.mod"
expect "go-mod-scope: prerelease" hold "" go-mod-scope github.com/spf13/cast "$tmp/base.mod" "$tmp/prerelease.mod"
expect "go-mod-scope: dropped requirement" hold "" go-mod-scope github.com/spf13/cast "$tmp/base.mod" "$tmp/dropped.mod"
expect "go-mod-scope: transitive bump" hold "" go-mod-scope github.com/spf13/cast "$tmp/base.mod" "$tmp/transitive.mod"
expect "go-mod-scope: new requirement" hold "" go-mod-scope github.com/spf13/cast "$tmp/base.mod" "$tmp/added.mod"
expect "go-mod-scope: go directive bump" hold "" go-mod-scope github.com/spf13/cast "$tmp/base.mod" "$tmp/go-bump.mod"
expect "go-mod-scope: new replace" hold "" go-mod-scope github.com/spf13/cast "$tmp/base.mod" "$tmp/replace.mod"
expect "go-mod-scope: unreadable go.mod" hold "" go-mod-scope github.com/spf13/cast "$tmp/base.mod" "$tmp/missing.mod"

expect "go-files: built blobs" pass '{"files":[{"filename":"go.mod","status":"modified","sha":"aaa"},{"filename":"gone.txt","status":"removed","sha":"old"}]}' go-files "$built"
expect "go-files: different blob" hold '{"files":[{"filename":"go.mod","status":"modified","sha":"evil"}]}' go-files "$built"
expect "go-files: extra file" hold '{"files":[{"filename":"main.go","status":"modified","sha":"ccc"}]}' go-files "$built"
expect "go-files: file kept that update-all deleted" hold '{"files":[{"filename":"gone.txt","status":"modified","sha":"old"}]}' go-files "$built"
expect "go-files: rename" hold '{"files":[{"filename":"go.mod","previous_filename":"x.mod","status":"renamed","sha":"aaa"}]}' go-files "$built"
expect "go-files: malformed compare" hold 'not json' go-files "$built"

expect "docker-files: modified Dockerfiles" pass '{"files":[{"filename":"Dockerfile","status":"modified"},{"filename":"a/b/Dockerfile","status":"modified"}]}' docker-files
expect "docker-files: added Dockerfile" hold '{"files":[{"filename":"sub/Dockerfile","status":"added"}]}' docker-files
expect "docker-files: lookalike name" hold '{"files":[{"filename":"Dockerfile.evil","status":"modified"}]}' docker-files
expect "docker-files: other file" hold '{"files":[{"filename":"Makefile","status":"modified"}]}' docker-files

review_ok='{"app":{"slug":"github-actions"},"name":"dependency-review","status":"completed","conclusion":"success"}'
socket_ok='{"app":{"slug":"socket-security"},"name":"Socket Security: Pull Request Alerts","status":"completed","conclusion":"success"}'
socket_running='{"app":{"slug":"socket-security"},"name":"Socket Security: Pull Request Alerts","status":"in_progress","conclusion":null}'
socket_alerts='{"app":{"slug":"socket-security"},"name":"Socket Security: Pull Request Alerts","status":"completed","conclusion":"failure"}'
review_spoofed='{"app":{"slug":"other-app"},"name":"dependency-review","status":"completed","conclusion":"success"}'
review_neutral='{"app":{"slug":"github-actions"},"name":"dependency-review","status":"completed","conclusion":"neutral"}'
build_ok='{"app":{"slug":"github-actions"},"name":"build","status":"completed","conclusion":"success"}'
socket_report_ok='{"app":{"slug":"socket-security"},"name":"Socket Security: Project Report","status":"completed","conclusion":"success"}'
expect "scans: both passed" pass "{\"check_runs\":[$review_ok]} {\"check_runs\":[$socket_ok]}" scans
expect "scans: one still running" pending "{\"check_runs\":[$review_ok,$socket_running]}" scans
expect "scans: one not started" pending "{\"check_runs\":[$review_ok]}" scans
expect "scans: no check runs" pending '{"check_runs":[]}' scans
expect "scans: empty response" hold "" scans
expect "scans: alerts" hold "{\"check_runs\":[$review_ok,$socket_alerts]}" scans
expect "scans: failure while another runs" hold "{\"check_runs\":[$review_neutral,$socket_running]}" scans
expect "scans: same name from another app" pending "{\"check_runs\":[$review_spoofed,$socket_ok]}" scans
expect "scans: other checks from the same apps" pending "{\"check_runs\":[$build_ok,$socket_report_ok]}" scans
expect "scans: alerts while dependency review has not started" hold "{\"check_runs\":[$socket_alerts]}" scans
expect "scans: review failed while Socket has not started" hold "{\"check_runs\":[$review_neutral]}" scans
expect "scans: one of two runs failed" hold "{\"check_runs\":[$review_ok,$socket_ok,$socket_alerts]}" scans
expect "scans: malformed check runs" hold "not json" scans
expect "scans: extra argument" usage "" scans x

expect "from-tags-only: tag and digest bumps" pass "" from-tags-only "$tmp/base.Dockerfile" "$tmp/tags.Dockerfile" 1.27.1-alpine 3.21
expect "from-tags-only: lowercase from" pass "" from-tags-only "$tmp/lower-base.Dockerfile" "$tmp/lower-new.Dockerfile" 1.27.1-alpine 3.21
expect "from-tags-only: image name" hold "" from-tags-only "$tmp/base.Dockerfile" "$tmp/image.Dockerfile" 1.27.1-alpine 3.21
expect "from-tags-only: registry" hold "" from-tags-only "$tmp/base.Dockerfile" "$tmp/registry.Dockerfile" 1.27.1-alpine 3.21
expect "from-tags-only: stage name" hold "" from-tags-only "$tmp/base.Dockerfile" "$tmp/stage.Dockerfile" 1.27.1-alpine 3.21
expect "from-tags-only: RUN line" hold "" from-tags-only "$tmp/base.Dockerfile" "$tmp/run.Dockerfile" 1.27.1-alpine 3.21
expect "from-tags-only: FROM inside a continuation" hold "" from-tags-only "$tmp/cont-base.Dockerfile" "$tmp/cont-new.Dockerfile" 2
expect "from-tags-only: FROM inside a heredoc" hold "" from-tags-only "$tmp/heredoc-base.Dockerfile" "$tmp/heredoc-new.Dockerfile" 2
expect "from-tags-only: variable in the image" hold "" from-tags-only "$tmp/var-base.Dockerfile" "$tmp/var-new.Dockerfile" "\${EVIL}"
expect "from-tags-only: escape directive" hold "" from-tags-only "$tmp/escape-base.Dockerfile" "$tmp/escape-new.Dockerfile" 1.28

expect "from-tags-only: tag added to an untagged image" hold "" from-tags-only "$tmp/untagged-base.Dockerfile" "$tmp/untagged-new.Dockerfile" 3.21
expect "from-tags-only: tag Dependabot did not propose" hold "" from-tags-only "$tmp/base.Dockerfile" "$tmp/unproposed.Dockerfile" 1.27.1-alpine 3.21
expect "from-tags-only: FROM after a comment inside a continuation" hold "" from-tags-only "$tmp/comment-cont-base.Dockerfile" "$tmp/comment-cont-new.Dockerfile" 2
expect "from-tags-only: proposed digest" pass "" from-tags-only "$tmp/digest-base.Dockerfile" "$tmp/digest-new.Dockerfile" sha256:bbb
expect "from-tags-only: proposed digest without its algorithm" pass "" from-tags-only "$tmp/digest-base.Dockerfile" "$tmp/digest-new.Dockerfile" bbb
expect "from-tags-only: digest Dependabot did not propose" hold "" from-tags-only "$tmp/digest-base.Dockerfile" "$tmp/digest-new.Dockerfile" sha256:ccc
expect "from-tags-only: no versions" usage "" from-tags-only "$tmp/base.Dockerfile" "$tmp/tags.Dockerfile"
expect "unknown subcommand" usage "" strip_from_tags
expect "missing argument" usage "" go-files

exit "$failed"

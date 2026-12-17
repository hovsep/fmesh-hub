#!/usr/bin/env bash
# Releases every hub module that needs it, in dependency order. Used by
# .github/workflows/release-all.yml; runs locally too (without --push it only
# plans, checks and tags locally).
#
#   release-all.sh [--push]
#
# Environment:
#   BUMP      minor (default) or patch: how a released module's version moves.
#   VERSIONS  optional overrides, "export=v1.10.0 tools/debugger=v0.2.0".
#   ONLY      optional module list, "plugins/feed export": release only these
#             (and the modules whose pins must move because of them).
#
# A module is released when it has no tag yet, when its directory changed
# since its latest tag, or when one of its hub dependencies is released or
# pinned below its latest tag (a pseudo-version included). Modules are taken
# in rounds: a round holds the modules whose hub dependencies are all
# released. Before a round is tagged, its modules' pins move to their
# dependencies' new tags (go get + go mod tidy), and that commit goes to main.
# Every module is checked from its own go.mod (GOWORK=off) before its tag is
# made: module path, no replace directive, fmesh pinned to a release, tidy,
# gofmt, go test -race.
#
# Prints "tags=[...]" (JSON) on stdout, for $GITHUB_OUTPUT. The plan goes to
# stderr and, in Actions, to the step summary.
set -euo pipefail

push=false
[[ "${1:-}" == "--push" ]] && push=true

bump=${BUMP:-minor}
repo=github.com/hovsep/fmesh-hub
export GOWORK=off
# Fetch hub modules straight from GitHub: a tag pushed seconds ago may not be
# on the module proxy or in the checksum database yet.
export GOPRIVATE=$repo

summary=${GITHUB_STEP_SUMMARY:-/dev/null}
log() { echo "$*" >&2; echo "$*" >>"$summary"; }
fail() {
  echo "::error::$*" >&2
  exit 1
}
semver='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
pseudo='-[0-9]{14}-[0-9a-f]{12}$'

mapfile -t modules < <(git ls-files -- '*/go.mod' | xargs -r -n1 dirname | sort -u)
is_module() { printf '%s\n' "${modules[@]}" | grep -qxF "$1"; }

declare -A latest=() next=() deps=() override=() in_release=()

for pair in ${VERSIONS:-}; do
  m=${pair%%=*}
  v=${pair#*=}
  is_module "$m" || fail "VERSIONS names '$m', which is not a module."
  [[ "$v" =~ $semver ]] || fail "VERSIONS gives $m '$v', which is not plain semver."
  override[$m]=$v
done
for m in ${ONLY:-}; do
  is_module "$m" || fail "ONLY names '$m', which is not a module."
done

required() { # module, dependency path -> version in go.mod
  go mod edit -json "$1/go.mod" | jq -r --arg p "$2" '.Require[]? | select(.Path == $p) | .Version'
}

bumped() { # version, bump
  local v=${1#v} major minor patch
  IFS=. read -r major minor patch <<<"$v"
  case $2 in
  minor) echo "v$major.$((minor + 1)).0" ;;
  patch) echo "v$major.$minor.$((patch + 1))" ;;
  *) fail "BUMP is '$2', want minor or patch." ;;
  esac
}

for m in "${modules[@]}"; do
  latest[$m]=$(git tag --list "$m/v*" | sed "s|^$m/||" | grep -E "$semver" | sort -V | tail -1 || true)
  deps[$m]=$(go mod edit -json "$m/go.mod" | jq -r '.Require[]? | .Path' | sed -n "s|^$repo/||p" | tr '\n' ' ')
done

# desired version of a hub dependency: its new tag if it is released now,
# its latest tag otherwise.
desired() {
  if [[ -n "${in_release[$1]:-}" ]]; then echo "${next[$1]}"; else echo "${latest[$1]}"; fi
}

pin_moves() { # module -> true if some hub pin is not at its desired version
  local d
  for d in ${deps[$1]}; do
    [[ "$(required "$1" "$repo/$d")" != "$(desired "$d")" ]] && return 0
  done
  return 1
}

add() {
  local m=$1 v
  [[ -n "${in_release[$m]:-}" ]] && return 0
  in_release[$m]=1
  if [[ -n "${override[$m]:-}" ]]; then
    v=${override[$m]}
  elif [[ -z "${latest[$m]}" ]]; then
    v=v0.1.0
  else
    v=$(bumped "${latest[$m]}" "$bump")
  fi
  if [[ -n "${latest[$m]}" && "$(printf '%s\n%s\n' "${latest[$m]}" "$v" | sort -V | tail -1)" != "$v" || "$v" == "${latest[$m]}" ]]; then
    fail "$m: $v is not higher than its latest tag ${latest[$m]}."
  fi
  next[$m]=$v
}

# What changed since its tag.
for m in "${modules[@]}"; do
  if [[ -n "${ONLY:-}" ]]; then
    printf '%s\n' $ONLY | grep -qxF "$m" && add "$m"
  elif [[ -z "${latest[$m]}" ]] || ! git diff --quiet "$m/${latest[$m]}" HEAD -- "$m"; then
    add "$m"
  fi
done

# Whose pins must move, until nothing more joins.
grew=true
while $grew; do
  grew=false
  for m in "${modules[@]}"; do
    [[ -n "${in_release[$m]:-}" ]] && continue
    for d in ${deps[$m]}; do
      if [[ -n "${in_release[$d]:-}" ]] || [[ "$(required "$m" "$repo/$d")" != "${latest[$d]}" ]]; then
        add "$m"
        grew=true
        break
      fi
    done
  done
done

for m in "${!in_release[@]}"; do
  for d in ${deps[$m]}; do
    [[ -n "$(desired "$d")" ]] || fail "$m needs $d, which has no release. Release $d too (drop ONLY)."
  done
done

if [[ ${#in_release[@]} -eq 0 ]]; then
  log "Nothing to release: every module is unchanged since its latest tag."
  echo "tags=[]"
  exit 0
fi

# Rounds in dependency order.
declare -A done_=()
rounds=()
while [[ ${#done_[@]} -lt ${#in_release[@]} ]]; do
  round=()
  for m in "${modules[@]}"; do
    [[ -z "${in_release[$m]:-}" || -n "${done_[$m]:-}" ]] && continue
    ready=true
    for d in ${deps[$m]}; do
      [[ -n "${in_release[$d]:-}" && -z "${done_[$d]:-}" ]] && ready=false
    done
    $ready && round+=("$m")
  done
  [[ ${#round[@]} -gt 0 ]] || fail "The hub modules require each other in a cycle."
  for m in "${round[@]}"; do done_[$m]=1; done
  rounds+=("${round[*]}")
done

log "## Release plan"
log ""
log "| Round | Module | Latest | New |"
log "|---|---|---|---|"
i=0
for r in "${rounds[@]}"; do
  i=$((i + 1))
  for m in $r; do log "| $i | $m | ${latest[$m]:-none} | ${next[$m]} |"; done
done
log ""

check() { # module
  local m=$1 module want fmesh
  module=$(awk '$1 == "module" {print $2; exit}' "$m/go.mod")
  want=$repo/$m
  major=${next[$m]%%.*}
  major=${major#v}
  ((major >= 2)) && want=$want/v$major
  [[ "$module" == "$want" ]] || fail "$m/go.mod declares '$module'; ${next[$m]} needs '$want'."
  if grep -Eq '^\s*replace\b|^replace\s*\(' "$m/go.mod"; then
    fail "$m/go.mod has a replace directive."
  fi
  fmesh=$(required "$m" github.com/hovsep/fmesh)
  if [[ -n "$fmesh" ]] && { [[ "$fmesh" =~ $pseudo ]] || [[ ! "$fmesh" =~ $semver ]]; }; then
    fail "$m pins fmesh $fmesh, not a release. Pin a released fmesh first."
  fi
  (
    cd "$m"
    go mod tidy -diff
    test -z "$(gofmt -l .)" || fail "$m is not gofmt-ed."
    go test -race ./...
  )
}

tags=()
i=0
for r in "${rounds[@]}"; do
  i=$((i + 1))
  moved=()
  for m in $r; do
    pin_moves "$m" || continue
    for d in ${deps[$m]}; do
      v=$(desired "$d")
      [[ "$(required "$m" "$repo/$d")" == "$v" ]] && continue
      if $push || [[ "$v" == "${latest[$d]}" ]]; then
        (cd "$m" && go get "$repo/$d@$v" && go mod tidy)
      else
        log "Round $i: would pin $m to $d $v (not tagged yet, dry run)."
        continue 2
      fi
    done
    moved+=("$m")
  done
  if [[ ${#moved[@]} -gt 0 ]]; then
    for m in "${moved[@]}"; do git add "$m/go.mod" "$m/go.sum"; done
    git commit -q -m "Pin ${moved[*]} to the new hub module tags"
    log "Round $i: pinned ${moved[*]} ($(git rev-parse --short HEAD))."
    if $push; then git push -q origin HEAD:main; fi
  fi
  round_tags=()
  for m in $r; do
    if [[ " ${moved[*]} " != *" $m "* ]] && pin_moves "$m"; then
      log "Round $i: skipped checking $m (its pins wait for this dry run's tags)."
    else
      check "$m"
    fi
    git tag "$m/${next[$m]}"
    round_tags+=("$m/${next[$m]}")
  done
  if $push; then git push -q origin "${round_tags[@]/#/refs/tags/}"; fi
  log "Round $i: tagged ${round_tags[*]}$($push || echo ' (local only, dry run)')."
  tags+=("${round_tags[@]}")
done

printf 'tags=%s\n' "$(printf '%s\n' "${tags[@]}" | jq -Rnc '[inputs | select(length > 0)]')"

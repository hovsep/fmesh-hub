#!/usr/bin/env bash
# Builds the static coverage site, one section per module. The Coverage
# workflow of hovsep/fmesh runs it and publishes the result at
# https://hovsep.github.io/fmesh/hub/:
#   index.html               total, per-module and per-package coverage
#   coverage.svg             badge for the root README (all modules together)
#   <module>/coverage.svg    badge for the module's README
#   <module>/coverage.html   go tool cover -html output
#   <module>/coverage.out    the raw profile
#
# Usage: coverage-site.sh <output dir> [module...]
# With no modules, every directory with a tracked go.mod. Each module is tested
# from its own go.mod (GOWORK=off), as CI and its users build it.
set -euo pipefail

out=$1
shift
modules=("$@")
if [ ${#modules[@]} -eq 0 ]; then
	mapfile -t modules < <(git ls-files -- '*/go.mod' | xargs -r -n1 dirname | sort -u)
fi
root=$(pwd)
rm -rf "$out"
mkdir -p "$out"
out=$(cd "$out" && pwd)

badge() { # <percent> <file>
	local color
	if awk -v p="$1" 'BEGIN { exit !(p >= 90) }'; then color="#4c1"
	elif awk -v p="$1" 'BEGIN { exit !(p >= 80) }'; then color="#a4a61d"
	else color="#e05d44"; fi
	cat > "$2" <<SVG
<svg xmlns="http://www.w3.org/2000/svg" width="112" height="20" role="img" aria-label="coverage: $1%">
  <title>coverage: $1%</title>
  <clipPath id="r"><rect width="112" height="20" rx="3" fill="#fff"/></clipPath>
  <g clip-path="url(#r)">
    <rect width="63" height="20" fill="#555"/>
    <rect x="63" width="49" height="20" fill="${color}"/>
  </g>
  <g fill="#fff" text-anchor="middle" font-family="Verdana,Geneva,DejaVu Sans,sans-serif" font-size="11">
    <text x="31.5" y="14">coverage</text>
    <text x="87.5" y="14">$1%</text>
  </g>
</svg>
SVG
}

percent() { awk -v c="$1" -v t="$2" 'BEGIN { printf "%.1f", t ? 100 * c / t : 0 }'; }

all_covered=0
all_total=0
module_rows=""
package_rows=""
for m in "${modules[@]}"; do
	mkdir -p "$out/$m"
	profile="$out/$m/coverage.out"
	# go test prints failures on stdout: keep it, and show it when a test fails.
	if ! log=$(cd "$root/$m" && GOWORK=off go test -coverpkg=./... -coverprofile="$profile" ./... 2>&1); then
		printf '%s\n' "$log" >&2
		echo "tests failed in $m" >&2
		exit 1
	fi
	(cd "$root/$m" && GOWORK=off go tool cover -html="$profile" -o "$out/$m/coverage.html")
	path=$(cd "$root/$m" && GOWORK=off go list -m)

	# One line per package: "<package> <covered statements> <statements>".
	# -coverpkg profiles list a block once per test binary, so blocks are
	# deduped by position and count as covered if any binary covered them.
	per_package=$(awk -v mod="$path" -v name="$m" '
		NR == 1 { next }   # mode: line
		{
			split($1, pos, ":")
			pkg = pos[1]; sub(/\/[^\/]*$/, "", pkg)
			if (pkg == mod) pkg = name
			else { sub("^" mod "/", "", pkg); pkg = name "/" pkg }
			if (!($1 in stmts)) { stmts[$1] = $2; owner[$1] = pkg }
			if ($3 > 0) hit[$1] = 1
		}
		END {
			for (b in stmts) {
				total[owner[b]] += stmts[b]
				if (b in hit) covered[owner[b]] += stmts[b]
			}
			for (p in total) printf "%s %d %d\n", p, covered[p], total[p]
		}
	' "$profile" | sort)

	read -r covered total < <(awk '{ c += $2; t += $3 } END { print c + 0, t + 0 }' <<<"$per_package")
	p=$(percent "$covered" "$total")
	badge "$p" "$out/$m/coverage.svg"
	all_covered=$((all_covered + covered))
	all_total=$((all_total + total))
	module_rows+="<tr><td><code>${m}</code></td><td>${p}%</td><td>${covered} / ${total}</td><td><a href=\"${m}/coverage.html\">source</a> · <a href=\"${m}/coverage.out\">profile</a></td></tr>"$'\n'
	package_rows+=$(awk '{ printf "<tr><td><code>%s</code></td><td>%.1f%%</td><td>%d / %d</td></tr>\n", $1, $3 ? 100 * $2 / $3 : 0, $2, $3 }' <<<"$per_package")$'\n'
	echo "$m: ${p}% (${covered}/${total})"
done

total_percent=$(percent "$all_covered" "$all_total")
badge "$total_percent" "$out/coverage.svg"
commit=${GITHUB_SHA:-$(git rev-parse HEAD 2>/dev/null || echo unknown)}

cat > "$out/index.html" <<HTML
<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>fmesh-hub test coverage</title>
<style>
body { font-family: system-ui, sans-serif; max-width: 48rem; margin: 2rem auto; padding: 0 1rem; color: #222; }
table { border-collapse: collapse; width: 100%; margin-bottom: 2rem; }
td, th { text-align: left; padding: .3rem .6rem; border-bottom: 1px solid #ddd; }
</style>
</head>
<body>
<h1>fmesh-hub test coverage: ${total_percent}%</h1>
<p>${all_covered} of ${all_total} statements over ${#modules[@]} modules, each measured from its own
<code>go.mod</code> with <code>go test -coverpkg=./... ./...</code> on
<a href="https://github.com/hovsep/fmesh-hub/commit/${commit}"><code>${commit:0:12}</code></a>.
Every module has its own badge at <code>&lt;module&gt;/coverage.svg</code>.</p>
<p><a href="https://github.com/hovsep/fmesh-hub">repository</a> ·
<a href="https://hovsep.github.io/fmesh/">fmesh coverage</a></p>
<h2>Modules</h2>
<table>
<thead><tr><th>Module</th><th>Coverage</th><th>Statements</th><th>Report</th></tr></thead>
<tbody>
${module_rows}</tbody>
</table>
<h2>Packages</h2>
<table>
<thead><tr><th>Package</th><th>Coverage</th><th>Statements</th></tr></thead>
<tbody>
${package_rows}</tbody>
</table>
</body>
</html>
HTML

echo "total: ${total_percent}% (${all_covered}/${all_total})"

#!/bin/sh
# The check of the images Caravana pins (feature 065, plan D2), run weekly by
# .github/workflows/own-images.yml and runnable on any machine with Docker and jq:
#
#   go run ./tools/ownimages >own.json
#   tools/own-images-check.sh own.json report.md
#
# Each image of own.json (nomadjob.OwnImages: role, name, image, follows) is scanned with the pinned
# Grype (the entry whose role is scanner) for fixable high and critical findings. For an image with
# any, the tag it follows is resolved: when the tag now points to another digest, that digest is
# scanned too, and the report says how many of the findings it fixes.
#
# report.md is written only when some image has findings (empty otherwise), as the body of the
# workflow's issue; report.md.roles lists the roles of those images, one per line.
set -eu

list=$1
report=$2
roles=$report.roles
: >"$report"
: >"$roles"

grype=$(jq -r '.[] | select(.role == "scanner") | .image' "$list")
[ -n "$grype" ] || {
  echo "own-images-check: no scanner in $list" >&2
  exit 1
}
db=${GRYPE_DB_VOLUME:-caravana-own-images-grype}

run_grype() {
  docker run --rm -v "$db:/root/.cache/grype" "$grype" "$@"
}

# fixable <ref>: the fixable high and critical findings of ref, one per line, sorted:
# severity, package, version, fixed in, advisory (tab separated).
fixable() {
  run_grype "registry:$1" --only-fixed -o json |
    jq -r '.matches[]
      | select(.vulnerability.severity == "Critical" or .vulnerability.severity == "High")
      | [.vulnerability.severity, .artifact.name, .artifact.version,
         (.vulnerability.fix.versions | join(" or ")), .vulnerability.id] | @tsv' |
    sort -u
}

# digest_of <tag>: the digest the tag points to now, empty when it can't be read.
digest_of() {
  docker buildx imagetools inspect "$1" --format '{{json .Manifest}}' 2>/dev/null | jq -r '.digest // empty' || true
}

run_grype db update >/dev/null

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

count=$(jq 'length' "$list")
i=0
while [ "$i" -lt "$count" ]; do
  role=$(jq -r ".[$i].role" "$list")
  name=$(jq -r ".[$i].name" "$list")
  image=$(jq -r ".[$i].image" "$list")
  follows=$(jq -r ".[$i].follows // empty" "$list")
  i=$((i + 1))

  fixable "$image" >"$work/pin"
  [ -s "$work/pin" ] || continue
  echo "$role" >>"$roles"
  n=$(wc -l <"$work/pin" | tr -d ' ')

  {
    echo "### $name (\`$role\`)"
    echo
    echo "Pinned: \`$image\`, $n fixable high or critical:"
    echo
    echo "| Severity | Package | Version | Fixed in | Advisory |"
    echo "| --- | --- | --- | --- | --- |"
    sed 's/\t/ | /g; s/^/| /; s/$/ |/' "$work/pin"
    echo
  } >>"$report"

  pinned=${image#*@}
  latest=""
  [ -z "$follows" ] || latest=$(digest_of "$follows")
  if [ -z "$follows" ]; then
    echo "It follows no upstream tag: rebuild it." >>"$report"
  elif [ -z "$latest" ]; then
    echo "Upstream \`$follows\` couldn't be read." >>"$report"
  elif [ "$latest" = "$pinned" ]; then
    echo "Upstream \`$follows\` is still the pinned digest: no fix upstream yet." >>"$report"
  else
    fixable "${follows%:*}@$latest" >"$work/latest"
    # A finding is left when the newer image still has its package and advisory, whatever the version.
    cut -f 2,5 "$work/pin" >"$work/pin.keys"
    cut -f 2,5 "$work/latest" >"$work/latest.keys"
    left=$(grep -c -F -x -f "$work/latest.keys" "$work/pin.keys" || true)
    fixed=$((n - left))
    if [ "$left" -eq 0 ]; then
      echo "Upstream \`$follows\` is now \`$latest\` and fixes all $n: move the pin for the next release." >>"$report"
    else
      echo "Upstream \`$follows\` is now \`$latest\` and fixes $fixed of $n." >>"$report"
    fi
  fi
  echo >>"$report"
done

if [ -s "$report" ]; then
  {
    echo "Found by \`tools/own-images-check.sh\` with \`$grype\`, scanning \`nomadjob.OwnImages\` for fixable high and"
    echo "critical vulnerabilities. A release moves a pin in \`internal/nomadjob\` and lists the old digest in its \`Past\`."
  } >>"$report"
fi

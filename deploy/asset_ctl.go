package deploy

// Asset preflight snapshots the runtime's carried entries, then verifies the
// pinned index in that same private copy. Each runtime only supplies entries.
const assetShell = `{{define "asset_preflight"}}{{if .AssetDigest}}asset_fail() {
	printf 'Invalid bundle configuration: %s\n' "$1" >&2
	exit 1
}
asset_preflight() {
	ASSET_STAGE=$(mktemp -d)
	trap 'rm -rf "$ASSET_STAGE"' EXIT
	entries=$(asset_entries) || asset_fail 'cannot list carried entries'
	while IFS= read -r f; do
		[ "$f" != ctl ] || continue
		case "/$f/" in */../*|*/./*|*//*) asset_fail "$f" ;; esac
		[ -n "$f" ] && [ -e "$HERE/$f" ] && [ ! -L "$HERE/$f" ] || asset_fail "$f"
		dest="$ASSET_STAGE/$f"
		mkdir -p "${dest%/*}"
		cp -Rp "$HERE/$f" "$dest"
	done <<EOF_ENTRIES
$entries
EOF_ENTRIES
	(
		cd "$ASSET_STAGE" || exit 1
		[ -z "$(find . ! -type d ! -type f -print)" ] || exit 1
		[ -f "{{.AssetIndex}}" ] || exit 1
		printf '%s *./%s\n' '{{.AssetDigest}}' '{{.AssetIndex}}' | checksum_tool -c - >/dev/null || exit 1
		files=$(find . -type f -print) || exit 1
		[ "$(printf '%s\n' "$files" | wc -l)" -eq {{.AssetCount}} ] || exit 1
		checksum_tool -c "{{.AssetIndex}}" >/dev/null
	) || asset_fail 'checksum index or bundled files are missing or changed'
}{{end}}{{end}}`

// Host-specific checks and the managed-entry ledger are supplied separately.
const hostAssetShell = `{{define "host_asset_preflight"}}{{if .AssetDigest}}{{template "asset_preflight" .}}
asset_entries() { cat "$HERE/$list"; }
host_asset_preflight() {
	if [ -d "$DIR" ]; then DIR=$(cd "$DIR" && pwd -P); fi
	[ -f "$HERE/manifest.yaml" ] && [ ! -L "$HERE/manifest.yaml" ] || asset_fail 'missing manifest.yaml'
{{if .CarriedBinary}}	if [ "$HERE" != "$DIR" ]; then
		carried="$INPUT/bin/"{{.CarriedBinary}}
		[ -f "$carried" ] && [ ! -L "$carried" ] && [ -s "$carried" ] && [ -x "$carried" ] || asset_fail 'missing or invalid carried executable'
	fi
{{end}}	asset_preflight
}{{end}}{{end}}`

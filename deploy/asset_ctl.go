package deploy

// The build pins the index rather than placing a second copy of its file
// digests in ctl. Preflight verifies the private copy used by copy_in.
const assetShell = `{{define "asset_preflight"}}{{if .AssetDigest}}asset_fail() {
	printf 'Invalid bundle configuration: %s\n' "$1" >&2
	exit 1
}
checksum_tool() { {{.ChecksumTool}} "$@"; }
asset_preflight() {
	if [ -d "$DIR" ]; then DIR=$(cd "$DIR" && pwd -P); fi
	[ -f "$HERE/manifest.yaml" ] && [ ! -L "$HERE/manifest.yaml" ] || asset_fail 'missing manifest.yaml'
{{if .CarriedBinary}}	if [ "$HERE" != "$DIR" ]; then
		carried="$INPUT/bin/"{{.CarriedBinary}}
		[ -f "$carried" ] && [ ! -L "$carried" ] && [ -s "$carried" ] && [ -x "$carried" ] || asset_fail 'missing or invalid carried executable'
	fi
{{end}}	ASSET_STAGE=$(mktemp -d)
	trap 'rm -rf "$ASSET_STAGE"' EXIT
	while IFS= read -r f; do
		[ "$f" != ctl ] || continue
		[ -f "$HERE/$f" ] || asset_fail "$f"
		dest="$ASSET_STAGE/$f"
		mkdir -p "${dest%/*}"
		cp -p "$HERE/$f" "$dest"
	done <"$HERE/$list"
	(
		cd "$ASSET_STAGE" || exit 1
		[ -f "{{.AssetIndex}}" ] || exit 1
		printf '%s *./%s\n' '{{.AssetDigest}}' '{{.AssetIndex}}' | checksum_tool -c - >/dev/null || exit 1
		files=$(find . -type f -print) || exit 1
		[ "$(printf '%s\n' "$files" | wc -l)" -eq {{.AssetCount}} ] || exit 1
		checksum_tool -c "{{.AssetIndex}}" >/dev/null
	) || asset_fail 'checksum index or bundled files are missing or changed'
}{{end}}{{end}}`

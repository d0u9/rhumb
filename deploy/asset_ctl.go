package deploy

// The build pins the index rather than placing a second copy of its file
// digests in ctl. Preflight verifies the private copy used by copy_in.
const assetShell = `{{define "asset_preflight"}}{{if .AssetDigest}}asset_fail() {
	printf 'Invalid bundle configuration: %s\n' "$1" >&2
	exit 1
}
checksum_tool() { {{.ChecksumTool}} "$@"; }
asset_shape() (
	cd "$1" || exit 1
	unexpected=$(find . ! -type d ! -type f -print) || exit 1
	[ -z "$unexpected" ]
)
asset_preflight() {
	if [ -d "$DIR" ]; then DIR=$(cd "$DIR" && pwd -P); fi
	[ -f "$HERE/manifest.yaml" ] && [ ! -L "$HERE/manifest.yaml" ] || asset_fail 'missing manifest.yaml'
	[ -d "$HERE/conf" ] && [ ! -L "$HERE/conf" ] && asset_shape "$HERE/conf" || asset_fail 'conf/ must contain regular files and directories'
{{if .CarriedBinary}}	if [ "$HERE" != "$DIR" ]; then
		carried="$HERE/bin/"{{.CarriedBinary}}
		[ -f "$carried" ] && [ ! -L "$carried" ] && [ -s "$carried" ] && [ -x "$carried" ] || asset_fail 'missing or invalid carried executable'
	fi
{{end}}	ASSET_STAGE=$(mktemp -d)
	trap 'rm -rf "$ASSET_STAGE"' EXIT
	cp -pPR "$HERE/conf" "$ASSET_STAGE/conf"
	asset_shape "$ASSET_STAGE/conf" || asset_fail 'staged conf/ contains links or special files'
	(
		cd "$ASSET_STAGE/conf" || exit 1
		[ -f "{{.AssetIndex}}" ] || exit 1
		printf '%s *./%s\n' '{{.AssetDigest}}' '{{.AssetIndex}}' | checksum_tool -c - >/dev/null || exit 1
		files=$(find . -type f -print) || exit 1
		[ "$(printf '%s\n' "$files" | wc -l)" -eq {{.AssetCount}} ] || exit 1
		checksum_tool -c "{{.AssetIndex}}" >/dev/null
	) || asset_fail 'checksum index or bundled files are missing or changed'
}{{end}}{{end}}`

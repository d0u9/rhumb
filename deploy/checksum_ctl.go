package deploy

// checksumShell selects the available SHA-256 command for every ctl.
const checksumShell = `{{define "checksum_tool"}}checksum_tool() {
	if command -v sha256sum >/dev/null 2>&1; then sha256sum "$@"; else shasum -a 256 "$@"; fi
}
{{end}}`

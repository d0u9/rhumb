package deploy

// askShell defines ask QUESTION, the one place a ctl reads an answer. Only an
// explicit yes succeeds.
const askShell = `ask() {
	printf '%s [y/N] ' "$1" >&2
	IFS= read -r answer || return 1
	case "$answer" in y|Y|yes|Yes|YES) ;; *) return 1 ;; esac
}
`

// optionShell reads the options every ctl shares, wherever they stand after
// the verb. --yes answers each question ctl asks, except those that can lose
// data, which have an option each. It chooses nothing, so deleting data still
// takes --purge and a newer image still takes --pull.
// Each variable starts empty, so the environment cannot approve anything.
const optionShell = `{{define "options"}}ACCEPT= EMPTY= TAKEOVER= PULL= PURGE= YES=
for arg in "$@"; do
	case $arg in
	--accept-external-storage) ACCEPT=$arg ;;
	--accept-empty-data) EMPTY=$arg ;;
	--accept-takeover) TAKEOVER=$arg ;;
	--pull) PULL=$arg ;;
	--purge) PURGE=$arg ;;
	--yes | -y) YES=$arg ACCEPT=--accept-external-storage ;;
	esac
done
` + askShell + `{{end}}`

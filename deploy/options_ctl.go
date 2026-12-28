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
// Anything else after the verb is refused before ctl does a thing: a misspelt
// option, or one the verb has no use for, would otherwise let the command run as if
// it had been heeded. Before this, each ctl says what its verbs take:
//
//	takes VERB OPTION  succeeds for an option other than --yes that VERB heeds
//	OWN_ARGUMENTS      the verbs that read every argument themselves, --help too
//
// What follows logs, which every ctl has, log_options reads.
const optionShell = `{{define "options"}}# print_help prints the first lines of this file, up to the second empty comment.
print_help() { sed -n '2p; 3,/^#$/p' "$0" | sed 's/^# \{0,1\}//'; }
# own_arguments VERB says whether VERB reads its arguments itself.
own_arguments() { case " $OWN_ARGUMENTS " in *" $1 "*) ;; *) return 1 ;; esac; }
ACCEPT= EMPTY= TAKEOVER= PULL= PURGE= YES=
for arg in "$@"; do
	if [ "$arg" = "$1" ] || own_arguments "$1"; then continue; fi
	case $arg in
	-h | --help) print_help; exit 0 ;;
	--yes | -y) YES=$arg ACCEPT=--accept-external-storage; continue ;;
	esac
	[ "$1" != logs ] || continue
	if ! takes "$1" "$arg"; then
		printf 'ctl %s does not take %s. Nothing was changed. ./ctl --help says what there is.\n' "$1" "$arg" >&2
		exit 2
	fi
	case $arg in
	--accept-external-storage) ACCEPT=$arg ;;
	--accept-empty-data) EMPTY=$arg ;;
	--accept-takeover) TAKEOVER=$arg ;;
	--pull) PULL=$arg ;;
	--purge) PURGE=$arg ;;
	esac
done
case ${1:-} in -h | --help) print_help; exit 0 ;; esac
` + removedShell + askShell + lossShell + `{{end}}`

// lossShell stops what can lose data, which --yes does not approve.
const lossShell = `# accept_loss OPTION VALUE asks about something that can lose data. --yes does
# not answer it: a script would then start a program empty on the day its data
# disk is not mounted.
accept_loss() {
	[ -z "$2" ] || return 0
	if [ -n "$YES" ] || [ ! -t 0 ]; then
		echo "Stopped. If this is intended, approve it with $1; --yes does not." >&2
		exit 1
	fi
	ask 'Continue?' || exit 1
}
# review_takeover stops before an install replaces another instance in DIR. One
# still registered would go on running from the files of the new one, so it is
# uninstalled first, which keeps its data. registered LABEL is the manager's.
review_takeover() {
	[ -f "$DIR/ctl" ] || return 0
	holder=$(sed -n '2s/^# ctl for \([^ ]*\).*/\1/p' "$DIR/ctl")
	[ "$holder" != '{{.M.Node}}/{{.M.Instance}}' ] || return 0
	printf 'Install takes over the directory of another instance: %s\n' "$holder" >&2
	if registered "$(sed -n 's/^LABEL=//p' "$DIR/ctl" | head -n 1)"; then
		printf 'It is still registered here. Run ./ctl uninstall in host directory %s first; it keeps the data.\n' "$DIR" >&2
		exit 1
	fi
	accept_loss --accept-takeover "$TAKEOVER"
}
`

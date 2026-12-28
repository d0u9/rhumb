package deploy

import (
	"github.com/d0u9/rhumb/bundle"
)

// callerShell is who has ctl run as root, and how ctl runs something as a person
// again. Nothing else asks for either.
const callerShell = `{{define "caller"}}# CALLER is the user who had a program such as sudo or doas run ctl as root, with
# CALLER_UID and CALLER_GID. All are empty when nobody did, it does not say, or that
# user is root too.
CALLER= CALLER_UID= CALLER_GID=
if [ "$(id -u)" = 0 ]; then
	if [ -n "${SUDO_USER:-}" ]; then
		CALLER=$SUDO_USER CALLER_UID=${SUDO_UID:-$(id -u "$SUDO_USER")} CALLER_GID=${SUDO_GID:-$(id -g "$SUDO_USER")}
	elif [ -n "${DOAS_USER:-}" ]; then
		CALLER=$DOAS_USER CALLER_UID=$(id -u "$DOAS_USER") CALLER_GID=$(id -g "$DOAS_USER")
	fi
	if [ "$CALLER_UID" = 0 ]; then CALLER= CALLER_UID= CALLER_GID=; fi
fi
# quoted TEXT prints TEXT as one word of a shell, whatever is in it.
quoted() {
	text=$(printf '%s.' "$1" | sed "s/'/'\\\\''/g")
	printf "'%s'" "${text%.}"
}
# become USER COMMAND [ARGS] has root run it as USER, with that user's home.
become() {
	person=$1
	shift
	if command -v sudo >/dev/null 2>&1; then
		sudo -H -u "$person" -- "$@"
		return
	fi
	# su hands one string to a shell, so each word is quoted.
	words=
	for word; do words="$words $(quoted "$word")"; done
	su -s /bin/sh "$person" -c "$words"
}
{{end}}{{define "account"}}# refuse_account stops an install before anything changes when the user the service is
# to run as is not the one the node's file describes. ctl creates no user.
refuse_account() {
	echo "The service runs as the account "{{.Owner}}" of its node: $1. Nothing was changed." >&2
	exit 1
}
check_user() {
	user=$(id -u {{.Owner}} 2>/dev/null) || refuse_account 'this machine has no such user; create it with the uid {{.RunsAs.UID}}'
	[ "$user" = {{.RunsAs.UID}} ] || refuse_account "it has the uid $user here, and the node's file says {{.RunsAs.UID}}"
	group=$(id -g {{.Owner}})
	[ "$group" = {{.RunsAs.GID}} ] || refuse_account "its primary group has the gid $group here, and the node's file says {{.RunsAs.GID}}"
}{{end}}`

// addAccount gives h what the shell of the account a host program runs as reads.
func addAccount(h hostCtl) {
	m := h["M"].(bundle.Manifest)
	h["RunsAs"] = m.Accounts[m.Account]
	h["Owner"], h["OwnerGroup"] = shQuote(m.Account), shQuote(m.Accounts[m.Account].Group)
}

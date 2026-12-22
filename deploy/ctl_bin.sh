# bin manages the program file; it knows nothing about the service. It has
# three slots: next is downloaded, current is in use, previous is what current
# replaced. A slot counts only while its file matches the SHA-256 in its record.
bin_die() {
	printf '%s; the program in use is unchanged\n' "$1" >&2
	exit 1
}
bin_path() { if [ "$1" = current ]; then echo "$TARGET"; else echo "$BIN_STORE/$1"; fi; }
bin_field() { sed -n "s/^$2 //p" "$BIN_STORE/$1.record"; }
bin_valid() { program_matches "$(bin_path "$1")" "$BIN_STORE/$1.record"; }
bin_declared() {
	bin_valid "$1" && [ "$(bin_field "$1" source)" = "$BIN_URL" ] || return 1
	[ "$BIN_VERSION" = latest ] || [ "$(bin_field "$1" version)" = "$BIN_VERSION" ]
}
bin_record() { printf 'version %s\nsource %s\nsha256 %s\n' "$1" "$2" "$(program_digest "$3")"; }

# bin_finish completes a replacement: the old program becomes previous, then
# the new record is committed. The next command finishes an interrupted one.
bin_finish() {
	program_matches "$TARGET" "$BIN_STORE/incoming.record" || return 0
	for f in "" .record; do
		[ ! -e "$BIN_STORE/outgoing$f" ] || mv -f "$BIN_STORE/outgoing$f" "$BIN_STORE/previous$f"
	done
	rm -f "$BIN_STORE/next" "$BIN_STORE/next.record"
	mv -f "$BIN_STORE/incoming.record" "$BIN_STORE/current.record"
}

# bin_put FILE RECORD SLOT changes the slot only once its copy is complete.
bin_put() {
	cp -p "$1" "$BIN_STORE/$3.part"
	mv -f "$BIN_STORE/$3.part" "$BIN_STORE/$3"
	cp "$2" "$BIN_STORE/$3.part"
	mv -f "$BIN_STORE/$3.part" "$BIN_STORE/$3.record"
}

bin_curl() { curl -fsSL --connect-timeout 15 --speed-limit 1024 --speed-time 30 --retry 2 "$@"; }
bin_fill() { printf %s "$1" | sed "s|{version}|$version|g"; }

# bin_lookup sets version to the declared one, looking latest up.
bin_lookup() {
	version=$BIN_VERSION
	[ "$version" = latest ] || return 0
	tag=$(bin_curl "$BIN_LATEST" | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' | head -n 1)
	prefix=${BIN_TAG%%"{version}"*} suffix=${BIN_TAG#*"{version}"}
	version=${tag#"$prefix"}
	version=${version%"$suffix"}
	[ "$tag" = "$prefix$version$suffix" ] || version=
	# The version becomes part of an address and of a path.
	case $version in '' | *[!A-Za-z0-9._+-]*) bin_die "cannot look up the latest version of $NAME" ;; esac
}

# bin_download fills next and touches nothing in use.
bin_download() {
	command -v curl >/dev/null 2>&1 || bin_die "downloading $NAME needs curl"
	bin_lookup
	BINARY_TMP=$(mktemp -d)
	file="$BINARY_TMP/archive"
	echo "downloading $NAME $version"
	bin_curl "$(bin_fill "$BIN_URL")" -o "$file" || bin_die "downloading $NAME $version failed"
	if [ -n "$BIN_MEMBER" ]; then
		member=$(bin_fill "$BIN_MEMBER")
		mkdir "$BINARY_TMP/out"
		tar -xf "$file" -C "$BINARY_TMP/out" "$member" || bin_die "the archive of $NAME $version holds no $member"
		file="$BINARY_TMP/out/$member"
	fi
	[ -f "$file" ] && [ ! -L "$file" ] && [ -s "$file" ] || bin_die "the download of $NAME $version is not a program"
	chmod 755 "$file"
	bin_record "$version" "$BIN_URL" "$file" >"$BINARY_TMP/record"
	bin_put "$file" "$BINARY_TMP/record" next
}

# bin_select sets SLOT to the one install uses. The network comes last.
bin_select() {
	for SLOT in next current previous; do
		if bin_declared "$SLOT"; then return; fi
	done
	bin_download
	SLOT=next
}

# bin_prepare SLOT makes a slot the PAYLOAD that stage_binary and
# publish_binary put in use, and keeps a copy of the program it replaces.
bin_prepare() {
	echo "$NAME $(bin_field "$1" version)"
	[ "$1" != current ] || return 0
	rm -f "$BIN_STORE/outgoing" "$BIN_STORE/outgoing.record" "$BIN_STORE/incoming.record"
	if program_matches "$TARGET" "$BIN_STORE/$1.record"; then
		cp "$BIN_STORE/$1.record" "$BIN_STORE/incoming.record"
		bin_finish
		return
	fi
	if bin_valid current; then
		bin_put "$TARGET" "$BIN_STORE/current.record" outgoing
	elif [ -f "$TARGET" ]; then
		# An earlier bundle carried this one, without a record.
		bin_record unknown unknown "$TARGET" >"$BIN_STORE/unknown.record"
		bin_put "$TARGET" "$BIN_STORE/unknown.record" outgoing
		rm -f "$BIN_STORE/unknown.record"
	fi
	PAYLOAD="$BIN_STORE/$1"
	cp "$BIN_STORE/$1.record" "$BIN_STORE/incoming.record"
}

package deploy

// osReleaseFiles are where os-release(5) says a Linux distribution names itself.
const osReleaseFiles = "/etc/os-release /usr/lib/os-release"

// distributionShell sets distribution, release and like to what the machine's system
// calls itself, its release, and the distributions it is made from. All are empty where
// nothing says.
const distributionShell = ` distribution= release= like=
 for file in ` + osReleaseFiles + `; do
  [ -r "$file" ] || continue
  os_field() { (ID= VERSION_ID= ID_LIKE=; . "$file" && eval "printf '%s' \"\$$1\""); }
  distribution=$(os_field ID) release=$(os_field VERSION_ID) like=$(os_field ID_LIKE)
  break
 done
`

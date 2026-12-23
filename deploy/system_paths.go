package deploy

// systemPathShell knows the links a system itself has where ctl refuses any
// other: on macOS /var is a link to /private/var.
const systemPathShell = `{{define "system_link"}}system_link() { [ "$1" = /var ] && [ "$1" -ef /private/var ]; }
{{end}}`

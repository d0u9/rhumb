// Package deploy turns one exported instance into a bundle a machine can
// install: the program, its configuration, and a ctl script that registers
// it with the machine's service manager.
//
// Host managers keep their refusals, control scripts and native definitions
// in their own files. Shared host data and shell blocks live in host.go.
// Build, Describe and garbage collection compose these through generic
// code. Add a manager = a new file + one line in hostManagers and its name in
// package platform.
//
// It reads the export's manifest.yaml through package bundle. The manifest
// is the whole contract between the generator
// and this package, so a deployment never interprets the inventory. A test
// holds the import boundary.
package deploy

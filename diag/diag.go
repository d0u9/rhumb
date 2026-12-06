// Package diag defines the one record a problem with a generator root is
// reported as, whichever stage finds it. It imports nothing, so every
// package that reports problems can share it.
package diag

// Kind says which stage found a problem.
type Kind int

const (
	// File is a file that would not parse.
	File Kind = iota
	// Host is a hosts.yaml endpoint that does not resolve.
	Host
	// Reference is a reference resolve could not follow.
	Reference
)

// Problem is one diagnostic. File is the path relative to the root it was
// found in, empty for a problem that spans files. Message is the whole
// diagnostic.
type Problem struct {
	File    string
	Message string
	Kind    Kind
}

// Error is the message: a problem reads as one line wherever it is printed.
func (p Problem) Error() string { return p.Message }

// Package diag defines the one record a problem with a generator root is
// reported as, whichever stage finds it. It imports no package of rhumb's,
// so every package that reports problems can share it.
package diag

import (
	"errors"
	"io/fs"
)

// Kind says which stage found a problem.
type Kind int

const (
	// File is a file that would not parse.
	File Kind = iota
	// Host is a hosts.yaml endpoint that does not resolve.
	Host
	// Reference is a reference resolve could not follow.
	Reference
	// Template is a template that will not parse, or that calls or shares a
	// define wrongly.
	Template
	// Output is an instance's outputs that cannot all be written: a values
	// mapping each reads that is no mapping, a key that is no file name, or
	// outputs landing on one another.
	Output
)

// Problem is one diagnostic. File is the path relative to the root it was
// found in, empty for a problem that spans files. Message is the whole
// diagnostic.
type Problem struct {
	File    string
	Message string
	Kind    Kind
}

// FileProblem is a problem with one file, its message the file, relative
// to the root, then the cause: a file is named once, the same way wherever
// it is reported.
func FileProblem(file, cause string) Problem {
	return Problem{File: file, Message: file + ": " + cause, Kind: File}
}

// TemplateProblem is a problem with a template file, at position — line, or
// line:column — when it has one.
func TemplateProblem(file, position, cause string) Problem {
	at := file
	if position != "" {
		at += ":" + position
	}
	return Problem{File: file, Message: at + ": " + cause, Kind: Template}
}

// OutputProblem is a problem with what an instance writes, named by the
// file the instance is declared in, when it has one.
func OutputProblem(file, cause string) Problem {
	if file == "" {
		return Problem{Message: cause, Kind: Output}
	}
	return Problem{File: file, Message: file + ": " + cause, Kind: Output}
}

// Error is the message: a problem reads as one line wherever it is printed.
func (p Problem) Error() string { return p.Message }

// ReadFailure is why a file or directory would not read, without its path:
// a problem names its file once, relative to the root, and the path an
// error from os carries is the absolute one.
func ReadFailure(err error) string {
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		return pathErr.Op + ": " + pathErr.Err.Error()
	}
	return err.Error()
}

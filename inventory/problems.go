package inventory

import "strings"

// ProblemKind distinguishes parser diagnostics from host resolution diagnostics.
type ProblemKind int

const (
	FileProblem ProblemKind = iota
	HostProblem
)

// Problem is a load diagnostic. File is relative to the root and can be
// empty for a problem that spans files. Message is the full diagnostic.
type Problem struct {
	File    string
	Message string
	Kind    ProblemKind
}

func (r *Root) addFileProblem(file, message string) {
	if message != "" {
		r.Problems = append(r.Problems, Problem{File: file, Message: file + ": " + message})
	}
}

// ParseProblem returns the parser's diagnostic for file, without its
// filename prefix. It is empty for files that parsed or were absent.
func (r *Root) ParseProblem(file string) string {
	for _, problem := range r.Problems {
		if problem.Kind == FileProblem && problem.File == file {
			return strings.TrimPrefix(problem.Message, file+": ")
		}
	}
	return ""
}

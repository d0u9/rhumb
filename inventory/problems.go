package inventory

import (
	"slices"

	"github.com/d0u9/rhumb/diag"
)

func (r *Root) addFileProblem(file, message string) {
	if message != "" {
		r.Problems = append(r.Problems, diag.Problem{File: file, Message: file + ": " + message, Kind: diag.File})
	}
}

// Unreadable is every table file that will not parse. Resolving or deriving
// from the tables that are left would report what is missing as errors of
// its own, so a root with any of these stops at them.
func (r *Root) Unreadable() []diag.Problem {
	var out []diag.Problem
	for _, problem := range r.Problems {
		if problem.Kind == diag.File && slices.Contains(TableFiles, problem.File) {
			out = append(out, problem)
		}
	}
	return out
}

// NameProblems is every hosts.yaml endpoint that does not resolve: what
// makes the name tables untrustworthy once both files parse.
func (r *Root) NameProblems() []string {
	var out []string
	for _, problem := range r.Problems {
		if problem.Kind == diag.Host {
			out = append(out, problem.Message)
		}
	}
	return out
}

package inventory

import (
	"strings"

	"github.com/d0u9/rhumb/diag"
)

func (r *Root) addFileProblem(file, message string) {
	if message != "" {
		r.Problems = append(r.Problems, diag.Problem{File: file, Message: file + ": " + message, Kind: diag.File})
	}
}

// ParseProblem returns the parser's diagnostic for file, without its
// filename prefix. It is empty for files that parsed or were absent.
func (r *Root) ParseProblem(file string) string {
	for _, problem := range r.Problems {
		if problem.Kind == diag.File && problem.File == file {
			return strings.TrimPrefix(problem.Message, file+": ")
		}
	}
	return ""
}

// NameProblems is everything that makes the name tables untrustworthy: each
// hosts.yaml endpoint that does not resolve, then hosts.yaml or names.yaml
// failing to parse.
func (r *Root) NameProblems() []string {
	var out []string
	for _, problem := range r.Problems {
		if problem.Kind == diag.Host {
			out = append(out, problem.Message)
		}
	}
	for _, file := range []string{HostsFilename, NamesFilename} {
		if problem := r.ParseProblem(file); problem != "" {
			out = append(out, problem)
		}
	}
	return out
}

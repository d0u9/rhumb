// This file is `rhumb check`: inventory problems written to stdout.
// A front end can show the same problems interactively.
package cli

import (
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/target"
	"github.com/d0u9/rhumb/validate"
)

// ErrProblems is returned when the report found something. The report itself
// is already written, so the error carries a count rather than a message a
// caller would print a second time.
type ErrProblems struct{ Count int }

func (e ErrProblems) Error() string {
	return fmt.Sprintf("%s found", plural(e.Count, "problem"))
}

// checkCommand runs every check the inventory has and writes what failed.
// It lists broken files rather than dropping them, checks validation rules,
// and compares the secrets store against the paths the inventory implies.
//
// It writes nothing on success beyond one line, because a report that prints
// the whole inventory when the inventory is fine is a report nobody reads
// the top of.
func checkCommand(_ io.Reader, out io.Writer, _ io.Writer, _ []string, _ Flags, global Settings) error {
	l, err := Load(global)
	if unreadable, ok := errors.AsType[engine.Unreadable](err); ok {
		return writeProblems(out, unreadable.Problems)
	}
	if err != nil {
		return err
	}

	input := engine.CheckInputWithSecrets(l, global.Secrets)
	input.LoadProblems = slices.Concat(input.LoadProblems, l.ArtifactProblems(global.Root, global.Secrets))
	problems := validate.Check(input)

	if len(problems) == 0 {
		fmt.Fprintf(out, "%s, %s, %s: no problem found\n",
			plural(len(l.Inv.Nodes), "node"),
			plural(len(l.Inv.Users), "user"),
			plural(len(l.Manifests), "service"))
		return nil
	}

	return writeProblems(out, problems)
}

// writeProblems writes one problem a line. The count is the error's own
// message: printing it here as well would put the same line on stdout and
// on stderr.
func writeProblems[P error](out io.Writer, problems []P) error {
	for _, p := range problems {
		fmt.Fprintln(out, p.Error())
	}
	return ErrProblems{Count: len(problems)}
}

// targetsCommand lists every target the generator root holds, grouped by
// node, which is what docs/export.md#targets-and-selectors calls
// for: a way to see what the root holds, and what a selector would match,
// without rendering anything.
func targetsCommand(_ io.Reader, out io.Writer, _ io.Writer, _ []string, _ Flags, global Settings) error {
	l, err := Load(global)
	if err != nil {
		return err
	}

	groups := buildTree(target.List(l.Resolved, l.Derived))
	for _, g := range groups {
		what := ""
		if g.user {
			what = " (unmanaged user)"
		}
		fmt.Fprintf(out, "%s%s\n", g.key, what)
		if g.broken != "" {
			fmt.Fprintf(out, "  broken: %s\n", g.broken)
			continue
		}
		var rows [][]string
		for _, inst := range g.instances {
			detail := inst.detail
			if inst.broken != "" {
				detail = "broken: " + inst.broken
			}
			rows = append(rows, []string{inst.name, detail})
		}
		for _, row := range columns(rows) {
			fmt.Fprintf(out, "  %s\n", row)
		}
	}
	return nil
}

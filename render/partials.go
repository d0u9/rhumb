package render

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"text/template"
	"text/template/parse"

	"github.com/d0u9/rhumb/diag"
)

// Source is one template file of a service: the name errors and references
// give it, and its text.
type Source struct {
	Name string
	Text string
}

// Partials is a service's shared defines, parsed once and added to every
// template of that service. The zero value holds none. See
// docs/export.md#shared-defines.
type Partials struct {
	trees map[string]*parse.Tree
	// files is the partial each define is declared in, by define name.
	files map[string]string
}

// add parses one partial into p, refusing one that writes anything outside
// a define and a define another partial declares.
func (p Partials) add(s Source) error {
	t, err := newTemplate(s.Name, nil, Input{}).Parse(s.Text)
	if err != nil {
		return err
	}
	if t.Tree != nil && !parse.IsEmptyTree(t.Tree.Root) {
		return errors.New("writes output outside a define; a partial holds defines only")
	}
	for _, d := range t.Templates() {
		name := d.Name()
		if name == s.Name {
			continue
		}
		if other, ok := p.files[name]; ok {
			return fmt.Errorf("define %q is also in %s", name, other)
		}
		p.trees[name], p.files[name] = d.Tree, s.Name
	}
	return nil
}

// ParseService parses a service's partials and checks them with its own
// templates, the one place both are judged. It returns the partials every
// render of the service adds, and everything wrong: a partial or template
// that will not parse, a partial writing outside a define, a define
// declared twice, a call naming no define, an include whose name is not
// written out, and a partial define no template reaches. A template given
// no partials — a deployment's, an export's — is checked the same way. The
// partials are for rendering only when there are no problems.
func ParseService(partials, templates []Source) (Partials, []diag.Problem) {
	var out []diag.Problem
	p := Partials{trees: map[string]*parse.Tree{}, files: map[string]string{}}
	for _, s := range partials {
		if err := p.add(s); err != nil {
			out = append(out, templateProblem(s.Name, err))
		}
	}
	if len(out) == 0 {
		out = p.check(templates)
	}
	return p, out
}

// check is what is wrong with templates given p: each template parsed with
// p added, its calls followed, and then every define of p none reached.
func (p Partials) check(templates []Source) []diag.Problem {
	var out []diag.Problem
	reached := map[string]bool{}
	for _, s := range templates {
		t := newTemplate(s.Name, nil, Input{})
		if err := parseWith(t, s.Text, p); err != nil {
			out = append(out, templateProblem(s.Name, err))
			continue
		}
		out = append(out, p.reach(t, s.Name, reached)...)
	}
	if len(out) != 0 {
		// A template that will not parse may be the one reaching a
		// partial, so what is unreached is not yet known.
		return out
	}
	for _, name := range slices.Sorted(maps.Keys(p.files)) {
		if !reached[name] {
			out = append(out, diag.TemplateProblem(p.files[name], "", fmt.Sprintf("define %q is reached from no template", name)))
		}
	}
	return out
}

// templateProblem is err as a problem of file. A parse failure names the
// file and line itself, after text/template's prefix; they become the
// problem's own, so the file is named once.
func templateProblem(file string, err error) diag.Problem {
	position, cause := "", err.Error()
	if rest, ok := strings.CutPrefix(cause, "template: "+file+":"); ok {
		if line, message, ok := strings.Cut(rest, ": "); ok {
			position, cause = line, message
		}
	}
	return diag.TemplateProblem(file, position, cause)
}

// reach follows the calls of template t, declared in file, into the
// partials it reaches, marking each in reached. A partial is followed once,
// from the first template reaching it. A call naming no define t holds, or
// an include whose name is not a literal, is a problem of the file it is
// written in.
func (p Partials) reach(t *template.Template, file string, reached map[string]bool) []diag.Problem {
	type work struct {
		file string
		tree *parse.Tree
	}
	var queue []work
	for _, d := range t.Templates() {
		if _, partial := p.files[d.Name()]; !partial && d.Tree != nil {
			queue = append(queue, work{file, d.Tree})
		}
	}
	var out []diag.Problem
	for len(queue) != 0 {
		w := queue[0]
		queue = queue[1:]
		found, unnamed := calls(w.tree)
		for _, position := range unnamed {
			out = append(out, diag.TemplateProblem(w.file, position, "include names its define with a literal string"))
		}
		for _, c := range found {
			if t.Lookup(c.name) == nil {
				out = append(out, diag.TemplateProblem(w.file, c.position, fmt.Sprintf("calls %q, which no define names", c.name)))
				continue
			}
			if partial, ok := p.files[c.name]; ok && !reached[c.name] {
				reached[c.name] = true
				queue = append(queue, work{partial, p.trees[c.name]})
			}
		}
	}
	return out
}

// call is one define a template names, and where: line:column.
type call struct{ name, position string }

// calls is every define tree names — each {{ template "x" }} and each
// include "x" — and where each include is whose name is not a literal
// string, which no check could follow, as it could not for template.
func calls(tree *parse.Tree) (found []call, unnamed []string) {
	position := func(n parse.Node) string {
		at, _ := tree.ErrorContext(n)
		return strings.TrimPrefix(at, tree.ParseName+":")
	}
	var walk func(parse.Node)
	walk = func(node parse.Node) {
		switch n := node.(type) {
		case *parse.ListNode:
			if n != nil {
				for _, child := range n.Nodes {
					walk(child)
				}
			}
		case *parse.ActionNode:
			walk(n.Pipe)
		case *parse.PipeNode:
			if n != nil {
				for _, cmd := range n.Cmds {
					walk(cmd)
				}
			}
		case *parse.CommandNode:
			if name, include, literal := includeCall(n); literal {
				found = append(found, call{name, position(n)})
			} else if include {
				unnamed = append(unnamed, position(n))
			}
			for _, arg := range n.Args {
				walk(arg)
			}
		case *parse.ChainNode:
			walk(n.Node)
		case *parse.TemplateNode:
			found = append(found, call{n.Name, position(n)})
			walk(n.Pipe)
		case *parse.IfNode:
			walkBranch(walk, &n.BranchNode)
		case *parse.RangeNode:
			walkBranch(walk, &n.BranchNode)
		case *parse.WithNode:
			walkBranch(walk, &n.BranchNode)
		}
	}
	walk(tree.Root)
	return found, unnamed
}

func walkBranch(walk func(parse.Node), b *parse.BranchNode) {
	walk(b.Pipe)
	walk(b.List)
	walk(b.ElseList)
}

// includeCall reports whether n calls include, and the define it names
// when that is written as a literal string.
func includeCall(n *parse.CommandNode) (name string, include, literal bool) {
	if id, ok := n.Args[0].(*parse.IdentifierNode); !ok || id.Ident != "include" {
		return "", false, false
	}
	if len(n.Args) < 2 {
		return "", true, false
	}
	s, ok := n.Args[1].(*parse.StringNode)
	if !ok {
		return "", true, false
	}
	return s.Text, true, true
}

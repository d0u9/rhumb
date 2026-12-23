// This file is `rhumb export`: exporting targets chosen by a selector,
// which makes an export repeatable. See
// docs/export.md#targets-and-selectors.
package cli

import (
	"bufio"
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/target"
)

// stdoutDest is what --to reads as "write it to stdout" rather than as a
// directory name. A single hyphen is the spelling every other tool uses for
// it, and a directory called `-` is not a thing anyone means.
const stdoutDest = "-"

// exportCommand runs `rhumb export <selector>... [--to dir | --zip file]`.
//
// Everything it writes is plaintext: the same material the secrets store
// holds, in the form a server reads it. So it says what it is about to write
// and where, and asks — unless --yes, which is what a script uses.
func exportCommand(in io.Reader, out, errOut io.Writer, args []string, flags Flags, global Settings) error {
	l, err := LoadValid(global)
	if err != nil {
		return err
	}
	r := engine.Renderer{Data: l, RootPath: global.Root, Secrets: engine.SecretsAt(global.Secrets)}

	instances, err := SelectTargets(&r, strings.Join(args, " "))
	if err != nil {
		return err
	}

	destDir, zipPath, format := flags.Path("to"), flags.Path("zip"), flags.String("format")
	if destDir == stdoutDest {
		return exportToStdout(r, out, errOut, instances, zipPath, format, flags.Bool("overwrite"))
	}
	switch {
	case format != "":
		return errors.New("--format writes one document to stdout; it needs --to -")
	case destDir != "" && zipPath != "":
		return errors.New("--to and --zip are two destinations; give one")
	case destDir == "" && zipPath == "":
		if dir := global.ExportDir; dir != "" {
			destDir = dir
			break
		}
		return errors.New("no destination: give --to <dir> or --zip <file>")
	}

	// Render everything before writing anything, so the plan named below is
	// the plan carried out, and a failure leaves nothing behind.
	files, err := r.ExportFiles(instances)
	if err != nil {
		return err
	}

	return confirmExport(in, out, files, destDir, zipPath, flags, global, "These are plaintext, with every credential in them.")
}

func confirmExport(in io.Reader, out io.Writer, files []engine.File, destDir, zipPath string, flags Flags, settings Settings, warning string) error {
	where := cmp.Or(zipPath, destDir)
	target, err := settings.Target(where, flags.String("to") != "" || zipPath != "")
	if err != nil {
		return err
	}
	defer target.Close()
	existing, err := printExportPlan(out, files, destDir, zipPath, target)
	if err != nil {
		return err
	}
	if warning != "" {
		fmt.Fprintln(out, "\n"+warning)
	}

	overwrite := flags.Bool("overwrite")
	if len(existing) > 0 && !overwrite {
		// --yes answers a question; it does not decide that replacing a file
		// already on disk is what was meant. A script says --overwrite.
		if flags.Bool("yes") {
			return fmt.Errorf("%s already %s; pass --overwrite to replace %s",
				plural(len(existing), "file"), exists(len(existing)), them(len(existing)))
		}
		ok, err := Confirm(in, out, fmt.Sprintf("%s already %s. Overwrite %s and write the rest? [y/N] ",
			plural(len(existing), "file"), exists(len(existing)), them(len(existing))), "--overwrite --yes")
		if err != nil {
			return err
		}
		if !ok {
			fmt.Fprintln(out, "nothing written")
			return nil
		}
		overwrite = true
	} else if !flags.Bool("yes") {
		ok, err := Confirm(in, out, "Write them? [y/N] ", "--yes")
		if err != nil {
			return err
		}
		if !ok {
			fmt.Fprintln(out, "nothing written")
			return nil
		}
	}

	ctx, stop := interruptible()
	defer stop()
	return publishExport(ctx, files, out, destDir, zipPath, target, overwrite)
}

func publishExport(ctx context.Context, files []engine.File, out io.Writer, destDir, zipPath string, target FileTarget, overwrite bool) error {
	if zipPath != "" {
		if err := publishZip(ctx, files, target, overwrite); err != nil {
			return err
		}
		fmt.Fprintf(out, "wrote %s\n", zipPath)
		return nil
	}
	if err := target.WriteFiles(ctx, files, overwrite); err != nil {
		return err
	}
	fmt.Fprintf(out, "wrote %s\n", filepath.Clean(destDir))
	return nil
}

// SelectTargets returns the instances selector matches, sorted, and sets
// r.Routes to the routes it names. It refuses a selector that matches a
// target that cannot be rendered.
func SelectTargets(r *engine.Renderer, selector string) ([]string, error) {
	matched, err := target.Match(selector, target.List(r.Data.Resolved, r.Data.Derived))
	if err != nil {
		return nil, err
	}
	// A profile's program over some of its routes is rendered with only
	// those, this time.
	if r.Routes, err = target.Routes(selector, matched); err != nil {
		return nil, err
	}

	var instances []string
	var broken []string
	for _, t := range matched {
		if t.Broken != "" {
			broken = append(broken, fmt.Sprintf("%s: %s", t.Instance, t.Broken))
			continue
		}
		instances = append(instances, t.Instance)
	}
	if len(broken) > 0 {
		// A broken target cannot be rendered, and exporting the rest
		// silently would hand over a bundle missing something nobody asked
		// to leave out.
		return nil, fmt.Errorf("selector matched %s that cannot be rendered:\n  %s",
			plural(len(broken), "target"), strings.Join(broken, "\n  "))
	}
	slices.Sort(instances)
	return instances, nil
}

func printExportPlan(out io.Writer, files []engine.File, destDir, zipPath string, target FileTarget) ([]string, error) {
	where := destDir
	if zipPath != "" {
		where = zipPath
	}

	// What is already there is part of the plan, not a failure found halfway
	// through writing it: the list says which files an export replaces before
	// anything is written.
	var existing []string
	if zipPath != "" {
		found, err := target.Existing([]engine.File{{}})
		if err != nil {
			return nil, err
		}
		if len(found) > 0 {
			existing = []string{zipPath}
		}
	} else {
		var err error
		existing, err = target.Existing(files)
		if err != nil {
			return nil, err
		}
	}
	replacing := map[string]bool{}
	for _, path := range existing {
		replacing[path] = true
	}

	fmt.Fprintf(out, "%s to %s:\n", plural(len(files), "file"), where)
	for _, f := range files {
		suffix := ""
		if replacing[f.Path] {
			suffix = "  (overwrites)"
		}
		fmt.Fprintf(out, "  %s%s\n", f.Path, suffix)
	}
	if zipPath != "" && len(existing) > 0 {
		fmt.Fprintf(out, "\n%s is already there and would be replaced.\n", zipPath)
	}
	return existing, nil
}

// exportToStdout renders the selector's targets and writes them to stdout.
//
// Nothing is replaced and nothing is left behind, so it does not ask and
// --yes has nothing to answer. What it will not do is concatenate: two
// rendered files on one stream are no longer either of them, and a caller
// that wanted both wanted their paths too. --format yaml is that caller's
// answer; without it, a selector matching more than one file is an error
// naming what it matched, the same way a selector matching none is.
func exportToStdout(r engine.Renderer, out, errOut io.Writer, instances []string, zipPath, format string, overwrite bool) error {
	switch {
	case zipPath != "":
		return errors.New("--to - and --zip are two destinations; give one")
	case overwrite:
		return errors.New("--overwrite replaces files a destination already holds; stdout holds none")
	case format != "" && format != "yaml":
		return fmt.Errorf("unknown --format %q; the only one is yaml", format)
	}

	files, err := r.ExportFiles(instances)
	if err != nil {
		return err
	}

	if format == "" {
		if len(files) != 1 {
			paths := make([]string, 0, len(files))
			for _, f := range files {
				paths = append(paths, f.Path)
			}
			return fmt.Errorf("--to - writes one file to stdout; this selector matched %s:\n  %s\nnarrow the selector, or pass --format yaml to write them all as one document",
				plural(len(files), "file"), strings.Join(paths, "\n  "))
		}
		if _, err := fmt.Fprintf(errOut, "%s to stdout:\n  %s\n\nThese are plaintext, with every credential in them.\n",
			plural(1, "file"), files[0].Path); err != nil {
			return fmt.Errorf("write export warning: %w", err)
		}
		_, err := out.Write(files[0].Bytes)
		return err
	}

	doc := Envelope{Files: make([]envelopeFile, 0, len(files))}
	for _, f := range files {
		entry := envelopeFile{Path: f.Path}
		// A rendered file is text in every case there is today, and a YAML
		// string says so plainly. Anything that is not valid UTF-8 cannot be
		// a YAML scalar at all, so it says how to read it back instead of
		// being written out mangled.
		if utf8.Valid(f.Bytes) {
			entry.Content = string(f.Bytes)
		} else {
			entry.Encoding = "base64"
			entry.Content = base64.StdEncoding.EncodeToString(f.Bytes)
		}
		doc.Files = append(doc.Files, entry)
	}
	if _, err := fmt.Fprintf(errOut, "%s to stdout:\n\nThese are plaintext, with every credential in them.\n",
		plural(len(files), "file")); err != nil {
		return fmt.Errorf("write export warning: %w", err)
	}
	enc := yaml.NewEncoder(out)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return err
	}
	return enc.Close()
}

// Envelope is what --format yaml writes: every rendered file, each with the
// path a directory export gives it, so one stream carries what a directory
// carries without either file losing its name.
type Envelope struct {
	Files []envelopeFile `yaml:"files"`
}

type envelopeFile struct {
	Path     string `yaml:"path"`
	Encoding string `yaml:"encoding,omitempty"`
	Content  string `yaml:"content"`
}

// Confirm reads one line and accepts only an explicit yes; any other answer
// is no. It waits only on a terminal: a file or pipe as input is an error at
// once, and so is input that ends, which covers the null device, so a script
// that forgot --yes neither waits forever nor looks as if it had succeeded.
// The error names approve, the options that answer this question unasked.
func Confirm(in io.Reader, out io.Writer, prompt, approve string) (bool, error) {
	noAnswer := fmt.Errorf("confirmation needs a terminal; pass %s to approve without being asked", approve)
	if file, ok := in.(*os.File); ok {
		if info, err := file.Stat(); err != nil || info.Mode()&os.ModeCharDevice == 0 {
			return false, noAnswer
		}
	}
	fmt.Fprint(out, prompt)
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && line == "" {
		fmt.Fprintln(out)
		return false, noAnswer
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes", nil
}

// exists and them are the verb and the pronoun that agree with a count, so
// the overwrite question reads as a sentence for one file and for many.
func exists(n int) string {
	if n == 1 {
		return "exists"
	}
	return "exist"
}

func them(n int) string {
	if n == 1 {
		return "it"
	}
	return "them"
}

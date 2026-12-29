// This file is `rhumb secret sync`: keeping the secrets tree in step with
// what the inventory implies. A front end can show the same comparison
// without writing; this command applies it. See
// docs/inventory.md#keeping-the-tree-in-step.
package cli

import (
	"errors"
	"fmt"
	"io"

	"github.com/d0u9/rhumb/diag"
	"github.com/d0u9/rhumb/engine"
	"github.com/d0u9/rhumb/secretstore"
)

// secretSync runs `rhumb secret sync [--yes]`.
//
// Sync generates what is missing and never deletes what is orphaned: it
// cannot tell a rename from a removal, and guessing wrong fails silently —
// a new random value on one side and the old one still on the other.
func secretSync(in io.Reader, out io.Writer, _ io.Writer, args []string, flags Flags, global Settings) error {
	if len(args) != 0 {
		return errors.New("secret sync takes no arguments")
	}
	secretsDir := global.Secrets
	if global.Root != "" && secretsDir == "" {
		return errors.New("no secrets root given")
	}
	// Secrets outlive the inventory that implied them; generating them
	// for one check rejects would file them under paths that may not last.
	l, err := LoadValid(global)
	if err != nil {
		return err
	}

	implied := engine.ImpliedSecrets(l.Derived)
	res, err := secretstore.Sync(secretsDir, implied)
	if err != nil {
		return err
	}

	if err := res.Err(); err != nil {
		return err
	}

	generated, err := reportSecretSync(out, l, res, engine.CertificateProblems(l, engine.SecretsAt(secretsDir)))
	if err != nil {
		return err
	}

	if len(generated) == 0 {
		return nil
	}

	fmt.Fprintf(out, "%s to generate under %s:\n", plural(len(generated), "path"), secretsDir)
	for _, p := range generated {
		fmt.Fprintf(out, "  %s\n", p)
	}
	fmt.Fprintln(out, "\nAdding a credential is a change on the server side: every instance it\nreaches has to be rendered again and deployed before anything connects with it.")

	if !flags.Bool("yes") {
		ok, err := Confirm(in, out, "Generate them? [y/N] ", "--yes")
		if err != nil {
			return err
		}
		if !ok {
			fmt.Fprintln(out, "nothing generated")
			return nil
		}
	}

	if err := engine.GenerateSecrets(secretsDir, generated, l.Derived, l.Manifests); err != nil {
		return err
	}
	fmt.Fprintf(out, "generated %s\n", plural(len(generated), "path"))
	return nil
}

// reportSecretSync lists the paths that need attention and returns the paths
// that the command can generate. It refuses when one cannot be made again
// without the rest of its credential.
func reportSecretSync(out io.Writer, l engine.Loaded, res secretstore.Result, certificates []diag.Problem) ([]secretstore.Path, error) {
	// An orphan is reported whether or not anything is generated, since it
	// is the half a person has to act on: sync will not act on it ever.
	if len(res.Orphaned) > 0 {
		fmt.Fprintf(out, "%s on disk that nothing implies any more, left alone:\n", plural(len(res.Orphaned), "path"))
		for _, p := range res.Orphaned {
			fmt.Fprintf(out, "  %s\n", p)
		}
		if res.RenameHint {
			fmt.Fprintln(out, "\nAs many missing as orphaned: this may be a rename rather than an add and a remove.")
		}
		fmt.Fprintln(out)
	}

	if len(certificates) > 0 {
		fmt.Fprintf(out, "%s on disk that does not fit, left alone:\n", plural(len(certificates), "certificate"))
		for _, problem := range certificates {
			fmt.Fprintf(out, "  %s\n", problem.Message)
		}
		fmt.Fprintln(out)
	}

	if len(res.Missing) == 0 {
		fmt.Fprintln(out, "nothing to generate: every path the inventory implies is on disk")
		return nil, nil
	}

	// A path whose shape is opaque — a private key, a vendor's keyfile — is
	// one rhumb never invents. It stays missing, which is the report someone
	// acts on, so it is named apart from what is about to be written.
	generated, opaque, blocked := engine.GeneratedSecrets(l.Resolved, l.Manifests, res.Missing)

	if len(opaque) > 0 {
		fmt.Fprintf(out, "%s nothing generates, still missing:\n", plural(len(opaque), "path"))
		for _, p := range opaque {
			fmt.Fprintf(out, "  %s\n", p)
		}
		fmt.Fprintln(out)
	}
	if len(blocked) > 0 {
		fmt.Fprintf(out, "%s missing whose credential is partly there:\n", plural(len(blocked), "path"))
		for _, p := range blocked {
			fmt.Fprintf(out, "  %s\n", p)
		}
		return nil, fmt.Errorf("nothing generated: what was made from %s is still there; write the file yourself, or delete the rest of that credential", blocked[0])
	}
	return generated, nil
}

// secretMv moves one secret path to another, the explicit answer to a
// rename that sync reports as missing and orphaned paths.
func secretMv(_ io.Reader, out io.Writer, _ io.Writer, args []string, _ Flags, global Settings) error {
	if len(args) != 2 {
		return errors.New("secret mv takes the old path and the new one, both relative to the secrets root")
	}
	if global.Secrets == "" {
		return errors.New("no secrets root given")
	}
	if err := secretstore.Mv(global.Secrets, args[0], args[1]); err != nil {
		return err
	}
	fmt.Fprintf(out, "moved %s to %s; run rhumb secret sync to confirm the tree is in step\n", args[0], args[1])
	return nil
}

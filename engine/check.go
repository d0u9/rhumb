package engine

import (
	"fmt"

	"github.com/d0u9/rhumb/diag"
	"github.com/d0u9/rhumb/secretstore"
	"github.com/d0u9/rhumb/validate"
)

// CheckInput supplies validation with the loaded model, without comparing
// a secrets directory.
func CheckInput(l Loaded) validate.Input {
	problems := l.Problems
	if l.Derived != nil {
		if err := secretstore.PathConflicts(ImpliedSecrets(l.Derived)); err != nil {
			problems = append(append([]diag.Problem(nil), problems...), diag.Problem{Kind: diag.Output, Message: err.Error()})
		}
	}
	return validate.Input{
		Graph: l.Resolved, Model: l.Derived, Manifests: l.Manifests,
		Exports: l.Exports, Deployments: l.Deployments, LoadProblems: problems,
	}
}

// CheckInputWithSecrets is CheckInput and a comparison with the secrets
// directory dir. An empty dir is itself reported: rhumb check needs one.
func CheckInputWithSecrets(l Loaded, dir string) validate.Input {
	in := CheckInput(l)
	view := &validate.SecretsView{NoRoot: dir == ""}
	in.Secrets = view
	if view.NoRoot {
		return in
	}
	in.Previous, view.Err = secretstore.PreviousModTimes(dir)
	if view.Err != nil {
		return in
	}
	res, err := secretstore.Sync(dir, ImpliedSecrets(l.Derived))
	view.Err = err
	if view.Err == nil {
		view.Err = res.Err()
	}
	if view.Err == nil {
		view.Generated, view.Opaque, view.Blocked = GeneratedSecrets(l.Resolved, l.Manifests, res.Missing)
		view.Orphaned, view.RenameHint = res.Orphaned, res.RenameHint
		view.Certificates = CertificateProblems(l, SecretsAt(dir))
	}
	return in
}

// RefuseInvalid is how a command that prints or writes from a root refuses
// one rhumb check would reject, naming the first problem.
func RefuseInvalid(l Loaded) error {
	if issues := validate.Check(CheckInput(l)); len(issues) != 0 {
		return fmt.Errorf("invalid inventory: %s", issues[0].Message)
	}
	return nil
}

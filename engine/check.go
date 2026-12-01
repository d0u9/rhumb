package engine

import (
	"github.com/d0u9/rhumb/secretstore"
	"github.com/d0u9/rhumb/validate"
)

// CheckInput supplies validation with the loaded model and, when requested,
// a view of the secrets directory. A nil directory skips secret checks.
func CheckInput(l Loaded, dir *string) validate.Input {
	in := validate.Input{
		Graph: l.Resolved, Model: l.Derived, Manifests: l.Manifests,
		Exports: l.Exports, Dockers: l.Dockers, LoadProblems: l.Problems,
	}
	if dir == nil {
		return in
	}
	view := &validate.SecretsView{NoRoot: *dir == ""}
	in.Secrets = view
	if view.NoRoot {
		return in
	}
	in.Previous, view.Err = secretstore.PreviousModTimes(*dir)
	if view.Err != nil {
		return in
	}
	res, err := secretstore.Sync(*dir, ImpliedSecrets(l.Inv, l.Manifests, l.Derived))
	view.Err = err
	if err == nil {
		view.Generated, view.Opaque = GeneratedSecrets(l.Resolved, l.Manifests, res.Missing)
		view.Orphaned, view.RenameHint = res.Orphaned, res.RenameHint
	}
	return in
}

package secretstore

import (
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/d0u9/rhumb/confgen"
	"github.com/d0u9/rhumb/publish"
)

// Request is what the caller of Generate says about one missing path.
type Request struct {
	Shape confgen.Secret
	// Names is the names the path's instance is reached at, asked for only
	// by a kind that writes them into its value.
	Names func() []string
}

// generation is what a generator makes one credential from.
type generation struct {
	Request
	// have is the credential's files already on disk, by name.
	have map[string]string
	now  time.Time
}

// generator makes the files a credential lacks, by name. A credential of one
// file names it "".
type generator func(generation) (map[string]string, error)

// generators has one entry for every kind whose confgen.Secret is Generated.
var generators = map[string]generator{
	confgen.KindPrintable:   oneFile(generatePrintable),
	confgen.KindBase64:      oneFile(generateBase64),
	confgen.KindUUID:        oneFile(generateUUID),
	confgen.KindCertificate: generateCertificate,
}

func oneFile(generate func(confgen.Secret) (string, error)) generator {
	return func(g generation) (map[string]string, error) {
		value, err := generate(g.Shape)
		return map[string]string{"": value}, err
	}
}

// madeFile is one file Generate is about to write.
type madeFile struct{ path, value string }

// Generate writes a fresh value for every path whose request callback returns
// true, of the kind its shape names. It skips paths whose callback returns
// false and never overwrites a file. Every value is made before the first is
// written, so a credential that cannot be made leaves the store as it was.
func Generate(root string, missing []Path, request func(Path) (Request, bool)) error {
	if err := PathConflicts(missing); err != nil {
		return err
	}
	absent := map[Path]bool{}
	for _, p := range missing {
		absent[p] = true
	}
	var files []madeFile
	made := map[Path]bool{}
	for _, p := range missing {
		req, generated := request(p)
		if !generated {
			// The caller leaves this path for external provisioning.
			continue
		}
		if len(req.Shape.Files()) > 0 {
			// The files of such a kind are one credential, made once.
			p.Field = ""
		}
		if made[p] {
			continue
		}
		made[p] = true
		credential, err := makeCredential(root, p, req, absent)
		if err != nil {
			return err
		}
		files = append(files, credential...)
	}
	for _, f := range files {
		if err := publish.Create(f.path, []byte(f.value), 0o600, 0o700); err != nil {
			if errors.Is(err, publish.ErrExists) {
				return fmt.Errorf("secretstore: %s already exists, refusing to overwrite", f.path)
			}
			return fmt.Errorf("secretstore: writing %s: %w", f.path, err)
		}
	}
	return nil
}

// makeCredential makes the files of the credential at p that are absent, in
// the order its kind writes them.
func makeCredential(root string, p Path, req Request, absent map[Path]bool) ([]madeFile, error) {
	generate, ok := generators[req.Shape.KindName()]
	if !ok {
		return nil, fmt.Errorf("secretstore: %s: nothing generates a secret of kind %q", p, req.Shape.Kind)
	}
	g := generation{Request: req, have: map[string]string{}, now: time.Now()}
	paths := map[string]Path{"": p}
	order := []string{""}
	if names := req.Shape.Files(); len(names) > 0 {
		order = names
		for _, name := range names {
			file := p
			file.Field = name
			paths[name] = file
			if absent[file] {
				continue
			}
			value, err := ReadValue(root, file)
			if err != nil {
				return nil, err
			}
			g.have[name] = value
		}
	}
	values, err := generate(g)
	if err != nil {
		return nil, fmt.Errorf("secretstore: generating %s: %w", p, err)
	}
	var out []madeFile
	for _, name := range order {
		if value, ok := values[name]; ok {
			out = append(out, madeFile{filepath.Join(root, paths[name].String()), value})
		}
	}
	return out, nil
}

package confgen

import (
	"errors"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

const eachKey = "{key}"

// UnmarshalYAML keeps an explicit empty each from becoming indistinguishable
// from an omitted field. The decoder's usual field checks still apply.
func (f *File) UnmarshalYAML(decode func(any) error) error {
	type fields File
	if err := decode((*fields)(f)); err != nil {
		return err
	}
	if f.Each != "" {
		return nil
	}
	var keys map[string]yaml.Node
	if err := decode(&keys); err != nil {
		return err
	}
	if _, ok := keys["each"]; ok {
		return errors.New("each must name a values mapping")
	}
	return nil
}

func checkEach(f File, serviceFiles bool) error {
	count := strings.Count(f.Output, eachKey)
	switch {
	case f.Each == "" && count != 0:
		return errors.New("output uses {key} without each")
	case f.Each == "":
		return nil
	case !serviceFiles:
		return errors.New("each is only for a service's own files")
	case f.Tree != "" || f.Template == "":
		return errors.New("each requires template and cannot be used with tree")
	case count != 1:
		return errors.New("output with each must contain {key} exactly once")
	}
	return nil
}

// OutputForKey resolves a repeated output to a valid path for a mapping key.
func (f File) OutputForKey(key string) (string, error) {
	if key == "" || strings.Contains(key, "/") || strings.HasPrefix(key, ".") {
		return "", errors.New("must be nonempty, contain no / and not start with .")
	}
	output := strings.Replace(f.Output, eachKey, key, 1)
	if err := CheckOutput(output); err != nil {
		return "", err
	}
	return output, nil
}

// HasEachOutput reports whether an each declaration can supply entry, an
// output path or a directory prefix ending in slash. It also matches when
// the instance has no key producing that output.
func (m Manifest) HasEachOutput(entry string) bool {
	return slices.ContainsFunc(m.Renders(), func(f File) bool {
		return f.Each != "" && f.matchesEachOutput(entry)
	})
}

func (f File) matchesEachOutput(entry string) bool {
	prefix, suffix, _ := strings.Cut(f.Output, eachKey)
	directory := strings.HasSuffix(entry, "/")
	if directory && strings.HasPrefix(prefix, entry) {
		return true
	}
	remainder, ok := strings.CutPrefix(entry, prefix)
	if !ok {
		return false
	}
	if directory {
		var withinDirectory bool
		suffix, _, withinDirectory = strings.Cut(suffix, "/")
		if !withinDirectory {
			return false
		}
		remainder, _, _ = strings.Cut(remainder, "/")
	}
	key, ok := strings.CutSuffix(remainder, suffix)
	if !ok {
		return false
	}
	output, err := f.OutputForKey(key)
	return err == nil && RestartOnMatches(entry, output)
}

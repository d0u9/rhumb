package secretstore

// Dir reads secrets rooted at a directory.
type Dir string

func (d Dir) Value(p Path) (string, error) {
	return ReadValue(string(d), p)
}

func (d Dir) Previous(p Path) (value string, ok bool, err error) {
	return ReadPrevious(string(d), p)
}

func (d Dir) Self(instance string) (map[string]any, error) {
	return ReadSelf(string(d), instance)
}

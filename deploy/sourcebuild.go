package deploy

import (
	"compress/gzip"
	"io"
	"os"
)

// sourceBuilder builds one executable for the given target. The host bundle
// owns staging, compression and installation independently of the language.
type sourceBuilder interface {
	check(Sources, string, Options) error
	build(Sources, string, Options, string) (string, error)
	describe(Sources) string
}

var sourceBuilders = map[string]sourceBuilder{
	SourceGo: goBuilder{},
}

func gzipBinary(from, to string) error {
	input, err := os.Open(from)
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := os.Create(to)
	if err != nil {
		return err
	}
	encoder := gzip.NewWriter(output)
	_, copyErr := io.Copy(encoder, input)
	closeErr := encoder.Close()
	fileErr := output.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	return fileErr
}

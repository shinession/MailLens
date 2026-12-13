package selfupdate

import (
	"context"
	"io"
)

// Source reads the manifest and the program of a release.
type Source interface {
	// Address is the address of the manifest, as it may be written to the log.
	Address() string
	// Manifest reads and checks the manifest.
	Manifest(ctx context.Context) (Manifest, error)
	// Open opens the program the manifest names. size is -1 when the source does not say how big it is.
	Open(ctx context.Context, m Manifest) (rc io.ReadCloser, size int64, err error)
}

// Checker examines a program that was copied, before it is put in place: what version it says it is, and whether it
// can work with the settings of this computer.
type Checker interface {
	Version(ctx context.Context, program string) (string, error)
	Config(ctx context.Context, program string) error
}

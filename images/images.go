// Package images has the scripts that build the images rooms' VMs start from,
// for orchyd to run on any Mac.
package images

import (
	"embed"
	"os"
	"path/filepath"
)

//go:embed *.sh
var scripts embed.FS

// Unpack puts the scripts in a folder; build.sh is the one to run.
func Unpack(dir string) error {
	all, err := scripts.ReadDir(".")
	if err != nil {
		return err
	}
	for _, f := range all {
		b, err := scripts.ReadFile(f.Name())
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, f.Name()), b, 0o700); err != nil {
			return err
		}
	}
	return nil
}

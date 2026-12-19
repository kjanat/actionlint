//go:build !unix

package files

import "os"

const readRegular = os.O_RDONLY

func openSnapshotFile(root *os.Root, name string) (*os.File, error) {
	return root.Open(name)
}

//go:build unix

package files

import (
	"os"

	"golang.org/x/sys/unix"
)

const readRegular = os.O_RDONLY | unix.O_NONBLOCK

func openSnapshotFile(root *os.Root, name string) (*os.File, error) {
	// A file replaced with a FIFO must not block the host in open.
	return root.OpenFile(name, readRegular, 0)
}

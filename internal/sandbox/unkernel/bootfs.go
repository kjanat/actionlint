package unkernel

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
)

//go:embed init.sh
var initScript []byte

type File struct {
	Data []byte
	Mode fs.FileMode
}

// appendInitrd adds a second newc archive to the upstream Linux initramfs.
func appendInitrd(base []byte, files map[string]File) ([]byte, error) {
	var archive bytes.Buffer
	archive.Write(base)
	pad := func() {
		for archive.Len()%4 != 0 {
			archive.WriteByte(0)
		}
	}
	pad()
	ino := 0
	write := func(name string, mode uint32, data []byte) {
		ino++
		fmt.Fprintf(&archive, "070701%08x%08x%08x%08x%08x%08x%08x%08x%08x%08x%08x%08x%08x", ino, mode, 0, 0, 1, 0, len(data), 0, 0, 0, 0, len(name)+1, 0)
		archive.WriteString(name)
		archive.WriteByte(0)
		pad()
		archive.Write(data)
		pad()
	}
	write("actionlint-init", 0o100755, initScript)
	dirs := map[string]bool{"workspace": true}
	var names []string
	total := 0
	for name, file := range files {
		if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\\x00") {
			return nil, fmt.Errorf("invalid workspace path %q", name)
		}
		total += len(file.Data)
		if total > 32<<20 {
			return nil, errors.New("workspace exceeds 32 MiB")
		}
		names = append(names, name)
		for parent := path.Dir("workspace/" + name); !dirs[parent]; parent = path.Dir(parent) {
			dirs[parent] = true
		}
	}
	folders := make([]string, 0, len(dirs))
	for dir := range dirs {
		folders = append(folders, dir)
	}
	sort.Strings(folders)
	for _, dir := range folders {
		write(dir, 0o040755, nil)
	}
	sort.Strings(names)
	for _, name := range names {
		f := files[name]
		write("workspace/"+name, 0o100000|uint32(f.Mode.Perm()), f.Data)
	}
	write("TRAILER!!!", 0, nil)
	return archive.Bytes(), nil
}

func writeBootFiles(dir string, files map[string]File) func([]byte) (fs.FS, error) {
	return func(base []byte) (fs.FS, error) {
		initrd, err := appendInitrd(base, files)
		if err != nil {
			return nil, err
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			return nil, err
		}
		defer root.Close()
		if err = root.WriteFile("initrd", initrd, 0o600); err != nil {
			return nil, err
		}
		return os.DirFS(dir), nil
	}
}

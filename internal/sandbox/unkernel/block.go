package unkernel

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/kjanat/wazero/api"
)

// blockDisk implements the synchronous unkernel kwblk scatter/gather ABI.
// Files are created privately for one VM. The scratch and export disks accept guest writes.
type blockDisk struct {
	file     *os.File
	size     int64
	writable bool
}
type disks []blockDisk

func (d disks) device(name string) api.GoModuleFunc {
	switch name {
	case "wasm_driver_block_reap":
		return func(_ context.Context, _ api.Module, s []uint64) { s[0] = 0 }
	case "wasm_driver_block_info":
		return func(_ context.Context, m api.Module, s []uint64) {
			i, p := uint32(s[0]), uint32(s[1])
			s[0] = uint64(^uint32(18))
			if i >= uint32(len(d)) {
				return
			}
			b, ok := m.Memory().Read(p, 16)
			if !ok {
				return
			}
			binary.LittleEndian.PutUint64(b, uint64(d[i].size))
			flags := uint32(1)
			if d[i].writable {
				flags = 0
			}
			binary.LittleEndian.PutUint32(b[8:], flags)
			binary.LittleEndian.PutUint32(b[12:], 512)
			s[0] = 0
		}
	case "wasm_driver_block_submit":
		return func(_ context.Context, m api.Module, s []uint64) {
			p := s[0]
			s[0] = uint64(^uint32(4))
			if p > 0xffffffff-32 {
				return
			}
			b, ok := m.Memory().Read(uint32(p), 32)
			if !ok {
				return
			}
			i, op := binary.LittleEndian.Uint32(b), binary.LittleEndian.Uint32(b[4:])
			if i >= uint32(len(d)) {
				return
			}
			dev := d[i]
			sector, n, nseg := binary.LittleEndian.Uint64(b[8:]), binary.LittleEndian.Uint64(b[16:]), binary.LittleEndian.Uint32(b[24:])
			if op == 2 {
				s[0] = 0
				return
			}
			if op > 1 || op == 1 && !dev.writable {
				return
			}
			if sector > uint64(dev.size)/512 || n > uint64(dev.size)-sector*512 || nseg > 256 {
				return
			}
			off := int64(sector * 512)
			for j := range uint64(nseg) {
				addr := p + 32 + j*16
				if addr > 0xffffffff-16 {
					return
				}
				seg, ok := m.Memory().Read(uint32(addr), 16)
				if !ok {
					return
				}
				ptr, length := binary.LittleEndian.Uint64(seg), binary.LittleEndian.Uint64(seg[8:])
				if ptr > 0xffffffff || length > n || length > 0xffffffff {
					return
				}
				data, ok := m.Memory().Read(uint32(ptr), uint32(length))
				if !ok {
					return
				}
				var err error
				if op == 0 {
					var count int
					count, err = dev.file.ReadAt(data, off)
					if errors.Is(err, io.EOF) {
						clear(data[count:])
						err = nil
					}
				} else {
					_, err = dev.file.WriteAt(data, off)
				}
				if err != nil {
					return
				}
				off += int64(length)
				n -= length
			}
			if n == 0 {
				s[0] = 0
			}
		}
	}
	return nil
}

// restore expands only the nonzero blocks of the bundled ext4 filesystem.
func (d blockDisk) restore(compressed []byte) error {
	z, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return err
	}
	defer z.Close()
	var h [24]byte
	if _, err = io.ReadFull(z, h[:]); err != nil {
		return err
	}
	le := binary.LittleEndian
	count := le.Uint32(h[20:])
	if string(h[:8]) != "KWSPARS1" || le.Uint64(h[8:]) != uint64(d.size) || le.Uint32(h[16:]) != 4096 || count > 16384 {
		return errors.New("invalid unkernel data disk header")
	}
	offsets := make([]uint64, count)
	if err = binary.Read(z, le, offsets); err != nil {
		return err
	}
	var page [4096]byte
	for i, idx := range offsets {
		if idx >= uint64(d.size)/4096 || i > 0 && idx <= offsets[i-1] {
			return errors.New("invalid unkernel data disk block")
		}
		if _, err = io.ReadFull(z, page[:]); err != nil {
			return err
		}
		if _, err = d.file.WriteAt(page[:], int64(idx)*4096); err != nil {
			return err
		}
	}
	if n, e := z.Read(page[:1]); n != 0 {
		return errors.New("unexpected data after disk blocks")
	} else if !errors.Is(e, io.EOF) {
		err = e
		return fmt.Errorf("invalid unkernel data disk trailer: %w", err)
	}
	return nil
}

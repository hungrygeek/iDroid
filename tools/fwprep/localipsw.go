// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
)

// The members install reads, the device tree first; the images are read in place, so
// they must be stored, not compressed. Set from the model a local IPSW holds
// (openLocalIPSW); the default phone's, until then.
var localMembers = membersFor(defaultModel)

func membersFor(m *firmwareModel) []struct {
	name   string
	size   uint64
	stored bool
} {
	return []struct {
		name   string
		size   uint64
		stored bool
	}{
		{deviceTreeDir + m.DeviceTree, m.DeviceTreeSize, false},
		{m.CryptexImage, m.CryptexSize, true},
		{m.SystemImage, m.SystemSize, true},
	}
}

type localIPSW struct {
	source  io.ReaderAt
	size    int64
	members map[string]*zip.File
	model   *firmwareModel
}

func openLocalIPSW(f *os.File) (*localIPSW, error) {
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, fmt.Errorf("local IPSW must be seekable: %w", err)
	}
	m := modelByIPSWSize(size)
	if m == nil {
		return nil, fmt.Errorf("wrong IPSW size: %d (no phone iDroid runs has it)", size)
	}
	localMembers = membersFor(m)
	a, err := parseLocalIPSW(f, size)
	if err != nil {
		return nil, err
	}
	a.model = m
	return a, nil
}
func parseLocalIPSW(source io.ReaderAt, size int64) (*localIPSW, error) {
	z, err := zip.NewReader(source, size)
	if err != nil {
		return nil, err
	}
	a := &localIPSW{source: source, size: size, members: map[string]*zip.File{}}
	for _, m := range localMembers {
		for _, f := range z.File {
			if f.Name != m.name {
				continue
			}
			if a.members[m.name] != nil {
				return nil, fmt.Errorf("duplicate member %s", m.name)
			}
			a.members[m.name] = f
		}
		f := a.members[m.name]
		if f == nil || f.UncompressedSize64 != m.size {
			return nil, fmt.Errorf("missing or wrong-sized member %s", m.name)
		}
		if m.stored && (f.Method != zip.Store || f.CompressedSize64 != m.size) {
			return nil, fmt.Errorf("%s is compressed; direct reading requires ZIP Store", m.name)
		}
	}
	return a, nil
}
func (a *localIPSW) section(name string) (io.ReaderAt, int64, error) {
	f := a.members[name]
	if f == nil || f.Method != zip.Store {
		return nil, 0, fmt.Errorf("not a stored member: %s", name)
	}
	off, err := f.DataOffset()
	n := int64(f.UncompressedSize64)
	if err != nil || off < 0 || n < 0 || off > a.size || n > a.size-off {
		return nil, 0, fmt.Errorf("invalid member range: %s", name)
	}
	return io.NewSectionReader(a.source, off, n), n, nil
}
func (a *localIPSW) tree() ([]byte, error) {
	f := a.members[localMembers[0].name]
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, int64(f.UncompressedSize64)+1))
	if err != nil {
		return nil, err
	}
	if uint64(len(b)) != f.UncompressedSize64 {
		return nil, fmt.Errorf("device tree size mismatch")
	}
	return b, nil
}

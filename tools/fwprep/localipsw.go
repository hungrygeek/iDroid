// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
)

type ipswMember struct {
	name   string
	size   uint64
	stored bool
}

// membersFor are a phone's members (firmwareSet.members, install.go): the device tree,
// the OS cryptex, ExclaveOS where there is one, and the System volume.
func membersFor(m *firmwareModel) []ipswMember { return m.asSet().members() }

type localIPSW struct {
	source   io.ReaderAt
	size     int64
	members  map[string]*zip.File
	tree_    string // the device tree's member
	firmware firmwareSet
}

func openLocalIPSW(f *os.File, fw firmwareSet) (*localIPSW, error) {
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, fmt.Errorf("local IPSW must be seekable: %w", err)
	}
	fw, err = localFirmware(fw, size)
	if err != nil {
		return nil, err
	}
	a, err := parseLocalIPSW(f, size, fw.members())
	if err != nil {
		return nil, err
	}
	a.firmware = fw
	return a, nil
}

// localFirmware is the firmware a local IPSW of size holds, for an install of fw. A phone
// archive says which phone it holds, by its size (the phones' differ), whichever phone
// was selected: the root's model stamp then says which it was. Everything else must be the
// selected device's own, as it was: a watch's archive for a phone, or a phone's for the
// watch, is the wrong IPSW, not another install.
func localFirmware(fw firmwareSet, size int64) (firmwareSet, error) {
	if size == fw.ipswSize {
		return fw, nil
	}
	if m := modelByIPSWSize(size); m != nil && modelByDevice(fw.device) != nil {
		return m.asSet(), nil
	}
	return fw, fmt.Errorf("wrong IPSW size: %d (expected %d)", size, fw.ipswSize)
}
func parseLocalIPSW(source io.ReaderAt, size int64, members []ipswMember) (*localIPSW, error) {
	z, err := zip.NewReader(source, size)
	if err != nil {
		return nil, err
	}
	a := &localIPSW{source: source, size: size, members: map[string]*zip.File{}, tree_: members[0].name}
	for _, m := range members {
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
	f := a.members[a.tree_]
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

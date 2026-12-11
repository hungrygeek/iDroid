// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/blacktop/go-plist"
)

// A device's firmware: its IPSW and the members of it install reads, with their sizes
// unpacked. A watch has no OS cryptex: its shared cache is on the System volume. The
// Duo has ExclaveOS besides (model.go).
type firmwareSet struct {
	device         string
	build          string // a phone's, for its code patches; "": the cache's own list, by UUID
	ipswSize       int64
	systemImage    string
	systemSize     uint64
	cryptexImage   string // "" when the firmware has none
	cryptexSize    uint64
	exclaveImage   string // "" when the firmware has none
	exclaveSize    uint64
	deviceTree     string
	deviceTreeSize uint64
}

const phoneDevice = phoneModel // identity.go: the first phone, install's default

// asSet is a phone's firmware (model.go, where the phones' members are kept, as in
// FirmwareDownload.java, which changes with them).
func (m *firmwareModel) asSet() firmwareSet {
	return firmwareSet{device: m.Device, build: m.Build, ipswSize: m.IPSWSize,
		systemImage: m.SystemImage, systemSize: m.SystemSize,
		cryptexImage: m.CryptexImage, cryptexSize: m.CryptexSize,
		exclaveImage: m.ExclaveImage, exclaveSize: m.ExclaveSize,
		deviceTree: m.DeviceTree, deviceTreeSize: m.DeviceTreeSize}
}

// The firmwares install knows, by device: the phones of model.go, and the watch's
// (watchOS 27.2, 24S118; its cache's patches are by UUID, cache.go, so it names no
// build). The app's FirmwareDownload.java has the same members.
var firmwares = func() map[string]firmwareSet {
	f := map[string]firmwareSet{
		"Watch7,1": {device: "Watch7,1", ipswSize: 5578255034,
			systemImage: "141-08453-168.dmg.aea", systemSize: 5033164800,
			deviceTree: "DeviceTree.n207sap.im4p", deviceTreeSize: 39613},
	}
	for i := range firmwareModels {
		f[firmwareModels[i].Device] = firmwareModels[i].asSet()
	}
	return f
}()

// members are what install reads of the firmware's IPSW, the device tree first; the
// images are read in place, so they must be stored, not compressed. ExclaveOS is one
// of them where there is one: a local IPSW is read where it lies, like the rest.
func (f firmwareSet) members() []ipswMember {
	m := []ipswMember{{deviceTreeDir + f.deviceTree, f.deviceTreeSize, false}}
	if f.cryptexImage != "" {
		m = append(m, ipswMember{f.cryptexImage, f.cryptexSize, true})
	}
	if f.exclaveImage != "" {
		m = append(m, ipswMember{f.exclaveImage, f.exclaveSize, true})
	}
	return append(m, ipswMember{f.systemImage, f.systemSize, true})
}

// install makes a root ikernel boots out of the downloaded members, in `root`, which must
// not exist yet or be what an interrupted install left (it is started over).
func install(args []string) error {
	fl := flag.NewFlagSet("install", flag.ExitOnError)
	firmware := fl.String("firmware", "", "directory of the downloaded members")
	root := fl.String("root", "", "the root to make")
	ikernel := fl.String("ikernel", "", "ikernel, which runs the firmware's newfs_apfs for the disk")
	local := fl.Bool("local-ipsw", false, "read a seekable IPSW on stdin or a passed descriptor")
	socket := fl.String("local-ipsw-socket", "", "private Unix socket for IPSW descriptor")
	keep := fl.Bool("keep", false, "keep the images afterwards")
	// -model is the Duo branch's name for -device: the app has run fwprep by both.
	device := phoneDevice
	fl.StringVar(&device, "device", device, "the device the firmware is for")
	fl.StringVar(&device, "model", device, "the device the firmware is for (-device)")
	fl.Parse(args)
	if *firmware == "" || *root == "" || *ikernel == "" {
		usage()
	}
	fw, ok := firmwares[device]
	if !ok {
		return fmt.Errorf("no firmware known for %s", device)
	}
	img := func(name string) string { return filepath.Join(*firmware, name) }
	open := func(name string) (*image, error) { return openImage(img(name)) }
	if *local {
		if err := os.MkdirAll(*firmware, 0700); err != nil {
			return err
		}
		source := os.Stdin
		if *socket != "" {
			var err error
			source, err = receiveFirmwareFD(*socket)
			if err != nil {
				return err
			}
			defer source.Close()
		}
		archive, err := openLocalIPSW(source, fw)
		if err != nil {
			return err
		}
		fw = archive.firmware // a phone archive says which phone it holds (localipsw.go)
		tree, err := archive.tree()
		if err != nil {
			return err
		}
		// Keep the tiny device tree separate; large AEA members are never copied.
		if err := os.WriteFile(img(fw.deviceTree)+".local", tree, 0600); err != nil {
			return err
		}
		defer os.Remove(img(fw.deviceTree) + ".local")
		open = func(name string) (*image, error) {
			r, size, err := archive.section(name)
			if err != nil {
				return nil, err
			}
			return openImageSource(img(name), r, size)
		}
	}
	if err := os.RemoveAll(*root); err != nil {
		return err
	}

	// The System volume, with what restore leaves of the Data volume under private/var.
	step("system")
	im, err := open(fw.systemImage)
	if err != nil {
		return err
	}
	// The volume's root has a .file (a placeholder of the APFS driver's) no root has.
	err = extract(im, "", *root, func(rel string) bool { return rel == ".file" }, progressBytes)
	im.Close()
	if err != nil {
		return fmt.Errorf("system volume: %w", err)
	}

	// The OS cryptex, where the System volume's System/Cryptexes/OS points, and the shared
	// cache in it; without one the cache is on the System volume.
	cacheDir := filepath.Join(*root, "System/Library/Caches/com.apple.dyld")
	if fw.cryptexImage != "" {
		step("cryptex")
		im, err = open(fw.cryptexImage)
		if err != nil {
			return err
		}
		err = extract(im, "", filepath.Join(*root, "private/preboot/Cryptexes/OS"), nil, progressBytes)
		im.Close()
		if err != nil {
			return fmt.Errorf("OS cryptex: %w", err)
		}
		cacheDir = filepath.Join(*root, "private/preboot/Cryptexes/OS/System/Library/Caches/com.apple.dyld")
	}

	// ExclaveOS, where there is one, in the cryptex step: the normal OS reads assets
	// from it (model.go).
	if fw.exclaveImage != "" {
		im, err = open(fw.exclaveImage)
		if err != nil {
			return err
		}
		err = extract(im, "", filepath.Join(*root, "private/preboot/Cryptexes/ExclaveOS"), nil, progressBytes)
		im.Close()
		if err != nil {
			return fmt.Errorf("ExclaveOS cryptex: %w", err)
		}
	}

	step("cache")
	if err := prepareCache(cacheDir, fw.build, HostOptions(),
		func(done, total int) { fmt.Printf("progress %d %d\n", done, total) }); err != nil {
		return fmt.Errorf("shared cache: %w", err)
	}

	step("registry")
	treePath := img(fw.deviceTree)
	if *local {
		treePath += ".local"
	}
	if err := installRegistry(*root, treePath); err != nil {
		return fmt.Errorf("registry: %w", err)
	}

	step("data")
	if err := prepareData(*root, *ikernel, false); err != nil {
		return fmt.Errorf("data volume: %w", err)
	}

	// What scripts/demo.sh marks a root it installed with.
	for _, f := range []string{".system-volume", "private/var/.data-volume"} {
		if err := os.WriteFile(filepath.Join(*root, f), nil, 0o644); err != nil {
			return err
		}
	}
	if !*keep && !*local {
		for _, name := range []string{fw.systemImage, fw.cryptexImage, fw.exclaveImage} {
			if name == "" {
				continue
			}
			os.Remove(img(name))
			os.Remove(img(name) + ".key")
		}
	}
	step("done")
	return nil
}

func step(name string) { fmt.Println("step", name) }

func progressBytes(files, bytes int64) { fmt.Printf("progress %d %d\n", bytes, files) }

func writePlist(path string, v any) error {
	b, err := plist.Marshal(v, plist.BinaryFormat)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

func lastLines(b []byte, n int) string {
	lines := bytes.Split(bytes.TrimSpace(b), []byte("\n"))
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return string(bytes.Join(lines, []byte("\n")))
}

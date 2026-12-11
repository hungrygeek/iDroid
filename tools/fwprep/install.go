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
	modelName := fl.String("model", defaultModel.Device, "the phone the members are for (model.go)")
	fl.Parse(args)
	if *firmware == "" || *root == "" || *ikernel == "" {
		usage()
	}
	m := modelByDevice(*modelName)
	if m == nil {
		return fmt.Errorf("unknown model %q", *modelName)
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
		archive, err := openLocalIPSW(source)
		if err != nil {
			return err
		}
		m = archive.model // the archive says which phone it holds
		tree, err := archive.tree()
		if err != nil {
			return err
		}
		// Keep the tiny device tree separate; large AEA members are never copied.
		if err := os.WriteFile(img(m.DeviceTree)+".local", tree, 0600); err != nil {
			return err
		}
		defer os.Remove(img(m.DeviceTree) + ".local")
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
	im, err := open(m.SystemImage)
	if err != nil {
		return err
	}
	// The volume's root has a .file (a placeholder of the APFS driver's) no root has.
	err = extract(im, "", *root, func(rel string) bool { return rel == ".file" }, progressBytes)
	im.Close()
	if err != nil {
		return fmt.Errorf("system volume: %w", err)
	}

	// The OS cryptex, where the System volume's System/Cryptexes/OS points.
	step("cryptex")
	im, err = open(m.CryptexImage)
	if err != nil {
		return err
	}
	err = extract(im, "", filepath.Join(*root, "private/preboot/Cryptexes/OS"), nil, progressBytes)
	im.Close()
	if err != nil {
		return fmt.Errorf("OS cryptex: %w", err)
	}

	if m.ExclaveImage != "" {
		im, err = open(m.ExclaveImage)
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
	if err := prepareCache(filepath.Join(*root, "private/preboot/Cryptexes/OS/System/Library/Caches/com.apple.dyld"), m.Build, HostOptions(),
		func(done, total int) { fmt.Printf("progress %d %d\n", done, total) }); err != nil {
		return fmt.Errorf("shared cache: %w", err)
	}

	step("registry")
	treePath := img(m.DeviceTree)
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
		for _, name := range []string{m.SystemImage, m.CryptexImage, m.ExclaveImage} {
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

// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// A device tree of one node: its name.
func tinyTree() []byte {
	b := u32(1)
	b = append(b, u32(0)...)
	name := make([]byte, 32)
	copy(name, "name")
	b = append(b, name...)
	b = append(b, u32(12)...)
	return append(b, []byte("device-tree\x00")...)
}

func TestRefreshRegistry(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, registryDir)
	tree := filepath.Join(t.TempDir(), "DeviceTree.d27ap.im4p")
	if err := os.WriteFile(tree, tinyTree(), 0o644); err != nil {
		t.Fatal(err)
	}

	// A root without a device tree or an existing registry cannot be refreshed.
	if _, err := refreshRegistry(root, ""); err == nil {
		t.Fatal("refresh without a device tree succeeded")
	}

	// A root made before the stamp: made again from the tree given, which it keeps.
	if made, err := refreshRegistry(root, tree); err != nil || !made {
		t.Fatalf("first refresh: made %v, err %v", made, err)
	}
	for _, f := range []string{registryFile, registryStamp, registryTree} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
	}

	// Up to date: nothing to do.
	if made, err := refreshRegistry(root, ""); err != nil || made {
		t.Fatalf("second refresh: made %v, err %v", made, err)
	}

	// An older version's: made again from the kept tree.
	if err := os.WriteFile(filepath.Join(dir, registryStamp), []byte("0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if made, err := refreshRegistry(root, ""); err != nil || !made {
		t.Fatalf("stale refresh: made %v, err %v", made, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, registryStamp)); string(b) != registryVersion {
		t.Fatalf("stamp %q", b)
	}
}

func TestRefreshWithTruncatedRetainedTree(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, registryDir)
	tree := filepath.Join(t.TempDir(), "DeviceTree.d27ap.im4p")
	original := tinyTree()
	if err := os.WriteFile(tree, original, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := installRegistry(root, tree); err != nil {
		t.Fatal(err)
	}
	stamp := filepath.Join(dir, registryStamp)
	if err := os.WriteFile(stamp, []byte("2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(dir, registryTree)
	if err := os.WriteFile(kept, original[:10], 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := refreshRegistry(root, ""); err == nil {
		t.Fatal("refresh accepted a truncated retained tree")
	}
	if b, err := os.ReadFile(stamp); err != nil || string(b) != "2\n" {
		t.Fatalf("failed refresh changed the stamp: %q, %v", b, err)
	}
	if made, err := refreshRegistry(root, tree); !made || err != nil {
		t.Fatalf("fallback refresh: made %v, err %v", made, err)
	}
	if b, err := os.ReadFile(kept); err != nil || !bytes.Equal(b, original) {
		t.Fatalf("retained tree was not repaired: %v", err)
	}
	if b, err := os.ReadFile(stamp); err != nil || string(b) != registryVersion {
		t.Fatalf("stamp after fallback: %q, %v", b, err)
	}
}

// A tree with the root's identity and the display pipes named: name plus children.
func idTree(model, compatible string, pipes ...string) *dtNode {
	dt := &dtNode{props: []dtProp{{name: "name", value: []byte("device-tree\x00")}}}
	if model != "" {
		dt.props = append(dt.props, dtProp{name: "model", value: []byte(model + "\x00")})
	}
	if compatible != "" {
		dt.props = append(dt.props, dtProp{name: "compatible", value: []byte(compatible)})
	}
	for _, p := range pipes {
		dt.children = append(dt.children, &dtNode{props: []dtProp{{name: "name", value: []byte(p + "\x00")}}})
	}
	return dt
}

func TestPlatformOf(t *testing.T) {
	platform, model, compatible := platformOf(idTree("iPhone19,4", "V68AP\x00iPhone19,4\x00AppleARM\x00"))
	if platform != "V68AP" || model != "iPhone19,4\x00" || compatible != "V68AP\x00iPhone19,4\x00AppleARM\x00" {
		t.Errorf("Duo tree -> %q %q %q", platform, model, compatible)
	}
	platform, model, compatible = platformOf(idTree("iPhone14,7", "D27AP\x00iPhone14,7\x00AppleARM\x00"))
	if platform != "D27AP" || model != "iPhone14,7\x00" || compatible != "D27AP\x00iPhone14,7\x00AppleARM\x00" {
		t.Errorf("14 tree -> %q %q %q", platform, model, compatible)
	}
	// A tree without an identity is the first phone's.
	for _, dt := range []*dtNode{idTree("", ""), idTree("iPhone19,4", ""), idTree("", "V68AP\x00")} {
		platform, model, compatible = platformOf(dt)
		if platform != "D27AP" || model != "iPhone14,7\x00" || compatible != "D27AP\x00iPhone14,7\x00AppleARM\x00" {
			t.Errorf("bare tree -> %q %q %q", platform, model, compatible)
		}
	}
}

func platformProps(t *testing.T, dt *dtNode) (string, vDict) {
	t.Helper()
	r := buildRegistry(dt)
	if len(r.children) != 2 {
		t.Fatalf("%d root children", len(r.children))
	}
	p := r.children[0]
	if p.name == "device-tree" {
		p = r.children[1]
	}
	if p.class != "AppleARMPE" {
		t.Fatalf("platform class %q", p.class)
	}
	return p.name, p.props
}

func TestPlatformNodeFromTree(t *testing.T) {
	name, props := platformProps(t, idTree("iPhone19,4", "V68AP\x00iPhone19,4\x00AppleARM\x00", "disp0", "dispsec"))
	if name != "V68AP" {
		t.Errorf("platform %q", name)
	}
	check := func(key string, want value) {
		t.Helper()
		if got, _ := props.get(key); !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %#v, want %#v", key, got, want)
		}
	}
	check("model", vData("iPhone19,4\x00"))
	check("compatible", vData("V68AP\x00iPhone19,4\x00AppleARM\x00"))
	check("IOPlatformSerialNumber", vStr("F2LXJ0NN0V68"))
	check("IOPlatformUUID", vStr("6B0E3C9A-1680-4F2A-9C11-680A00000001"))

	// The first phone's tree, and one without an identity: exactly as before.
	for _, dt := range []*dtNode{
		idTree("iPhone14,7", "D27AP\x00iPhone14,7\x00AppleARM\x00", "disp0"),
		idTree("", "", "disp0"),
	} {
		name, props := platformProps(t, dt)
		if name != "D27AP" {
			t.Errorf("platform %q", name)
		}
		check = func(key string, want value) {
			t.Helper()
			if got, _ := props.get(key); !reflect.DeepEqual(got, want) {
				t.Errorf("%s = %#v, want %#v", key, got, want)
			}
		}
		check("model", vData("iPhone14,7\x00"))
		check("compatible", vData("D27AP\x00iPhone14,7\x00AppleARM\x00"))
		check("IOPlatformSerialNumber", vStr("F2LXJ0NN0D27"))
		check("IOPlatformUUID", vStr("6B0E3C9A-1D27-4F2A-9C11-D27A00000001"))
	}
}

func countShims(n *regNode) int {
	nShims := 0
	if n.class == "IOMobileFramebufferShim" {
		nShims++
	}
	for _, c := range n.children {
		nShims += countShims(c)
	}
	return nShims
}

func TestFramebufferShimsPerPipe(t *testing.T) {
	if n := countShims(buildRegistry(idTree("iPhone14,7", "D27AP\x00", "disp0"))); n != 1 {
		t.Errorf("one pipe: %d shims", n)
	}
	if n := countShims(buildRegistry(idTree("iPhone19,4", "V68AP\x00", "disp0", "dispsec"))); n != 2 {
		t.Errorf("two pipes: %d shims", n)
	}
	if n := countShims(buildRegistry(idTree("", ""))); n != 0 {
		t.Errorf("no pipes: %d shims", n)
	}
}

func TestDuoCornersAreSquare(t *testing.T) {
	for _, c := range []struct {
		pipes []string
		want  []byte
	}{
		{[]string{"disp0", "dispsec"}, make([]byte, 16)},
		{[]string{"disp0"}, bytes.Repeat([]byte{59}, 16)},
	} {
		dt := idTree("iPhone19,4", "V68AP\x00", c.pipes...)
		dt.children = append(dt.children, &dtNode{props: []dtProp{
			{name: "name", value: []byte("display0\x00")},
			{name: "display-corner-radius", value: bytes.Repeat([]byte{59}, 16)},
		}})
		var got []byte
		var find func(n *regNode)
		find = func(n *regNode) {
			if v, _ := n.props.get("display-corner-radius"); v != nil {
				got = []byte(v.(vData))
			}
			for _, ch := range n.children {
				find(ch)
			}
		}
		find(buildRegistry(dt))
		if !bytes.Equal(got, c.want) {
			t.Errorf("%v: corner radius %v, want %v", c.pipes, got, c.want)
		}
	}
}

// A device tree's bytes: props then children, as parseDT reads them.
func treeBytes(props []dtProp, children ...[]byte) []byte {
	b := u32(uint32(len(props)))
	b = append(b, u32(uint32(len(children)))...)
	for _, p := range props {
		name := make([]byte, 32)
		copy(name, p.name)
		b = append(b, name...)
		b = append(b, u32(uint32(len(p.value)))...)
		b = append(b, p.value...)
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
	}
	for _, c := range children {
		b = append(b, c...)
	}
	return b
}

func TestInstallWritesModel(t *testing.T) {
	duo := treeBytes([]dtProp{
		{name: "name", value: []byte("device-tree\x00")},
		{name: "model", value: []byte("iPhone19,4\x00")},
		{name: "compatible", value: []byte("V68AP\x00iPhone19,4\x00AppleARM\x00")},
	})
	for _, tc := range []struct {
		name, want string
		tree       []byte
	}{
		{"duo", "iPhone19,4\n", duo},
		{"no identity", "iPhone14,7\n", tinyTree()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			tree := filepath.Join(t.TempDir(), "DeviceTree.im4p")
			if err := os.WriteFile(tree, tc.tree, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := installRegistry(root, tree); err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(filepath.Join(root, registryDir, registryModel))
			if err != nil || string(b) != tc.want {
				t.Fatalf("model %q, %v", b, err)
			}
		})
	}
}

func TestMigrateLegacyBatteryRegistry(t *testing.T) {
	for _, tc := range []struct {
		name, stamp string
		hasBattery  bool
	}{
		{name: "local IPSW without a version"},
		{name: "version 2 without a retained tree", stamp: "2\n", hasBattery: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, registryDir)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			dt, err := parseDT(tinyTree())
			if err != nil {
				t.Fatal(err)
			}
			legacy := buildRegistry(dt)
			platform := legacy.children[0]
			var batteryID uint64
			for i, service := range platform.children {
				if service.class != "AppleSmartBattery" {
					continue
				}
				if tc.hasBattery {
					batteryID = service.id
					service.props.set("Serial", vStr("legacy-serial"))
				} else {
					platform.children = append(platform.children[:i], platform.children[i+1:]...)
				}
				break
			}
			path := filepath.Join(dir, registryFile)
			if err := os.WriteFile(path, serializeRegistry(nodeValue(legacy)), 0o644); err != nil {
				t.Fatal(err)
			}
			if tc.stamp != "" {
				if err := os.WriteFile(filepath.Join(dir, registryStamp), []byte(tc.stamp), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if made, err := refreshRegistry(root, ""); err != nil || !made {
				t.Fatalf("migration: made %v, err %v", made, err)
			}

			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			r := registryReader{data: b[4:]}
			migrated, err := r.value(0)
			if err != nil {
				t.Fatal(err)
			}
			_, children, _ := registryNodes(migrated)
			if !bytes.Equal(serializeRegistry(children[1]), serializeRegistry(nodeValue(legacy.children[1]))) {
				t.Fatal("migration changed the device tree")
			}
			_, services, _ := registryNodes(children[0])
			found := 0
			for _, service := range services {
				node, _, _ := registryNodes(service)
				class, _ := node.get("class")
				if class != vStr("AppleSmartBattery") {
					continue
				}
				found++
				id, _ := node.get("id")
				props, _ := node.get("props")
				serial, _ := props.(vDict).get("Serial")
				if serial != vStr("IDROIDBATTERY001") || (tc.hasBattery && id != vNum(batteryID)) {
					t.Fatalf("unexpected battery identity: id %v, serial %v", id, serial)
				}
			}
			if found != 1 {
				t.Fatalf("found %d battery services", found)
			}
			if made, err := refreshRegistry(root, ""); err != nil || made {
				t.Fatalf("second refresh: made %v, err %v", made, err)
			}
		})
	}
}

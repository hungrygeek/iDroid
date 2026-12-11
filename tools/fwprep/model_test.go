// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"strings"
	"testing"
)

// The table itself: every phone complete, unique, and shaped as install expects.
func TestFirmwareModels(t *testing.T) {
	seen := map[string]string{}
	for _, m := range firmwareModels {
		for _, f := range []struct {
			name, v string
		}{
			{"Device", m.Device}, {"DeviceName", m.DeviceName}, {"Board", m.Board},
			{"Version", m.Version}, {"Build", m.Build}, {"IPSWURL", m.IPSWURL},
			{"SystemImage", m.SystemImage}, {"CryptexImage", m.CryptexImage},
			{"DeviceTree", m.DeviceTree},
		} {
			if f.v == "" {
				t.Errorf("%s has no %s", m.Device, f.name)
			}
		}
		for _, f := range []struct {
			name string
			v    uint64
		}{
			{"SystemSize", m.SystemSize}, {"CryptexSize", m.CryptexSize},
			{"DeviceTreePacked", m.DeviceTreePacked}, {"DeviceTreeSize", m.DeviceTreeSize},
		} {
			if f.v == 0 {
				t.Errorf("%s has no %s", m.Device, f.name)
			}
		}
		if m.IPSWSize <= 0 {
			t.Errorf("%s has no IPSWSize", m.Device)
		}
		if want := "DeviceTree." + strings.ToLower(m.Board) + ".im4p"; m.DeviceTree != want {
			t.Errorf("%s tree %q, want %q", m.Device, m.DeviceTree, want)
		}
		if !strings.HasSuffix(m.SystemImage, ".dmg.aea") || !strings.HasSuffix(m.CryptexImage, ".dmg.aea") {
			t.Errorf("%s images are not AEA archives", m.Device)
		}
		for _, k := range []string{"device:" + m.Device, "build:" + m.Build} {
			if prev, ok := seen[k]; ok {
				t.Errorf("%s shared by %s and %s", k, prev, m.Device)
			}
			seen[k] = m.Device
		}
	}
	for i := range firmwareModels {
		for j := range firmwareModels {
			if i != j && firmwareModels[i].IPSWSize == firmwareModels[j].IPSWSize {
				t.Errorf("IPSW size shared by %s and %s", firmwareModels[i].Device, firmwareModels[j].Device)
			}
		}
	}
	if defaultModel.Device != "iPhone14,7" {
		t.Errorf("default model is %s", defaultModel.Device)
	}
}

// The Duo's pins, as the IPSW's central directory and BuildManifest say (docs/duo.md):
// the archive, the Erase variant's System and OS cryptex, and the tree.
func TestDuoModelPins(t *testing.T) {
	m := modelByDevice("iPhone19,4")
	if m == nil {
		t.Fatal("no Duo model")
	}
	if m.DeviceName != "iPhone Duo" || m.Board != "V68AP" || m.Version != "27.2.1" || m.Build != "24B91034" {
		t.Errorf("identity %+v", m)
	}
	if m.IPSWURL != "https://updates.cdn-apple.com/2026FallFCS/a553d457-a2b6-4b9d-86f9-2f9d67631fd6/iPhone19,4_27.2.1_24B91034_Restore.ipsw" {
		t.Errorf("IPSW URL %q", m.IPSWURL)
	}
	if m.IPSWSize != 13445557143 {
		t.Errorf("IPSW size %d", m.IPSWSize)
	}
	if m.SystemImage != "141-28898-100.dmg.aea" || m.SystemSize != 9529458688 {
		t.Errorf("system %s %d", m.SystemImage, m.SystemSize)
	}
	if m.CryptexImage != "141-28400-104.dmg.aea" || m.CryptexSize != 2415919104 {
		t.Errorf("cryptex %s %d", m.CryptexImage, m.CryptexSize)
	}
	if m.DeviceTree != "DeviceTree.v68ap.im4p" || m.DeviceTreePacked != 74466 || m.DeviceTreeSize != 74522 {
		t.Errorf("tree %s packed %d unpacked %d", m.DeviceTree, m.DeviceTreePacked, m.DeviceTreeSize)
	}
}

func TestModelLookups(t *testing.T) {
	if m := modelByDevice("iPhone14,7"); m == nil || m.Board != "D27AP" {
		t.Errorf("iPhone14,7 -> %+v", m)
	}
	if m := modelByDevice("iPhone19,4"); m == nil || m.Board != "V68AP" {
		t.Errorf("iPhone19,4 -> %+v", m)
	}
	if m := modelByDevice("iPhone1,1"); m != nil {
		t.Errorf("unknown device -> %+v", m)
	}
	if m := modelByIPSWSize(11435790353); m == nil || m.Device != "iPhone14,7" {
		t.Errorf("14 IPSW size -> %+v", m)
	}
	if m := modelByIPSWSize(13445557143); m == nil || m.Device != "iPhone19,4" {
		t.Errorf("Duo IPSW size -> %+v", m)
	}
	if m := modelByIPSWSize(42); m != nil {
		t.Errorf("unknown size -> %+v", m)
	}
}

func TestMembersFor(t *testing.T) {
	for _, m := range firmwareModels {
		members := membersFor(&m)
		want := 3
		if m.ExclaveImage != "" {
			want = 4
		}
		if len(members) != want {
			t.Fatalf("%s: %d members", m.Device, len(members))
		}
		tree, cryptex, system := members[0], members[1], members[len(members)-1]
		if m.ExclaveImage != "" {
			if x := members[2]; x.name != m.ExclaveImage || x.size != m.ExclaveSize || !x.stored {
				t.Errorf("%s exclave member %+v", m.Device, x)
			}
		}
		if tree.name != deviceTreeDir+m.DeviceTree || tree.size != m.DeviceTreeSize || tree.stored {
			t.Errorf("%s tree member %+v", m.Device, tree)
		}
		if cryptex.name != m.CryptexImage || cryptex.size != m.CryptexSize || !cryptex.stored {
			t.Errorf("%s cryptex member %+v", m.Device, cryptex)
		}
		if system.name != m.SystemImage || system.size != m.SystemSize || !system.stored {
			t.Errorf("%s system member %+v", m.Device, system)
		}
	}
}

// SPDX-License-Identifier: GPL-3.0-or-later

package main

// The firmwares iDroid runs, one entry per phone: what install downloads and unpacks,
// and what the app's FirmwareDownload.java carries in parallel (it changes with these).
// Sizes are the members' bytes in the IPSW (stored members: the file's own size); the
// device tree's packed and unpacked sizes differ (it is deflated in the archive).
//
// A new phone needs, besides its entry here: its codePatches (cache.go, by build),
// its platform node (registry.go reads it from the tree itself), its disabled daemons
// (launchd.go, from the first boots), and the app's download step plus ikernel's panel,
// sysctl and GPU answers (docs/duo.md keeps the list for the second phone).
type firmwareModel struct {
	Device     string // "iPhone14,7": -model, and hw.machine in the guest
	DeviceName string // "iPhone 14": what the app shows
	Board      string // "D27AP": the platform node; lowercase in the tree's file name
	Version    string // "27.2.1"
	Build      string // "24B156": selects the codePatches

	IPSWURL  string
	IPSWSize int64

	SystemImage  string
	SystemSize   uint64
	CryptexImage string
	CryptexSize  uint64
	// ExclaveOS, where the phone has exclaves: the normal OS reads assets from it
	// (the Duo's secure indicators, without which SpringBoard throws on its first
	// commit). Empty: none.
	ExclaveImage string
	ExclaveSize  uint64

	DeviceTree       string // base name under DeviceTreeDir
	DeviceTreePacked uint64 // in the archive
	DeviceTreeSize   uint64 // unpacked
}

const deviceTreeDir = "Firmware/all_flash/" // in the IPSW; the download keeps the base name

var firmwareModels = []firmwareModel{
	{
		Device: "iPhone14,7", DeviceName: "iPhone 14", Board: "D27AP",
		Version: "27.2.1", Build: "24B156",
		IPSWURL:     "https://updates.cdn-apple.com/2026FallFCS/c88fcdd7-5c0b-4f57-81f3-42fc081327fc/iPhone14,7_27.2.1_24B156_Restore.ipsw",
		IPSWSize:    11435790353,
		SystemImage: "141-10327-223.dmg.aea", SystemSize: 8388608000,
		CryptexImage: "141-09773-235.dmg.aea", CryptexSize: 2415919104,
		DeviceTree: "DeviceTree.d27ap.im4p", DeviceTreePacked: 51588, DeviceTreeSize: 51568,
	},
	{
		Device: "iPhone19,4", DeviceName: "iPhone Duo", Board: "V68AP",
		Version: "27.2.1", Build: "24B91034",
		IPSWURL:     "https://updates.cdn-apple.com/2026FallFCS/a553d457-a2b6-4b9d-86f9-2f9d67631fd6/iPhone19,4_27.2.1_24B91034_Restore.ipsw",
		IPSWSize:    13445557143,
		SystemImage: "141-28898-100.dmg.aea", SystemSize: 9529458688,
		CryptexImage: "141-28400-104.dmg.aea", CryptexSize: 2415919104,
		ExclaveImage: "141-27521-110.dmg.aea", ExclaveSize: 553648128,
		DeviceTree: "DeviceTree.v68ap.im4p", DeviceTreePacked: 74466, DeviceTreeSize: 74522,
	},
}

// defaultModel is what install prepares without -model: the phone iDroid runs today.
var defaultModel = &firmwareModels[0]

func modelByDevice(device string) *firmwareModel {
	for i := range firmwareModels {
		if firmwareModels[i].Device == device {
			return &firmwareModels[i]
		}
	}
	return nil
}

// modelByIPSWSize finds the phone a local IPSW holds: the archives' sizes differ.
func modelByIPSWSize(size int64) *firmwareModel {
	for i := range firmwareModels {
		if firmwareModels[i].IPSWSize == size {
			return &firmwareModels[i]
		}
	}
	return nil
}

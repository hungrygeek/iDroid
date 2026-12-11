// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/blacktop/lzfse-cgo"
)

// The IOKit registry ikernel serves (System/Library/Caches/idroid/registry.bin): the
// device's own DeviceTree, as iBoot hands it to XNU with placeholders filled in, in the
// IODeviceTree plane, and the IOService plane's services the system looks up (AMFI,
// IOResources, power, storage, input, the display). ikernel reads it (kernel/iokit.cpp).
//
// Output: OSSerializeBinary of a node tree; each node is a dictionary
//   {"name", "class", "chain" (classes, most derived first), "id",
//    "planes" (1 IOService, 2 IODeviceTree), "props", "children"}

// ---- values: what OSSerializeBinary has, in an order that is kept ----

type kv struct {
	k string
	v value
}

type value interface{}

type (
	vStr   string
	vData  []byte
	vNum   uint64 // 64-bit
	vU32   uint64 // 32-bit
	vBool  bool
	vArray []value
	vDict  []kv
)

func (d vDict) get(k string) (value, int) {
	for i, e := range d {
		if e.k == k {
			return e.v, i
		}
	}
	return nil, -1
}

// set replaces a key where it is (as a Python dict does) or appends it.
func (d *vDict) set(k string, v value) {
	if _, i := d.get(k); i >= 0 {
		(*d)[i].v = v
		return
	}
	*d = append(*d, kv{k, v})
}

func (d *vDict) del(k string) {
	if _, i := d.get(k); i >= 0 {
		*d = append((*d)[:i], (*d)[i+1:]...)
	}
}

// ---- the DeviceTree (flattened, as in XNU's pexpert/DeviceTree) ----

type dtProp struct {
	name        string
	value       []byte
	placeholder bool
}

type dtNode struct {
	props    []dtProp
	children []*dtNode
}

func (n *dtNode) prop(name string) ([]byte, bool) {
	for _, p := range n.props {
		if p.name == name {
			return p.value, true
		}
	}
	return nil, false
}

func parseDT(b []byte) (*dtNode, error) {
	var node func(off int) (*dtNode, int, error)
	node = func(off int) (*dtNode, int, error) {
		if off+8 > len(b) {
			return nil, 0, fmt.Errorf("short device tree")
		}
		nprops, nchildren := int(le.Uint32(b[off:])), int(le.Uint32(b[off+4:]))
		off += 8
		n := &dtNode{}
		for i := 0; i < nprops; i++ {
			if off+36 > len(b) {
				return nil, 0, fmt.Errorf("short device tree")
			}
			name := string(bytes.SplitN(b[off:off+32], []byte{0}, 2)[0])
			length := le.Uint32(b[off+32:])
			placeholder := length&0x80000000 != 0
			length &= 0x7FFFFFFF
			if off+36+int(length) > len(b) {
				return nil, 0, fmt.Errorf("short device tree")
			}
			n.props = append(n.props, dtProp{name, b[off+36 : off+36+int(length)], placeholder})
			off += 36 + int((length+3)&^3)
		}
		for i := 0; i < nchildren; i++ {
			c, next, err := node(off)
			if err != nil {
				return nil, 0, err
			}
			n.children = append(n.children, c)
			off = next
		}
		return n, off, nil
	}
	n, _, err := node(0)
	return n, err
}

// im4pPayload is the payload of an IM4P (DER), LZFSE-decompressed where it is compressed.
func im4pPayload(b []byte) ([]byte, error) {
	// SEQUENCE { IA5String "IM4P", IA5String type, IA5String description, OCTET STRING
	// payload, [SEQUENCE { INTEGER algorithm, INTEGER size }] }
	header := func(p int) (tag byte, start, end int, err error) {
		if p+2 > len(b) {
			return 0, 0, 0, fmt.Errorf("short IM4P")
		}
		tag = b[p]
		l := int(b[p+1])
		start = p + 2
		if l&0x80 != 0 {
			n := l & 0x7F
			if n > 4 || start+n > len(b) {
				return 0, 0, 0, fmt.Errorf("bad IM4P length")
			}
			l = 0
			for i := 0; i < n; i++ {
				l = l<<8 | int(b[start+i])
			}
			start += n
		}
		if start+l > len(b) {
			return 0, 0, 0, fmt.Errorf("short IM4P")
		}
		return tag, start, start + l, nil
	}
	tag, p, end, err := header(0)
	if err != nil || tag != 0x30 {
		return nil, fmt.Errorf("not an IM4P")
	}
	var fields [][]byte
	var tags []byte
	for p < end {
		t, s, e, err := header(p)
		if err != nil {
			return nil, err
		}
		fields, tags = append(fields, b[s:e]), append(tags, t)
		p = e
	}
	if len(fields) < 4 || string(fields[0]) != "IM4P" || tags[3] != 0x04 {
		return nil, fmt.Errorf("not an IM4P")
	}
	payload := fields[3]
	if bytes.HasPrefix(payload, []byte("bvx")) {
		out := lzfse.DecodeBuffer(payload)
		if len(out) == 0 {
			return nil, fmt.Errorf("cannot decompress the IM4P payload")
		}
		return out, nil
	}
	return payload, nil
}

// ---- the registry ----

type regNode struct {
	name, class string
	chain       []string
	planes      uint64
	props       vDict
	id          uint64
	children    []*regNode
}

// Synthetic identity per phone platform. A phone's model and regulatory numbers are
// left out where they are not known rather than borrowing another phone's. A platform
// with no entry (a watch's) is the first phone's, with watchFills over it, as it was.
type platformIdentity struct {
	serial, mlb, uuid, modelNumber, regulatory, volumePrefix string
	chip, board, cpuSubtype                                  uint32
}

var platformIdentities = map[string]platformIdentity{
	"D27AP": {"F2LXJ0NN0D27", "C07D27000000000AB", "6B0E3C9A-1D27-4F2A-9C11-D27A00000001",
		"MPUX3", "A2649", "D27A", 0x8110, 0x0E, 2}, // arm64e
	"V68AP": {"F2LXJ0NN0V68", "C07V68000000000AB", "6B0E3C9A-1680-4F2A-9C11-680A00000001",
		"", "", "680A", 0x8160, 0x0E, 12}, // arm64e_x1: its apps say so, and are refused without it
}

func identityFor(platform string) platformIdentity {
	if id, ok := platformIdentities[platform]; ok {
		return id
	}
	return platformIdentities["D27AP"]
}

func platformUUIDForDevice(device string) string {
	if m := modelByDevice(device); m != nil {
		return identityFor(m.Board).uuid
	}
	return identityFor("").uuid
}

// Values iBoot would fill in from syscfg; anything else left as a placeholder is dropped.
func fillsFor(id platformIdentity) map[string][]byte {
	fills := map[string][]byte{
		"serial-number":          []byte(id.serial + "\x00"),
		"mlb-serial-number":      []byte(id.mlb + "\x00"),
		"region-info":            []byte("CH/A\x00"),
		"config-number":          make([]byte, 16),
		"unique-chip-id":         u64(0x001A2B3C4D5E6F70),
		"chip-id":                u32(id.chip),
		"board-id":               u32(id.board),
		"mac-address-wifi0":      {0x02, 0xd2, 0x7a, 0x00, 0x00, 0x01},
		"mac-address-bluetooth0": {0x02, 0xd2, 0x7a, 0x00, 0x00, 0x02},
		"mac-address-ethernet0":  {0x02, 0xd2, 0x7a, 0x00, 0x00, 0x03},
		"local-mac-address":      {0x02, 0xd2, 0x7a, 0x00, 0x00, 0x01},
	}
	if id.modelNumber != "" {
		fills["model-number"] = []byte(id.modelNumber + "\x00")
	}
	if id.regulatory != "" {
		fills["regulatory-model-number"] = []byte(id.regulatory + "\x00")
	}
	return fills
}

// Properties XNU adds to device tree nodes at boot.
var added = map[string][]kv{
	"sep": {{"sepfw-loaded", vData(u32(1))}},
	"chosen": {
		// iBoot writes the panel's UI scale here (3: @3x, 390 x 844 points on this panel);
		// MobileGestalt's main-screen-scale and with it every UIKit size come from it.
		{"display-scale", vData(u32(3))},
	},
}

// The phone's alone, set by buildRegistry for the phone's tree.
var phoneAdded = map[string][]kv{
	"chosen": {
		// The fuse state iBoot reports. The template has zeros; this is a production-fused
		// device that has been demoted (certificate production/secure, effective AP
		// production status 0). It is the closest real state to this environment, where
		// nothing enforces the secure boot chain, and it is the one in which the firmware
		// itself skips activation (mobileactivationd "hactivates"): there is no SEP identity
		// or baseband to activate, and without it SpringBoard treats the device as bricked
		// and stays in Setup.
		{"certificate-production-status", vData(u32(1))},
		{"certificate-security-mode", vData(u32(1))},
		{"effective-production-status-ap", vData(u32(0))},
		{"effective-production-status-sep", vData(u32(1))},
		{"effective-security-mode-ap", vData(u32(1))},
		{"effective-security-mode-sep", vData(u32(1))},
	},
}

// What differs on a watch (Watch7,1: S9, board 8): the chip, and a panel at @2x. Set by
// buildRegistry for the tree it is given. The watch's tree keeps the fuse state its template has:
// the phone's stands in for an activation a phone needs before SpringBoard shows its Home Screen,
// and nothing of a watch's boot here was found to need one (its setup is pairing, which the
// firmware's own ForceNoBuddy leaves out: data.go).
var watchFills = map[string][]byte{
	"chip-id":                 u32(0x8310),
	"board-id":                u32(0x08),
	"regulatory-model-number": []byte("A2978\x00"),
}
var watchAdded = map[string][]kv{
	"chosen": {{"display-scale", vData(u32(2))}},
}
var deviceFills map[string][]byte
var deviceAdded map[string][]kv

// Nodes left out: hardware whose absence the system handles (xART: no gigalocker, no SEP
// object storage).
var removed = map[string]bool{"xART": true}

func u32(v uint32) []byte { return binary.LittleEndian.AppendUint32(nil, v) }
func u64(v uint64) []byte { return binary.LittleEndian.AppendUint64(nil, v) }

func cstr(b []byte) string { return string(bytes.SplitN(b, []byte{0}, 2)[0]) }

var base = []string{"IOService", "IORegistryEntry", "OSObject"}

func cat(a []string, b ...string) []string { return append(append([]string{}, b...), a...) }

type ids struct{ next uint64 }

func (i *ids) take() uint64 { i.next++; return i.next - 1 }

func dtToNodes(n *dtNode, id *ids, fills map[string][]byte) *regNode {
	var props vDict
	for _, p := range n.props {
		if p.placeholder {
			if f, ok := deviceFills[p.name]; ok {
				props.set(p.name, vData(f))
			} else if f, ok := fills[p.name]; ok {
				props.set(p.name, vData(f))
			}
			continue
		}
		props.set(p.name, vData(p.value))
	}
	name := "device-tree"
	if v, ok := n.prop("name"); ok && cstr(v) != "" {
		name = cstr(v)
	}
	for _, e := range added[name] {
		props.set(e.k, e.v)
	}
	for _, e := range deviceAdded[name] {
		props.set(e.k, e.v)
	}
	r := &regNode{name: name, class: "IOService", chain: []string{"IOService", "IORegistryEntry", "OSObject"},
		planes: 2, props: props, id: id.take()}
	for _, c := range n.children {
		v, _ := c.prop("name")
		if removed[cstr(v)] {
			continue
		}
		r.children = append(r.children, dtToNodes(c, id, fills))
	}
	return r
}

func service(name, cls string, chain []string, props vDict, id *ids) *regNode {
	p := vDict{{"IOClass", vStr(cls)}, {"IOProviderClass", vStr("IOResources")},
		{"IOMatchCategory", vStr(cls)}, {"IOUserClientClass", vStr(cls + "UserClient")}}
	for _, e := range props {
		p.set(e.k, e.v)
	}
	return &regNode{name: name, class: cls, chain: cat(chain, cls), planes: 1, props: p, id: id.take()}
}

func strs(s ...string) vArray {
	var a vArray
	for _, x := range s {
		a = append(a, vStr(x))
	}
	return a
}

// volumeUUID stands for a volume's UUID: made from the BSD name, the same every time.
func volumeUUID(prefix, bsd string) string {
	h := fnv.New32a()
	h.Write([]byte(bsd))
	return fmt.Sprintf("%s%08X-0000-4000-8000-000000000001", prefix, h.Sum32()%0xFFFFFFFF)
}

// platformOf reads the device's identity from the tree's root: the model and compatible
// properties, as iBoot hands them to XNU (the platform is compatible's first part).
// A tree without them is the first phone's.
func platformOf(dt *dtNode) (platform, model, compatible string) {
	modelB, okModel := dt.prop("model")
	compatB, okCompat := dt.prop("compatible")
	if !okModel || !okCompat || len(modelB) <= 1 || len(compatB) <= 1 {
		return "D27AP", "iPhone14,7\x00", "D27AP\x00iPhone14,7\x00AppleARM\x00"
	}
	platform = string(compatB)
	if i := strings.IndexByte(platform, 0); i >= 0 {
		platform = platform[:i]
	}
	if platform == "" {
		platform = "D27AP"
	}
	return platform, string(modelB), string(compatB)
}

func cameraServices(id *ids) []*regNode {
	return []*regNode{
		service("iDroidPreviewScaler", "AppleM2ScalerCSCDriver", base, vDict{
			{"IOSurfaceAcceleratorCapabilitiesDict", vDict{
				{"IOSurfaceAcceleratorFilterHorizontalTapsCount", vNum(2)},
				{"IOSurfaceAcceleratorFilterVerticalTapsCount", vNum(2)},
				{"IOSurfaceAcceleratorFilterHorizontalPhasesCount", vNum(256)},
				{"IOSurfaceAcceleratorFilterVerticalPhasesCount", vNum(256)},
				{"IOSurfaceAcceleratorFilterCoefficientsPrePointBits", vNum(2)},
				{"IOSurfaceAcceleratorFilterCoefficientsPostPointBits", vNum(8)},
				{"IOSurfaceAcceleratorCapabilitiesSymmetricScaling", vBool(false)},
				{"IOSurfaceAcceleratorCapabilitiesMaxHUpscale", vNum(4)},
				{"IOSurfaceAcceleratorCapabilitiesMaxVUpscale", vNum(4)},
				{"IOSurfaceAcceleratorCapabilitiesMaxHDownscale", vNum(4)},
				{"IOSurfaceAcceleratorCapabilitiesMaxVDownscale", vNum(4)},
				{"IOSurfaceAcceleratorCapabilitiesMinSourceWidth", vNum(2)},
				{"IOSurfaceAcceleratorCapabilitiesMinSourceHeight", vNum(2)},
				{"IOSurfaceAcceleratorCapabilitiesMinDestWidth", vNum(2)},
				{"IOSurfaceAcceleratorCapabilitiesMinDestHeight", vNum(2)},
			}},
		}, id),
		service("iDroidCamera", "AppleCamera", base, vDict{{"FirmwareLoaded", vBool(true)}}, id),
	}
}

func buildRegistry(dt *dtNode, camera bool) *regNode {
	id := &ids{0x100000100}
	// The tree says which device it is (platformOf): a phone's synthetic identity and
	// fuse state, or a watch's fills over the first phone's identity (identityFor),
	// as each was made.
	deviceFills, deviceAdded = nil, phoneAdded
	m, _ := dt.prop("model")
	watch := strings.HasPrefix(cstr(m), "Watch")
	if watch {
		deviceFills, deviceAdded = watchFills, watchAdded
	}
	platformName, model, compatible := platformOf(dt)
	identity := identityFor(platformName)
	tree := dtToNodes(dt, id, fillsFor(identity))
	var find func(n *regNode, name string) *regNode
	find = func(n *regNode, name string) *regNode {
		if n.name == name {
			return n
		}
		for _, c := range n.children {
			if r := find(c, name); r != nil {
				return r
			}
		}
		return nil
	}
	// Two display pipes are the foldable's; one panel keeps the digitizer and
	// framebuffer it has always had, below.
	foldable := find(tree, "dispsec") != nil
	// Only services the kernel implements (or that are harmless when present) are published:
	// a published service sends its clients down the hardware path.
	services := []*regNode{
		service("IOResources", "IOResources", base, vDict{{"IOKit", vBool(true)}, {"IOBSD", vBool(true)},
			{"IOConsoleUsers", vBool(true)}}, id),
		service("AppleMobileFileIntegrity", "AppleMobileFileIntegrity", base, nil, id),
		service("IOPMrootDomain", "IOPMrootDomain", base,
			vDict{{"SleepSupported", vBool(false)}, {"System Capabilities", vNum(0x1f)}}, id),
		service("IOCoreSurfaceRoot", "IOSurfaceRoot", base, nil, id), // IOSurface matches it by this name
		service("AppleSEPManager", "AppleSEPManager", base, nil, id),
		service("AppleKeyStore", "AppleKeyStore", base, nil, id),
	}
	if camera {
		services = append(services, cameraServices(id)...)
	}
	services = append(services,
		service("IOKitDiagnostics", "IOKitDiagnostics", base, nil, id),
		service("IOUserServer", "IOUserServer", base, nil, id),
	)
	// Storage: the NVMe-backed APFS container and its volumes, as the boot sees them.
	media := []string{"IOMedia", "IOStorage", "IOService", "IORegistryEntry", "OSObject"}
	const apfsContent = "41504653-0000-11AA-AA11-00306543ECAC"
	roleValues := map[string]uint64{"System": 0x1, "User": 0x2, "Recovery": 0x4, "VM": 0x8, "Preboot": 0x10,
		"Installer": 0x20, "Data": 0x40, "Baseband": 0x80, "Update": 0xC0, "xART": 0x100, "Hardware": 0x140}
	volume := func(bsd, role, name string, writable, sealed bool, snapshot string) *regNode {
		parts := strings.Split(bsd, "s")
		minor, _ := strconv.Atoi(parts[len(parts)-1])
		sealedStr := "No"
		if sealed {
			sealedStr = "Yes"
		}
		props := vDict{{"BSD Name", vStr(bsd)}, {"RoleValue", vNum(roleValues[role])}, {"BSD Major", vNum(1)},
			{"BSD Minor", vNum(uint64(minor + 3))}, {"Role", strs(role)}, {"FullName", vStr(name)},
			{"UUID", vStr(volumeUUID(identity.volumePrefix, bsd))}, {"Content", vStr(apfsContent)}, {"Writable", vBool(writable)},
			{"Sealed", vStr(sealedStr)}, {"Whole", vBool(false)}, {"Leaf", vBool(true)}, {"Removable", vBool(false)},
			{"Ejectable", vBool(false)}, {"Encrypted", vBool(!sealed)}, {"Size", vNum(4 << 30)},
			{"Preferred Block Size", vNum(4096)}, {"Open", vBool(true)}, {"Status", vStr("Online")}}
		var kids []*regNode
		if snapshot != "" {
			kids = append(kids, &regNode{name: snapshot, class: "AppleAPFSSnapshot", chain: cat(media, "AppleAPFSSnapshot"),
				planes: 1, id: id.take(), props: vDict{{"BSD Name", vStr(bsd + "s1")}, {"Role", strs(role)},
					{"Content", vStr(apfsContent)}, {"Writable", vBool(false)}}})
		}
		return &regNode{name: name, class: "AppleAPFSVolume", chain: cat(media, "AppleAPFSVolume"), planes: 1,
			id: id.take(), props: props, children: kids}
	}
	container := &regNode{name: "AppleAPFSContainer", class: "AppleAPFSContainer",
		chain:  []string{"AppleAPFSContainer", "IOStorage", "IOService", "IORegistryEntry", "OSObject"},
		planes: 1, id: id.take(),
		props: vDict{{"BSD Name", vStr("disk0s1")}, {"Content", vStr("EF57347C-0000-11AA-AA11-00306543ECAC")},
			{"UUID", vStr(identity.volumePrefix + "0000-0000-4000-8000-0000000000C0")}}}
	container.children = []*regNode{
		volume("disk0s1s1", "System", "System", false, true, "com.apple.os.update-0000000000000000"),
		volume("disk0s1s2", "Data", "Data", true, false, ""),
		volume("disk0s1s3", "Preboot", "Preboot", true, false, ""),
		volume("disk0s1s4", "VM", "VM", true, false, ""),
		volume("disk0s1s5", "Update", "Update", true, false, ""),
		volume("disk0s1s6", "xART", "xART", true, false, ""),
		volume("disk0s1s7", "Hardware", "Hardware", true, false, ""),
	}
	physical := &regNode{name: "APPLE SSD", class: "IOMedia", chain: media, planes: 1, id: id.take(),
		props: vDict{{"BSD Name", vStr("disk0")}, {"Whole", vBool(true)}, {"Size", vNum(128 << 30)},
			{"BSD Major", vNum(1)}, {"BSD Minor", vNum(0)}, {"Preferred Block Size", vNum(4096)},
			{"Content", vStr("GUID_partition_scheme")}}}
	physical.children = []*regNode{{name: "Container", class: "IOMedia", chain: media, planes: 1, id: id.take(),
		props: vDict{{"BSD Name", vStr("disk0s1")}, {"Content", vStr(strings.Replace(apfsContent, "41504653", "7C3457EF", 1))},
			{"BSD Major", vNum(1)}, {"BSD Minor", vNum(1)}, {"Preferred Block Size", vNum(4096)},
			{"Whole", vBool(false)}, {"Size", vNum(128 << 30)}},
		children: []*regNode{container}}}
	services = append(services, physical)

	// Input. Touch: the panel's sensor as a generic HID digitizer (an IOHIDEventService the
	// HID event system in backboardd opens through IOHIDEventServicePlugin). On the phone
	// the sensor is AppleMultitouchSPI, whose frames a user-space plug-in turns into events
	// with firmware and calibration that are not here; a touch screen that reports
	// finished digitizer events is what the host's touches amount to. Buttons: the side
	// and volume buttons, keys of the consumer page. A foldable's digitizers are made
	// with its displays below, one a panel; one panel's is this one, as it was.
	if !foldable {
		services = append(services, hidService(id, "touchscreen", "Touchscreen", 0x0D, 0x04, vDict{{"DisplayIntegrated", vBool(true)}}))
	}
	services = append(services, hidService(id, "buttons", "Buttons", 0x0C, 0x01, nil))
	// The motion sensors: the phones' (a watch's are not fed by anything yet). The
	// foldable's hinge and device state are added with its second display below.
	if !watch {
		services = append(services, motionServices(id)...)
		services = append(services, ringerService(id))
	}

	services = append(services, batteryService(id))

	// One Data volume holds everything here: without the separate User volume (and the
	// sessions restore binds to it) the tree must not announce the split layout, or
	// usermanagerd refuses to boot with no user sessions.
	if fs := find(tree, "filesystems"); fs != nil {
		fs.props.del("e-apfs")
	}
	var drop func(n *regNode, name string)
	drop = func(n *regNode, name string) {
		kept := n.children[:0]
		for _, c := range n.children {
			if c.name != name {
				kept = append(kept, c)
			}
		}
		n.children = kept
		for _, c := range n.children {
			drop(c, name)
		}
	}
	// No Wi-Fi chip is emulated: with the tree's wlan node launchd loads wifid, which then
	// never gets as far as serving its clients, and they wait for it forever. Without the
	// node the job is not loaded and lookups of its services fail at once.
	drop(tree, "wlan")
	// No modem either: without the baseband node launchd loads CommCenter's non-cellular
	// job and the telephony stack answers as on a Wi-Fi-only device, instead of waiting
	// for a baseband that never boots.
	drop(tree, "baseband")
	if foldable {
		// The Duo's panels are round-cornered (59 points outside, 55 inside) and
		// iOS masks the framebuffer by the tree's display-corner-radius, on the
		// product node and each display. The foldable it runs on is square, so
		// no corner is blacked out.
		var square func(n *regNode)
		square = func(n *regNode) {
			if v, _ := n.props.get("display-corner-radius"); v != nil {
				if data, ok := v.(vData); ok {
					n.props.set("display-corner-radius", vData(make([]byte, len(data))))
				}
			}
			for _, c := range n.children {
				square(c)
			}
		}
		square(tree)
		// Display: the framebuffer service sits on the DeviceTree's display pipes, where
		// IOMobileFramebuffer.framework looks for device_type and the panel properties.
		// The Duo has two (disp0, dispsec). Each pipe has its own digitizer, tied to it
		// by the display's UUID (backboardd asks a touchscreen for its displayUUID and
		// the framebuffer for its IOMFBUUID; without the tie a two-panel phone's touches
		// go nowhere). iDroidDisplay is ikernel's own index of the pipe, for routing
		// the host's touches.
		for i, pipe := range []string{"disp0", "dispsec"} {
			if d := find(tree, pipe); d != nil {
				// The product node's framebuffer-identifier is the display's UUID.
				uuid := fmt.Sprintf("6B0E3C9A-0000-4F2A-9C11-44495350000%d", i)
				if product := find(tree, fmt.Sprintf("display%d", i)); product != nil {
					if v, _ := product.props.get("framebuffer-identifier"); v != nil {
						if data, ok := v.(vData); ok && cstr(data) != "" {
							uuid = cstr(data)
						}
					}
				}
				props := vDict{{"IOClass", vStr("IOMobileFramebufferShim")}, {"IOProviderClass", vStr("AppleARMIODevice")},
					{"IOUserClientClass", vStr("IOMobileFramebufferUserClient")}, {"IOMFBDisplayExternal", vBool(false)},
					{"IOMFBUUID", vStr(uuid)}}
				// What the framework asks the service, from the pipe it sits on: numbers
				// there, where the tree holds them as data.
				for _, k := range []string{"primary", "canvas-width", "canvas-height", "surface-type"} {
					if v, _ := d.props.get(k); v != nil {
						if data, ok := v.(vData); ok && len(data) == 4 {
							props.set(k, vNum(le.Uint32(data)))
						}
					}
				}
				d.children = append(d.children, &regNode{name: pipe, class: "IOMobileFramebufferShim",
					chain: append([]string{"IOMobileFramebufferShim", "IOMobileFramebuffer"}, base...), planes: 1, id: id.take(),
					props: props})
				name := "touchscreen"
				if i > 0 {
					name = fmt.Sprintf("touchscreen%d", i)
				}
				if i == 1 {
					// The hinge-angle service iOS poses a foldable by (event type 44):
					// ikernel reports the host's angle. CoreMotion's clients match it as
					// the sensor usage 0x20/0xE4, locationd as FF0C/0x21, so it says both.
					// CoreMotion also opens the SPU plug-in on these services.
					spu := vDict{{"3BC5CC87-845E-48AB-A9C2-9436001BA68A",
						vStr("AppleSPU.kext/PlugIns/AppleSPULib.plugin")}}
					services = append(services, hidService(id, "hinge", "Hinge Angle", 0xFF0C, 0x21,
						vDict{{"Authenticated", vBool(true)}, {"IOCFPlugInTypes", spu},
							{"DeviceUsagePairs", vArray{
								vDict{{"DeviceUsagePage", vNum(0xFF0C)}, {"DeviceUsage", vNum(0x21)}},
								vDict{{"DeviceUsagePage", vNum(0x20)}, {"DeviceUsage", vNum(0xE4)}}}}}))
					// And the device state CoreMotion poses the displays by (FF0C/0x1D,
					// a vendor-defined report): orientation, hinge state and pose.
					services = append(services, hidService(id, "device-state", "Device State", 0xFF0C, 0x1D,
						vDict{{"Authenticated", vBool(true)}, {"IOCFPlugInTypes", spu}}))
				}
				services = append(services, hidService(id, name, "Touchscreen", 0x0D, 0x04,
					vDict{{"DisplayIntegrated", vBool(true)}, {"Authenticated", vBool(true)}, {"displayUUID", vStr(uuid)},
						{"LocationID", vNum(uint64(i + 1))}, {"iDroidDisplay", vNum(uint64(i))}}))
			}
		}
	} else if disp0 := find(tree, "disp0"); disp0 != nil {
		// Display: the framebuffer service sits on the DeviceTree's display pipe (disp0), where
		// IOMobileFramebuffer.framework looks for device_type and the panel properties.
		disp0.children = append(disp0.children, &regNode{name: "disp0", class: "IOMobileFramebufferShim",
			chain: append([]string{"IOMobileFramebufferShim", "IOMobileFramebuffer"}, base...), planes: 1, id: id.take(),
			props: vDict{{"IOClass", vStr("IOMobileFramebufferShim")}, {"IOProviderClass", vStr("AppleARMIODevice")},
				{"IOUserClientClass", vStr("IOMobileFramebufferUserClient")}, {"IOMFBDisplayExternal", vBool(false)}}})
	}
	// The platform expert is named after the board and carries the device tree root's model
	// and compatible (platformOf); a tree without them is taken for the first phone's.
	platform := &regNode{name: platformName, class: "AppleARMPE",
		chain: []string{"AppleARMPE", "IOPlatformExpert", "IOService", "IORegistryEntry", "OSObject"}, planes: 1, id: id.take(),
		props: vDict{{"IOPlatformSerialNumber", vStr(identity.serial)},
			{"IOPlatformUUID", vStr(identity.uuid)},
			{"model", vData(model)}, {"compatible", vData(compatible)},
			{"IOPolledInterface", vStr("")}},
		children: services}
	return &regNode{name: "Root", class: "IORegistryEntry", chain: []string{"IORegistryEntry", "OSObject"}, planes: 3,
		id: 0x100000100 - 1, props: vDict{{"IOKitBuildVersion", vStr("Darwin Kernel Version 27.2.0")},
			{"OSKernelCPUType", vU32(0x0100000C)}, {"OSKernelCPUSubtype", vU32(identity.cpuSubtype)},
			{"IORegistryPlanes", vDict{{"IOService", vStr("IOService")}, {"IODeviceTree", vStr("IODeviceTree")}}}},
		children: []*regNode{platform, tree}}
}

// powerd matches this IOPMPowerSource. The kernel overlays one host reading per
// request. Capacities are in mAh, except CurrentCapacity and MaxCapacity (percent).
func batteryService(id *ids) *regNode {
	return service("AppleSmartBattery", "AppleSmartBattery", cat(base, "IOPMPowerSource"),
		vDict{{"IOUserClientClass", vStr("AppleSmartBatteryManagerUserClient")},
			{"BatteryInstalled", vBool(false)}, {"ExternalConnected", vBool(false)},
			{"AppleRawExternalConnected", vBool(false)}, {"ExternalChargeCapable", vBool(false)},
			{"IsCharging", vBool(false)}, {"FullyCharged", vBool(false)}, {"AtCriticalLevel", vBool(false)},
			{"CurrentCapacity", vNum(0)}, {"MaxCapacity", vNum(100)},
			{"AppleRawCurrentCapacity", vNum(0)}, {"AppleRawMaxCapacity", vNum(3279)},
			{"NominalChargeCapacity", vNum(3279)}, {"DesignCapacity", vNum(3279)},
			{"Voltage", vNum(0)}, {"Amperage", vNum(0)}, {"InstantAmperage", vNum(0)},
			{"Temperature", vNum(0)}, {"CycleCount", vNum(0)},
			{"BatteryData", vDict{{"DesignCapacity", vNum(3279)}, {"NominalChargeCapacity", vNum(3279)},
				{"FullAvailableCapacity", vNum(3279)}, {"AppleRawMaxCapacity", vNum(3279)},
				{"AppleRawCurrentCapacity", vNum(0)}, {"StateOfCharge", vNum(0)},
				{"Voltage", vNum(0)}, {"CycleCount", vNum(0)}}},
			// Stable synthetic serial: Android's gauge does not report a battery serial.
			{"Serial", vStr("IDROIDBATTERY001")}}, id)
}

// ---- OSSerializeBinary ----

const (
	sDict, sArray, sNumber, sSymbol, sString, sData, sBool = 0x01000000, 0x02000000, 0x04000000, 0x08000000, 0x09000000, 0x0A000000, 0x0B000000
	sEnd                                                   = 0x80000000
)

type ser struct{ out []byte }

func (s *ser) word(w uint32) { s.out = le.AppendUint32(s.out, w) }
func hidService(id *ids, name, product string, page, usage uint64, extra vDict) *regNode {
	props := vDict{{"IOClass", vStr("IOHIDEventDriver")}, {"IOProviderClass", vStr("IOHIDInterface")},
		{"IOUserClientClass", vStr("IOHIDEventServiceUserClient")},
		{"HIDServiceSupport", vBool(true)}, {"Built-In", vBool(true)},
		{"Transport", vStr("SPI")}, {"Product", vStr(product)}, {"Manufacturer", vStr("Apple Inc.")},
		{"VendorID", vNum(0x05AC)}, {"ProductID", vNum(0)}, {"LocationID", vNum(0)},
		{"PrimaryUsagePage", vNum(page)}, {"PrimaryUsage", vNum(usage)},
		{"DeviceUsagePairs", vArray{vDict{{"DeviceUsagePage", vNum(page)}, {"DeviceUsage", vNum(usage)}}}},
		{"ReportInterval", vNum(8333)}}
	for _, e := range extra {
		props.set(e.k, e.v)
	}
	return &regNode{name: name, class: "IOHIDEventDriver", chain: cat(base, "IOHIDEventDriver", "IOHIDEventService"),
		planes: 1, id: id.take(), props: props}
}

// Motion: the AOP's sensors with the usage pairs the DeviceTree gives them (device-usage-page,
// device-usage of aop/iop-aop-nub/accel, gyro, compass), and what the AOP works out from them
// itself, as locationd looks it up: device motion on Apple's motion page (whose latest sample
// locationd reads through IOHIDLib's FastPath) and the sensor page's device orientation. All
// fed by the host's sensors.
func motionServices(id *ids) []*regNode {
	return []*regNode{hidService(id, "accel", "Accelerometer", 0xFF00, 0x03, nil),
		hidService(id, "gyro", "Gyro", 0xFF00, 0x09, nil),
		hidService(id, "compass", "Compass", 0xFF00, 0x0A, nil),
		hidService(id, "devicemotion", "Device Motion", 0xFF0C, 0x05, vDict{
			{"IOCFPlugInTypes", vDict{{"0B842ADD-C395-4352-95F6-6585EB515623", vStr("IOHIDFamily.kext/PlugIns/IOHIDLib.plugin")}}}}),
		hidService(id, "orientation", "Device Orientation", 0x20, 0x8A, nil)}
}

// The ring/silent switch: a telephony device whose Ringer key (0x2E) is down at ring. At start
// backboardd asks the built-in telephony device for the key, and without one it takes the
// switch for at silent: the ringer's HUD showed silent mode, on every boot. The kernel
// answers with the host's ringer mode.
func ringerService(id *ids) *regNode {
	return hidService(id, "ringer", "Ringer", 0x0B, 0x01, nil)
}

func (s *ser) bytes(b []byte) {
	s.out = append(s.out, b...)
	for len(s.out)%4 != 0 {
		s.out = append(s.out, 0)
	}
}

func (s *ser) value(v value, last bool) {
	e := uint32(0)
	if last {
		e = sEnd
	}
	switch x := v.(type) {
	case vStr: // OSString: length without the NUL
		s.word(sString | e | uint32(len(x)))
		s.bytes([]byte(x))
	case vData:
		s.word(sData | e | uint32(len(x)))
		s.bytes(x)
	case vNum:
		s.word(sNumber | e | 64)
		s.out = le.AppendUint64(s.out, uint64(x))
	case vU32:
		s.word(sNumber | e | 32)
		s.out = le.AppendUint64(s.out, uint64(x))
	case vBool:
		b := uint32(0)
		if x {
			b = 1
		}
		s.word(sBool | e | b)
	case vDict:
		s.word(sDict | e | uint32(len(x)))
		for i, item := range x {
			kb := append([]byte(item.k), 0)
			s.word(sSymbol | uint32(len(kb)))
			s.bytes(kb)
			s.value(item.v, i == len(x)-1)
		}
	case vArray:
		s.word(sArray | e | uint32(len(x)))
		for i, item := range x {
			s.value(item, i == len(x)-1)
		}
	default:
		panic(fmt.Sprintf("registry: no serialization for %T", v))
	}
}

func nodeValue(n *regNode) value {
	var children vArray
	for _, c := range n.children {
		children = append(children, nodeValue(c))
	}
	if children == nil {
		children = vArray{}
	}
	return vDict{{"name", vStr(n.name)}, {"class", vStr(n.class)}, {"chain", strs(n.chain...)},
		{"id", vNum(n.id)}, {"planes", vNum(n.planes)}, {"props", n.props}, {"children", children}}
}

func serializeRegistry(root value) []byte {
	s := &ser{out: []byte{0xd3, 0, 0, 0}}
	s.value(root, true)
	return s.out
}

func readDeviceTree(path string) (*dtNode, []byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	b := raw
	if len(b) > 0 && b[0] == 0x30 {
		if b, err = im4pPayload(b); err != nil {
			return nil, nil, err
		}
	}
	dt, err := parseDT(b)
	return dt, raw, err
}

// makeRegistry turns the phone's DeviceTree (an IM4P, or its payload) into registry.bin.
func makeRegistry(devicetree, out string, camera bool) error {
	dt, _, err := readDeviceTree(devicetree)
	if err != nil {
		return err
	}
	return os.WriteFile(out, serializeRegistry(nodeValue(buildRegistry(dt, camera))), 0o644)
}

// Bump whenever what buildRegistry makes changes: a root made before is made again at its
// next boot (refreshRegistry). 9 is past both 6 (the first phone's motion sensors and
// ringer) and the Duo branch's 8 (its two panels): a Duo root gets the motion sensors,
// and either phone's root its model and identity, at its next boot.
const registryVersion = "9\n"

// The same for what buildRegistry makes of a watch's tree alone, so that a change there makes
// the watches' registries again and leaves the phones' (which keep no tree to make one from
// where an older fwprep installed them). The foldable changed nothing of a watch's.
const watchRegistryVersion = "3.1\n"

// stampFor is the version a registry made from this tree is stamped with.
func stampFor(dt *dtNode) string {
	if m, _ := dt.prop("model"); strings.HasPrefix(cstr(m), "Watch") {
		return watchRegistryVersion
	}
	return registryVersion
}

// Where a root keeps its registry, the stamp of the version that made it, and the device
// tree it was made from.
const (
	registryDir   = "System/Library/Caches/idroid"
	registryFile  = "registry.bin"
	registryStamp = "registry.version"
	registryTree  = "DeviceTree"
	registryModel = "model"
)

// rootModel is the device a root's registry describes, by its stamp, or "" where an
// older fwprep made the root and left none.
func rootModel(root string) string {
	b, _ := os.ReadFile(filepath.Join(root, registryDir, registryModel))
	return strings.TrimSpace(string(b))
}

// refreshRegistry makes the root's registry again when an older fwprep made it: from the
// kept device tree, from a downloaded tree, or in place (registry_migrate.go).
func refreshRegistry(root, tree string) (bool, error) {
	dir := filepath.Join(root, registryDir)
	stamp, err := os.ReadFile(filepath.Join(dir, registryStamp))
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	dt, _, keptErr := readDeviceTree(filepath.Join(dir, registryTree))
	if keptErr == nil {
		if string(stamp) == stampFor(dt) {
			return false, nil
		}
		return true, writeRegistry(dir, dt, nil)
	}
	if err == nil && string(stamp) == registryVersion {
		return false, nil
	}
	if tree != "" {
		return true, installRegistry(root, tree)
	}
	if !os.IsNotExist(keptErr) {
		return false, fmt.Errorf("read retained device tree: %w", keptErr)
	}
	switch string(stamp) {
	// 6 and 8 too: without a tree, the in-place migration (battery, the motion sensors
	// and the ringer where they are missing) is what either phone's registry still needs,
	// and everything else in it, a foldable's panels included, stays as it was made.
	case "", "1\n", "2\n", "3\n", "4\n", "5\n", "6\n", "7\n", "8\n":
		return true, migrateRegistry(dir)
	default:
		return false, fmt.Errorf("cannot migrate registry version %q without its device tree", stamp)
	}
}

// installRegistry makes the root's registry from the device tree, and keeps the tree and
// the version beside it.
func installRegistry(root, tree string) error {
	dt, raw, err := readDeviceTree(tree)
	if err != nil {
		return err
	}
	dir := filepath.Join(root, registryDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return writeRegistry(dir, dt, raw)
}

func writeRegistry(dir string, dt *dtNode, keepTree []byte) error {
	if keepTree != nil {
		if err := writeFileAtomic(filepath.Join(dir, registryTree), keepTree); err != nil {
			return err
		}
	}
	if err := writeIdentity(dir, dt); err != nil {
		return err
	}
	// The device this registry describes, one line: the tree's own model, for ikernel's
	// phone table (panel, sysctl) and for fwprep itself (data.go, launchd.go). The
	// identity beside it (identity.go) is missing for the first phone and carries at
	// most one panel, so neither stands in for the other. Both before the stamp, which
	// then says the root has them.
	_, model, _ := platformOf(dt)
	if err := writeFileAtomic(filepath.Join(dir, registryModel), []byte(cstr([]byte(model))+"\n")); err != nil {
		return err
	}
	return writeRegistryAndStamp(dir, nodeValue(buildRegistry(dt, false)), stampFor(dt))
}

func writeRegistryAndStamp(dir string, v value, stamp string) error {
	if err := writeFileAtomic(filepath.Join(dir, registryFile), serializeRegistry(v)); err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, registryStamp), []byte(stamp))
}

func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	_, writeErr := tmp.Write(data)
	closeErr := tmp.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), path)
}

func registryCmd(args []string) error {
	fl := flag.NewFlagSet("registry", flag.ExitOnError)
	root := fl.String("root", "", "the root whose registry to make again if an older fwprep made it")
	camera := fl.Bool("camera", false, "include the experimental D27 camera and preview scaler in an output registry")
	fl.Parse(args)
	if *root != "" {
		if *camera || fl.NArg() > 1 {
			usage()
		}
		made, err := refreshRegistry(*root, fl.Arg(0))
		if made {
			fmt.Println("registry: made again")
		}
		return err
	}
	if fl.NArg() != 2 {
		usage()
	}
	return makeRegistry(fl.Arg(0), fl.Arg(1), *camera)
}

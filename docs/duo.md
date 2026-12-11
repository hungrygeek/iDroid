# iPhone Duo port

Running the Duo's system (`iPhone19,4`) instead of the iPhone 14's, aimed at a
Galaxy Z Fold 8. Status: in an arm64 Android emulator, on the CPU renderer, both
screens work. The outer Home Screen boots at its exact 1398 x 2034 canvas;
sweeping the hinge lights the inner scene (2007 x 2853 scanout, landscape once
turned), inner touch launches Settings, and folding back sleeps the phone, from
which the side button wakes the outer screen in the same app. Settings, Notes,
Safari, Photos, Calendar and Maps have been opened outside. Sound and DNS are
proven in the emulator (below); a physical Fold 8 and the GPU on Adreno are
still untested. Nothing here needs firmware
committed: downloads stay in the ignored `work/` directory or `/tmp`.

## The firmware

iOS 27.2.1 (build `24B91034`) for `iPhone19,4`, board `V68AP` (platform `t8160`,
A20 Pro), signed at the time of writing:

| What | Value |
| --- | --- |
| IPSW | `iPhone19,4_27.2.1_24B91034_Restore.ipsw`, 13,445,557,143 bytes, sha1 `92363475465b48ae8e587914347daf12838c690f` |
| URL | `https://updates.cdn-apple.com/2026FallFCS/a553d457-a2b6-4b9d-86f9-2f9d67631fd6/iPhone19,4_27.2.1_24B91034_Restore.ipsw` (from `https://api.ipsw.me/v4/device/iPhone19,4`) |
| System (`OS`, Erase) | `141-28898-100.dmg.aea`, 9,529,458,688 |
| OS cryptex (`Cryptex1,SystemOS`) | `141-28400-104.dmg.aea`, 2,415,919,104 |
| Device tree | `Firmware/all_flash/DeviceTree.v68ap.im4p`, 74,466 packed / 74,522 unpacked |

Roles come from the IPSW's `BuildManifest.plist`; sizes from its central directory
(both fetched by range request). Install also uses ExclaveOS
`141-27521-110.dmg.aea` (553,648,128). The AppOS cryptex and the Update variant's
smaller System image are not used.

## The device tree

`fwprep registry` builds the Duo's tree into `registry.bin` unmodified (482,532
bytes, platform `V68AP`, no `D27AP` left). Notable nodes, from walking it with the
existing `parseDT`:

- Two display pipes, `arm-io/disp0` and `arm-io/dispsec` (mirrored structure),
  plus `dispext0` (external) and `display-crossbar0`. Panel parameters live under
  `product/display0` and `product/display1`.
- Two touch stacks: `mtp/iop-mtp-nub/multi-touch` and `multi-touch2`, with
  `display-eeprom`/`display-eeprom-2` and `mogul-display`/`mogul-display2` beside them.
- Sensors under `aop/iop-aop-nub` (`als`, `als2a`, `als2b`, `prox`, `gyro`,
  `gyro_1`). No node named for the hinge, fold, hall or lid exists at any depth:
  hinge state presumably arrives through the Multitouch or AOP firmware, whose
  protocol is the hinge work (below).
- No top-level `wlan` node (only `wlan-heb`/`wlan-idc` power nodes), so the tree
  surgery that drops `wlan`/`baseband` is already a no-op where it should be.

## Done and observed

- Firmware: per-phone model table, Duo picker/download/install, ExclaveOS
  (SpringBoard throws without its secure-indicator assets), SHA3-256 sealed APFS,
  `arm64e_x1` cache (fwprep rewrites the PAuth_LR/CPA forms in code sections; the
  kernel emulates what remains), and the `24B91034` renderer patches.
- Kernel/app: Duo identity, two framebuffers tied to per-display digitizers by the
  tree's `framebuffer-identifier` UUIDs, a synthesized hinge HID service
  (FF0C/0x21, event type 44: angle, mechanical angle, velocity, state), display
  selection over the panel link, and locationd kept on the Duo.
- Pose: the hinge event carries a vendor child (FF0C/0x80) with the travel's
  progress between the stops. Without it CoreMotion's angle arrives but its
  progress stays zero, and SpringBoard never moves its pose. With it the pose
  follows a sweep both ways. The side dock and status column are the Duo's own:
  iOS calls the outer scene portrait and the inner landscapeRight, and keys that
  layout on the exact point size.
- Geometry: outer 1398 x 2034 at 460 ppi; inner 1878 x 2670 at 430 ppi rendered
  at 2007 x 2853, a portrait scanout of a landscape panel (`display-rotation`
  270), which the app turns a quarter turn clockwise, touch and GPU layer
  included, in a landscape window. By default on a Fold 8 the canvases are
  1398 x 2043 and 2007 x 2658: the Duo's point widths at the Fold's aspect, so
  no bars, crop or stretch. iOS keys its layout on the exact point size
  (SpringBoardHome matches SpringBoardServices' `_SBDisplayMetrics` to name the
  screen type), so ikernel puts the host sizes in that table and reports a panel
  of the canvas's size; changing the widths instead of the lengths kept the dock
  but lost the side status bar and inner touch, which is why the lengths move.
  Boots show both Home Screens with the side dock and status column, inner touch
  launching Settings, and folding back; the inner Home Screen's large widgets
  drew only their labels. The stock canvas is a setting.

- Hinge animation plumbing: `HingeLink.java` streams Android's
  `Sensor.TYPE_HINGE_ANGLE` continuously (angle, velocity, timestamp) over the
  panel link, and a live sensor suppresses the synthetic open/closed ends so a
  screen handover cannot snap the guest mid-animation. `tools/panel.py hinge
  0 180 3` sweeps it in the emulator, and the pose follows it. How smooth the
  authentic animation is on hardware is unproven: the emulator's CPU renderer
  takes tens of seconds over a switch, and Android decides when the physical
  screen hands over, so the early part plays on the outer screen and the rest
  inside.
- Audio and DNS: `scripts/test-audio.sh` passes in the Duo system
  (`ok tone: 4.03 s at 440.0 Hz, 0 breaks`). Its clock now advances every
  elapsed period, not one a HAL call, so a slow host no longer leaves the mix
  resampled flat; pitch is measured outside the 50 ms fades, as breaks already
  were. With `idroid-dns` running, the guest resolver returned example.com's
  `172.66.147.243` and `104.20.23.154`, and a Network.framework probe reached
  `ready [C1 connected example.com:443 tcp, ... interface: en0, ipv4]`. POSIX
  `getaddrinfo` still answers error 8: the daemon serves Network.framework.
  Real speakers remain a physical-device check.

## Still open, in order

1. A physical Fold 8: the hinge sensor, screen handover, touch, landscape
   window and layout are emulator-tested only. Closing sleeps the guest, so a
   fold back needs a wake.
2. GPU: the host resizes its one window per panel and tells the library
   (`rvg_android_set_window_size`; another size falls back to the panel link
   with an older library). The patched library and host now build here: a Mac
   with only the Command Line Tools takes the digest-checked metallibs
   committed in the GPU sources, as Linux does, instead of Xcode's Metal
   toolchain. The guest bundle still needs Xcode's iOS SDK to rebuild (this
   port changes no bundle source, and the wire version is still 3). The built
   library loads in the emulator and its harness passes the window-size calls,
   then the runtime refuses the emulator's Vulkan as below its floor (no
   `VK_EXT_robustness2`),
   so whether Adreno renders, and at what speed, needs the Fold 8 itself. The
   A20 GPU profile is also unknown.
3. The default Mercury wallpaper renders black and the Weather and Calendar
   widgets are blank (not urgent), and a daemon spins.
4. After the basics: GPS first (Android location into locationd), then the
   microphone (the audio link's other direction), then the camera (Android
   Camera2 frames as an iOS capture device: preview and stills before video).
   Cellular and iMessage are not expected. Native boot into iOS is a separate,
   future problem; this runs as an Android app first.

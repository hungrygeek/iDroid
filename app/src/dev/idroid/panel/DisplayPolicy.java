// SPDX-License-Identifier: GPL-3.0-or-later

package dev.idroid.panel;

import android.content.Context;

import java.util.ArrayList;
import java.util.List;

/**
 * Which guest display is on the host's live screen, and the canvas it renders.
 *
 * A foldable lights one screen at a time, so the live window's size is enough for
 * basic selection: a Galaxy Z Fold 8 is 1248 x 1824 closed and 1848 x 2448 open.
 * The Duo's inner framebuffer is a portrait scanout of a landscape panel (its tree
 * says display-rotation 270, and iOS calls the scene landscapeRight), so the host
 * turns it a quarter turn clockwise and asks Android for a landscape window.
 *
 * The Fold 8 canvas keeps the Duo's @3x point widths and changes only the lengths
 * (466 x 681 outside, 669 x 886 inside), so iOS lays the Fold's aspect out itself
 * with no bars, crop or stretch. Width is the dimension its status bar and touch
 * measure by, and ikernel teaches its exact-size layout table the new sizes
 * (kernel/loader.cpp); a boot with the widths changed instead lost the side
 * status bar and inner touch. The stock canvas stays a setting.
 */
final class DisplayPolicy {
    private static final String PREF = "fold8_native_canvas";
    private static final int[][] STOCK = {{1398, 2034}, {2007, 2853}};
    private static final int[][] FOLD8 = {{1398, 2043}, {2007, 2658}};

    private DisplayPolicy() {}

    static boolean duo(Context c) {
        return "iPhone19,4".equals(FirmwareDownload.installedModel(c).device);
    }

    static int displayFor(Context c, int width, int height) {
        if (!duo(c)) return 0;
        return Math.min(width, height) >= 1400 ? 1 : 0;
    }

    static boolean nativeCanvas(Context c) {
        return c.getSharedPreferences("setup", Context.MODE_PRIVATE).getBoolean(PREF, true);
    }

    static void setNativeCanvas(Context c, boolean on) {
        c.getSharedPreferences("setup", Context.MODE_PRIVATE).edit().putBoolean(PREF, on).apply();
    }

    /** Whether the framebuffer is shown a quarter turn clockwise (the inner panel). */
    static boolean rotated(Context c, int display) {
        return duo(c) && display == 1;
    }

    /** The shape on the host's screen, after that turn. */
    static float aspect(Context c, int display) {
        int[] canvas = (nativeCanvas(c) ? FOLD8 : STOCK)[display == 1 ? 1 : 0];
        return rotated(c, display) ? (float) canvas[1] / canvas[0] : (float) canvas[0] / canvas[1];
    }

    /**
     * The GPU host's starting window (gpu-host --mode): display 0's canvas. Its
     * default is the iPhone 14's panel; the window then takes whichever canvas is
     * presented, so unfolding needs no new host. Null: the host's own default.
     */
    static String gpuMode(Context c) {
        if (!duo(c)) return null;
        int[] canvas = (nativeCanvas(c) ? FOLD8 : STOCK)[0];
        return canvas[0] + "x" + canvas[1];
    }

    static List<String> canvasArgs(Context c) {
        List<String> args = new ArrayList<>();
        if (!duo(c) || !nativeCanvas(c)) return args;
        args.add("--canvas");
        args.add("disp0=" + FOLD8[0][0] + "x" + FOLD8[0][1]);
        args.add("--canvas");
        args.add("dispsec=" + FOLD8[1][0] + "x" + FOLD8[1][1]);
        return args;
    }
}

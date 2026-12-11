// SPDX-License-Identifier: GPL-3.0-or-later

package dev.idroid.panel;

import android.content.Context;
import android.hardware.Sensor;
import android.hardware.SensorEvent;
import android.hardware.SensorEventListener;
import android.hardware.SensorManager;
import android.os.SystemClock;

/**
 * This device's hinge, for the Duo running on it: Android's hinge angle sensor
 * (API 30+, degrees, 0 closed and 180 flat) goes over the panel link as it
 * moves, with the velocity between readings, so the guest gets the continuous
 * angle its own unfolding animation is driven by rather than just the ends.
 * Nothing on a phone with no hinge, or for a guest with one panel.
 *
 * Android still decides which physical screen is lit, and hands over at its own
 * threshold, so the part of the animation before that handover is on the outer
 * screen and the part after it on the inner one -- the guest sees one continuous
 * angle either way.
 */
final class HingeLink implements SensorEventListener {
    private final PanelLink link;
    private SensorManager sensors;
    private float last = Float.NaN;
    private long lastAt;

    HingeLink(PanelLink link) {
        this.link = link;
    }

    void start(Context c) {
        if (android.os.Build.VERSION.SDK_INT < 30 || !DisplayPolicy.duo(c)) return;
        sensors = (SensorManager) c.getSystemService(Context.SENSOR_SERVICE);
        Sensor hinge = sensors == null ? null : sensors.getDefaultSensor(Sensor.TYPE_HINGE_ANGLE);
        // 8 ms, where the sensor offers it: an animation's worth of angles.
        if (hinge == null || !sensors.registerListener(this, hinge, 8000)) sensors = null;
    }

    void stop() {
        if (sensors != null) sensors.unregisterListener(this);
        sensors = null;
        last = Float.NaN;
    }

    @Override
    public void onSensorChanged(SensorEvent e) {
        float degrees = e.values[0];
        if (Float.isNaN(degrees)) return;
        degrees = Math.max(0, Math.min(180, degrees));
        float velocity = 0;
        long dt = e.timestamp - lastAt;
        if (!Float.isNaN(last) && dt >= 1_000_000 && dt <= 500_000_000)
            velocity = (degrees - last) * 1e9f / dt;
        last = degrees;
        lastAt = e.timestamp;
        // Sensor time is elapsed realtime; the link is CLOCK_MONOTONIC (as MotionSensors).
        link.hinge(degrees, velocity,
                e.timestamp - (SystemClock.elapsedRealtimeNanos() - System.nanoTime()));
    }

    @Override
    public void onAccuracyChanged(Sensor sensor, int accuracy) { }
}

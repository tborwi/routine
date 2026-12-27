package io.github.tborwi.routine.wear;

import android.content.Context;
import android.media.AudioAttributes;
import android.os.Build;
import android.os.VibrationAttributes;
import android.os.VibrationEffect;
import android.os.Vibrator;
import android.os.VibratorManager;

/** Plays the buzz with exactly the strength and length set in Routine. */
final class Buzz {
    private Buzz() {}

    /**
     * Motor strength for an intensity of 1..100. Very low amplitudes can't be
     * felt on most watch motors, so the scale starts at 15 % of full power.
     */
    static int amplitude(int intensity) {
        if (intensity <= 0) return 0;
        int a = Math.round(255f * (0.15f + 0.85f * Math.min(100, intensity) / 100f));
        return Math.max(1, Math.min(255, a));
    }

    static void play(Context c, int intensity, int durationMs, int[] pattern) {
        if (intensity <= 0 || durationMs <= 0) return;
        Vibrator v = vibrator(c);
        if (v == null || !v.hasVibrator()) return;
        VibrationEffect effect;
        if (v.hasAmplitudeControl()) {
            effect = VibrationEffect.createOneShot(durationMs, amplitude(intensity));
        } else if (pattern != null && pattern.length > 1) {
            // On/off motor: pulse it (the server worked out the pattern) to feel weaker.
            long[] timings = new long[pattern.length + 1];
            for (int i = 0; i < pattern.length; i++) timings[i + 1] = pattern[i];
            effect = VibrationEffect.createWaveform(timings, -1);
        } else {
            effect = VibrationEffect.createOneShot(durationMs, VibrationEffect.DEFAULT_AMPLITUDE);
        }
        if (Build.VERSION.SDK_INT >= 33) {
            v.vibrate(effect, VibrationAttributes.createForUsage(VibrationAttributes.USAGE_ALARM));
        } else {
            v.vibrate(effect, new AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_ALARM)
                    .setContentType(AudioAttributes.CONTENT_TYPE_SONIFICATION).build());
        }
    }

    private static Vibrator vibrator(Context c) {
        if (Build.VERSION.SDK_INT >= 31) {
            VibratorManager m = c.getSystemService(VibratorManager.class);
            return m == null ? null : m.getDefaultVibrator();
        }
        return c.getSystemService(Vibrator.class);
    }
}

package io.github.tborwi.routine.wear;

import android.app.AlarmManager;
import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.Context;
import android.content.Intent;
import android.os.Build;
import android.util.Log;

import java.util.HashSet;
import java.util.List;
import java.util.Set;

/**
 * One alarm at a time: the next occurrence. When it goes off the watch buzzes,
 * shows the item and sets the alarm for the one after.
 */
final class Alarms {
    static final String TAG = "Routine";
    /** Buzzing items. It "vibrates" 1 ms so Wear OS treats it as alerting and shows it. */
    static final String CHANNEL = "reminders";
    /** For a buzz strength of 0: shows, never buzzes. */
    static final String QUIET = "quiet";
    /** Like the server: an alarm that comes up to 2 minutes late still buzzes, later ones don't. */
    static final long GRACE_MS = 2 * 60 * 1000;
    private static final long LOOKAHEAD_MS = 8L * 24 * 60 * 60 * 1000;

    private Alarms() {}

    static Schedule load(Prefs p) {
        if (!p.paired() || p.schedule().isEmpty()) return null;
        try {
            return Schedule.parse(p.schedule());
        } catch (Exception e) {
            Log.w(TAG, "stored schedule unreadable", e);
            return null;
        }
    }

    /** Set (or clear) the alarm for the next occurrence that hasn't buzzed yet. */
    static void reschedule(Context c) {
        Prefs p = new Prefs(c);
        AlarmManager am = c.getSystemService(AlarmManager.class);
        PendingIntent fire = fireIntent(c);
        Schedule s = load(p);
        Schedule.Occurrence next = null;
        if (s != null) {
            long now = System.currentTimeMillis();
            Set<String> fired = p.fired();
            for (Schedule.Occurrence o : s.upcoming(now - GRACE_MS, now + LOOKAHEAD_MS)) {
                if (!fired.contains(o.key)) {
                    next = o;
                    break;
                }
            }
        }
        if (next == null) {
            am.cancel(fire);
            return;
        }
        long at = Math.max(next.at, System.currentTimeMillis() + 1000);
        if (canExact(am)) {
            PendingIntent show = PendingIntent.getActivity(c, 0, new Intent(c, MainActivity.class),
                    PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
            // An alarm clock alarm: on the minute, also when the watch is idle.
            am.setAlarmClock(new AlarmManager.AlarmClockInfo(at, show), fire);
        } else {
            am.setAndAllowWhileIdle(AlarmManager.RTC_WAKEUP, at, fire);
        }
        Log.i(TAG, "next buzz " + next.key + " in " + (at - System.currentTimeMillis()) / 1000 + " s");
    }

    static boolean canExact(AlarmManager am) {
        return Build.VERSION.SDK_INT < 31 || am.canScheduleExactAlarms();
    }

    private static PendingIntent fireIntent(Context c) {
        return PendingIntent.getBroadcast(c, 1, new Intent(c, AlarmReceiver.class),
                PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
    }

    /**
     * The alarm went off: buzz for everything that is due now, show it, then set the
     * next alarm. Calls done when finished (the buzz may start a moment later).
     */
    static void fire(Context c, Runnable done) {
        Prefs p = new Prefs(c);
        Schedule s = load(p);
        boolean buzz = false;
        if (s != null) {
            long now = System.currentTimeMillis();
            Set<String> fired = p.fired();
            for (Schedule.Occurrence o : s.upcoming(now - LOOKAHEAD_MS / 8, now + 30 * 1000)) {
                if (fired.contains(o.key)) continue;
                fired.add(o.key);
                if (o.at < now - GRACE_MS) continue; // missed (watch was off): don't buzz for the past
                if (!buzz && Build.VERSION.SDK_INT >= 33) {
                    // Android 13+: an alarm buzz outranks the notification's 1 ms tick, so start
                    // ours first and the system drops its own.
                    Buzz.play(c, s.intensity, s.durationMs, s.pattern);
                }
                show(c, s, o);
                buzz = true;
            }
            p.setFired(prune(fired, now));
        }
        reschedule(c);
        if (buzz && Build.VERSION.SDK_INT < 33) {
            // Older Wear OS: the newest buzz wins, so ours goes after the notification's tick.
            Schedule fs = s;
            new android.os.Handler(android.os.Looper.getMainLooper()).postDelayed(() -> {
                Buzz.play(c, fs.intensity, fs.durationMs, fs.pattern);
                done.run();
            }, 400);
            return;
        }
        done.run();
    }

    /** Keep the keys of the last few days only (keys are "block:yyyy-mm-dd:minute"). */
    static Set<String> prune(Set<String> keys, long now) {
        java.time.LocalDate oldest = java.time.Instant.ofEpochMilli(now).atZone(java.time.ZoneOffset.UTC)
                .toLocalDate().minusDays(3);
        Set<String> out = new HashSet<>();
        for (String k : keys) {
            String[] parts = k.split(":");
            try {
                if (parts.length == 3 && !java.time.LocalDate.parse(parts[1]).isBefore(oldest)) out.add(k);
            } catch (Exception ignored) {
                // not ours
            }
        }
        return out;
    }

    static void createChannel(Context c) {
        NotificationManager nm = c.getSystemService(NotificationManager.class);
        nm.deleteNotificationChannel("routine"); // 0.1.0 test builds
        NotificationChannel ch = new NotificationChannel(CHANNEL, c.getString(R.string.channel_name),
                NotificationManager.IMPORTANCE_HIGH);
        ch.setDescription(c.getString(R.string.channel_desc));
        // Routine plays the real buzz itself, with your strength and length.
        ch.enableVibration(true);
        ch.setVibrationPattern(new long[] {0, 1});
        ch.setSound(null, null);
        ch.setShowBadge(false);
        NotificationChannel quiet = new NotificationChannel(QUIET, c.getString(R.string.channel_quiet),
                NotificationManager.IMPORTANCE_DEFAULT);
        quiet.enableVibration(false);
        quiet.setSound(null, null);
        quiet.setShowBadge(false);
        nm.createNotificationChannel(ch);
        nm.createNotificationChannel(quiet);
    }

    private static void show(Context c, Schedule s, Schedule.Occurrence o) {
        createChannel(c);
        Schedule.Block b = o.block;
        long end = o.at + Math.max(b.durationMin, 10) * 60_000L;
        PendingIntent open = PendingIntent.getActivity(c, 0, new Intent(c, MainActivity.class),
                PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
        int id = o.key.hashCode();
        NotificationManager nm = c.getSystemService(NotificationManager.class);
        boolean silent = s.intensity <= 0;
        Notification.Builder nb = new Notification.Builder(c, silent ? QUIET : CHANNEL)
                .setSmallIcon(R.drawable.ic_stat)
                .setColor(0xFF818CF8)
                .setContentTitle(s.title(b))
                .setContentText(s.when(b))
                .setCategory(Notification.CATEGORY_REMINDER)
                .setWhen(o.at)
                .setShowWhen(true)
                .setAutoCancel(true)
                .setOnlyAlertOnce(true)
                .setLocalOnly(true)
                .setTimeoutAfter(Math.max(60_000L, end - System.currentTimeMillis()))
                .setContentIntent(open);
        try {
            nm.notify(id, nb.build());
        } catch (SecurityException e) {
            Log.w(TAG, "notifications are off for Routine; buzzing anyway");
        }
    }

    /** Upcoming occurrences for the screen. */
    static List<Schedule.Occurrence> next(Schedule s, int max) {
        long now = System.currentTimeMillis();
        List<Schedule.Occurrence> all = s.upcoming(now - 60_000, now + 24L * 60 * 60 * 1000);
        return all.size() > max ? all.subList(0, max) : all;
    }
}

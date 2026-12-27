package io.github.tborwi.routine.wear;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;

import java.util.Arrays;
import java.util.HashSet;
import java.util.Set;

/** After a restart, an update or a clock change: set the next alarm again and keep syncing. */
public final class SystemReceiver extends BroadcastReceiver {
    private static final Set<String> ACTIONS = new HashSet<>(Arrays.asList(
            Intent.ACTION_BOOT_COMPLETED, Intent.ACTION_MY_PACKAGE_REPLACED, Intent.ACTION_TIME_CHANGED,
            Intent.ACTION_TIMEZONE_CHANGED, "android.app.action.SCHEDULE_EXACT_ALARM_PERMISSION_STATE_CHANGED"));

    @Override
    public void onReceive(Context c, Intent intent) {
        if (intent == null || !ACTIONS.contains(intent.getAction())) return;
        Alarms.reschedule(c);
        if (new Prefs(c).paired()) SyncJob.schedule(c);
    }
}

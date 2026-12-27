package io.github.tborwi.routine.wear;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;

/** The alarm for the next occurrence went off. */
public final class AlarmReceiver extends BroadcastReceiver {
    @Override
    public void onReceive(Context c, Intent intent) {
        Context app = c.getApplicationContext();
        PendingResult result = goAsync();
        Alarms.fire(app, result::finish);
        if (new Prefs(app).paired()) SyncJob.soon(app);
    }
}

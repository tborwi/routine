package io.github.tborwi.routine.wear;

import android.app.job.JobInfo;
import android.app.job.JobParameters;
import android.app.job.JobScheduler;
import android.app.job.JobService;
import android.content.ComponentName;
import android.content.Context;
import android.util.Log;

/**
 * Fetches the routine every 15 minutes (the shortest period Android allows) and
 * once after every buzz, whenever the watch has a connection.
 */
public final class SyncJob extends JobService {
    private static final int PERIODIC = 1;
    private static final int ONCE = 2;

    static void schedule(Context c) {
        JobScheduler js = c.getSystemService(JobScheduler.class);
        if (js.getPendingJob(PERIODIC) != null) return;
        js.schedule(new JobInfo.Builder(PERIODIC, new ComponentName(c, SyncJob.class))
                .setPeriodic(15 * 60 * 1000L)
                .setRequiredNetworkType(JobInfo.NETWORK_TYPE_ANY)
                .setPersisted(true)
                .build());
    }

    /** Syncs once, shortly, so the next buzz uses the latest routine. */
    static void soon(Context c) {
        c.getSystemService(JobScheduler.class).schedule(new JobInfo.Builder(ONCE, new ComponentName(c, SyncJob.class))
                .setMinimumLatency(5_000) // let the buzz and notification go first
                .setRequiredNetworkType(JobInfo.NETWORK_TYPE_ANY)
                .build());
    }

    static void cancel(Context c) {
        JobScheduler js = c.getSystemService(JobScheduler.class);
        js.cancel(PERIODIC);
        js.cancel(ONCE);
    }

    /** One sync, on the calling (background) thread. Returns an error to show, or null. */
    static String run(Context c) {
        Prefs p = new Prefs(c);
        if (!p.paired()) return null;
        String error = null;
        try {
            String json = Api.schedule(p.server(), p.token());
            Schedule.parse(json); // only keep what we can read
            p.synced(json, System.currentTimeMillis());
        } catch (Api.Error e) {
            if (e.status == 401) {
                // removed on the phone: forget the pairing
                p.unpair();
                cancel(c);
                error = "This watch was removed in Routine. Pair it again.";
            } else {
                error = e.getMessage();
            }
            p.syncFailed(error);
        } catch (Exception e) {
            error = "The server sent something unexpected";
            p.syncFailed(error);
        }
        Alarms.reschedule(c);
        Log.i(Alarms.TAG, "sync " + (error == null ? "ok" : "failed: " + error));
        return error;
    }

    @Override
    public boolean onStartJob(JobParameters params) {
        new Thread(() -> {
            run(getApplicationContext());
            jobFinished(params, false);
        }, "routine-sync").start();
        return true;
    }

    @Override
    public boolean onStopJob(JobParameters params) {
        return true; // try again later
    }
}

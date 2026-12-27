package io.github.tborwi.routine.wear;

import android.content.Context;
import android.content.SharedPreferences;

import java.util.HashSet;
import java.util.Set;

/** Everything the watch keeps: server, token, the last schedule, what already buzzed. */
final class Prefs {
    private final SharedPreferences p;

    Prefs(Context c) {
        p = c.getApplicationContext().getSharedPreferences("routine", Context.MODE_PRIVATE);
    }

    String server() { return p.getString("server", ""); }
    String token() { return p.getString("token", ""); }
    boolean paired() { return !token().isEmpty() && !server().isEmpty(); }
    String schedule() { return p.getString("schedule", ""); }
    long lastSync() { return p.getLong("last_sync", 0); }
    String lastError() { return p.getString("last_error", ""); }
    String pairCode() { return p.getString("pair_code", ""); }
    String pairPoll() { return p.getString("pair_poll", ""); }
    long pairExpires() { return p.getLong("pair_expires", 0); }
    int pairInterval() { return p.getInt("pair_interval", 3); }

    void setServer(String s) { p.edit().putString("server", s).apply(); }

    void startPairing(String server, String code, String poll, long expires, int interval) {
        p.edit().remove("last_error").putString("server", server).putString("pair_code", code).putString("pair_poll", poll)
                .putLong("pair_expires", expires).putInt("pair_interval", Math.max(2, interval)).apply();
    }

    void stopPairing() {
        p.edit().remove("pair_code").remove("pair_poll").remove("pair_expires").remove("pair_interval").apply();
    }

    void paired(String token) {
        p.edit().putString("token", token).remove("pair_code").remove("pair_poll").remove("pair_expires")
                .remove("schedule").remove("fired").remove("last_error").apply();
    }

    /** Forget the pairing (the server address stays, for pairing again). */
    void unpair() {
        p.edit().remove("token").remove("schedule").remove("fired").remove("last_sync").remove("last_error").apply();
    }

    void synced(String json, long now) {
        p.edit().putString("schedule", json).putLong("last_sync", now).remove("last_error").apply();
    }

    void syncFailed(String error) { p.edit().putString("last_error", error).apply(); }

    /** Keys of occurrences that already buzzed ("block:date:minute"), so none buzzes twice. */
    Set<String> fired() { return new HashSet<>(p.getStringSet("fired", new HashSet<>())); }

    void setFired(Set<String> keys) { p.edit().putStringSet("fired", keys).apply(); }
}

package io.github.tborwi.routine.wear;

import android.Manifest;
import android.app.Activity;
import android.content.pm.PackageManager;
import android.content.res.ColorStateList;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.RippleDrawable;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.text.InputType;
import android.util.TypedValue;
import android.view.Gravity;
import android.view.View;
import android.view.inputmethod.EditorInfo;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

import org.json.JSONObject;

import java.net.URI;
import java.time.Instant;
import java.time.LocalDate;
import java.time.ZonedDateTime;
import java.time.format.TextStyle;
import java.util.List;
import java.util.Locale;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

/** The one screen: connect to a server, pair with a code, then see what's next. */
public final class MainActivity extends Activity {
    private static final int ACCENT = 0xFF818CF8, TEXT = 0xFFFAFAF9, MUTED = 0xFFA8A29E, DANGER = 0xFFF87171,
            MOMENT = 0xFFFB923C, SURFACE = 0xFF292524;

    private final ExecutorService bg = Executors.newSingleThreadExecutor();
    private final Handler ui = new Handler(Looper.getMainLooper());
    private final Runnable pollTask = this::poll;
    private Prefs prefs;
    private ScrollView scroll;
    private LinearLayout col;
    private boolean visible;
    private boolean busy;
    private String setupError = "";
    private int screen = -1; // last rendered: 0 setup, 1 pairing, 2 paired

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        prefs = new Prefs(this);
        Alarms.createChannel(this);
        scroll = new ScrollView(this);
        scroll.setFillViewport(true);
        scroll.setBackgroundColor(0xFF000000); // true black: the screen is OLED
        scroll.setVerticalScrollBarEnabled(true);
        col = new LinearLayout(this);
        col.setOrientation(LinearLayout.VERTICAL);
        col.setGravity(Gravity.CENTER_HORIZONTAL);
        boolean round = getResources().getConfiguration().isScreenRound();
        int w = getResources().getDisplayMetrics().widthPixels;
        int side = round ? (int) (w * 0.13) : dp(12);
        col.setPadding(side, round ? (int) (w * 0.12) : dp(12), side, round ? (int) (w * 0.22) : dp(20));
        scroll.addView(col, new ScrollView.LayoutParams(-1, -2));
        setContentView(scroll);
        if (Build.VERSION.SDK_INT >= 33
                && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
            requestPermissions(new String[] {Manifest.permission.POST_NOTIFICATIONS}, 1);
        }
    }

    @Override
    protected void onResume() {
        super.onResume();
        visible = true;
        render();
        if (prefs.paired()) {
            SyncJob.schedule(this);
            sync();
        } else if (pairing()) {
            ui.postDelayed(pollTask, 500);
        }
        scroll.requestFocus(); // the crown scrolls
    }

    @Override
    protected void onPause() {
        super.onPause();
        visible = false;
        ui.removeCallbacks(pollTask);
    }

    @Override
    protected void onDestroy() {
        super.onDestroy();
        bg.shutdownNow();
    }

    @Override
    public void onRequestPermissionsResult(int code, String[] perms, int[] results) {
        render();
    }

    private boolean pairing() {
        return !prefs.pairCode().isEmpty() && prefs.pairExpires() > System.currentTimeMillis();
    }

    private void render() {
        if (isDestroyed()) return;
        col.removeAllViews();
        int now = prefs.paired() ? 2 : pairing() ? 1 : 0;
        if (now == 2) renderPaired();
        else if (now == 1) renderPairing();
        else renderSetup();
        if (now != screen) scroll.scrollTo(0, 0); // a new screen starts at its top
        screen = now;
    }

    // ---------------------------------------------------------------- not paired yet

    private void renderSetup() {
        col.addView(title());
        col.addView(text("Your Routine server", 14, MUTED, false, 6));
        EditText server = new EditText(this);
        server.setSingleLine(true);
        server.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        server.setImeOptions(EditorInfo.IME_ACTION_GO);
        server.setHint("routine.example.com");
        server.setHintTextColor(0xFF57534E);
        server.setTextColor(TEXT);
        server.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13);
        server.setGravity(Gravity.CENTER);
        server.setText(prefs.server().startsWith("http://") ? prefs.server() : shortServer(prefs.server()));
        server.setOnEditorActionListener((v, action, ev) -> {
            if (action == EditorInfo.IME_ACTION_GO || action == EditorInfo.IME_ACTION_DONE) {
                connect(server.getText().toString());
                return true;
            }
            return false;
        });
        col.addView(server, lp(-1, -2, 4));
        col.addView(button(busy ? "Connecting…" : "Connect", true, v -> connect(server.getText().toString())));
        String err = !setupError.isEmpty() ? setupError : prefs.lastError(); // e.g. removed on the phone
        if (!err.isEmpty()) col.addView(text(err, 13, DANGER, false, 8));
        col.addView(text("Then type the code it shows into Routine on your phone.", 12, MUTED, false, 10));
    }

    private void connect(String typed) {
        if (busy) return;
        String server = Api.normalizeServer(typed);
        if (server == null) {
            setupError = "Type the address of your Routine server";
            render();
            return;
        }
        busy = true;
        setupError = "";
        render();
        bg.execute(() -> {
            String err = null;
            try {
                JSONObject r = Api.startPairing(server, Build.MODEL);
                long expires = System.currentTimeMillis() + r.optLong("expires_in", 600) * 1000;
                prefs.startPairing(server, r.getString("code"), r.getString("poll"), expires, r.optInt("interval", 3));
            } catch (Api.Error e) {
                err = e.status == 404 ? "No Routine server at that address" : e.getMessage();
            } catch (Exception e) {
                err = "No Routine server at that address";
            }
            String error = err;
            ui.post(() -> {
                busy = false;
                setupError = error == null ? "" : error;
                render();
                if (error == null) ui.postDelayed(pollTask, prefs.pairInterval() * 1000L);
            });
        });
    }

    private void renderPairing() {
        col.addView(title());
        col.addView(text("On your phone, open Routine › Settings › Routine watch app and type", 13, MUTED, false, 6));
        TextView code = text(prefs.pairCode(), 30, TEXT, true, 8);
        code.setTypeface(Typeface.MONOSPACE, Typeface.BOLD);
        code.setLetterSpacing(0.08f);
        col.addView(code);
        col.addView(text("Waiting for your phone…", 12, ACCENT, false, 6));
        if (prefs.server().startsWith("http://")) col.addView(text("Not encrypted: this server uses http", 12, MOMENT, false, 6));
        col.addView(button("Cancel", false, v -> {
            prefs.stopPairing();
            ui.removeCallbacks(pollTask);
            render();
        }));
    }

    private void poll() {
        if (!visible || !pairing()) {
            if (visible && !prefs.paired() && !prefs.pairCode().isEmpty()) {
                prefs.stopPairing();
                setupError = "The code expired. Connect again for a new one.";
                render();
            }
            return;
        }
        String server = prefs.server(), poll = prefs.pairPoll();
        bg.execute(() -> {
            long next = prefs.pairInterval() * 1000L;
            try {
                JSONObject r = Api.poll(server, poll);
                if ("approved".equals(r.optString("status"))) {
                    prefs.paired(r.getString("token"));
                    SyncJob.schedule(getApplicationContext());
                    SyncJob.run(getApplicationContext());
                    ui.post(this::render);
                    return;
                }
            } catch (Api.Error e) {
                if (e.status == 410) {
                    prefs.stopPairing();
                    ui.post(() -> {
                        setupError = "The code expired. Connect again for a new one.";
                        render();
                    });
                    return;
                }
                next = 5000; // offline for a moment: keep trying
            } catch (Exception e) {
                next = 5000;
            }
            long delay = next;
            ui.post(() -> {
                if (visible) ui.postDelayed(pollTask, delay);
            });
        });
    }

    // ---------------------------------------------------------------- paired

    private void renderPaired() {
        Schedule s = Alarms.load(prefs);
        col.addView(title());
        col.addView(text(shortServer(prefs.server()), 11, MUTED, false, 0));
        if (Build.VERSION.SDK_INT >= 33
                && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
            col.addView(text("Notifications are off for Routine: it buzzes but can't show what's due. Turn them on in Settings › Apps.", 12, MOMENT, false, 8));
        }
        if (s == null) {
            col.addView(text(prefs.lastError().isEmpty() ? "Getting your routine…" : prefs.lastError(), 14,
                    prefs.lastError().isEmpty() ? MUTED : DANGER, false, 14));
        } else {
            List<Schedule.Occurrence> next = Alarms.next(s, 6);
            if (next.isEmpty()) {
                col.addView(text("Nothing coming up. Add things in Routine on your phone.", 14, MUTED, false, 14));
            } else {
                col.addView(text("NEXT", 11, MUTED, true, 12));
                LocalDate today = Instant.now().atZone(s.zone).toLocalDate();
                for (Schedule.Occurrence o : next) col.addView(row(s, o, today));
            }
        }
        col.addView(button("Test buzz", true, v -> {
            if (s != null) Buzz.play(this, s.intensity, s.durationMs, s.pattern);
            else Buzz.play(this, 70, 600, new int[0]);
        }));
        col.addView(button(busy ? "Syncing…" : "Sync now", false, v -> sync()));
        String err = prefs.lastError();
        String status = !err.isEmpty() ? err : prefs.lastSync() == 0 ? "" : "Synced " + ago(prefs.lastSync());
        if (!status.isEmpty()) col.addView(text(status, 11, err.isEmpty() ? MUTED : DANGER, false, 6));
        if (prefs.server().startsWith("http://")) col.addView(text("Not encrypted: this server uses http", 11, MOMENT, false, 4));
        TextView unpair = button("Unpair", false, null);
        unpair.setTextColor(DANGER);
        unpair.setOnClickListener(v -> {
            if (!"Tap again to unpair".contentEquals(unpair.getText())) {
                unpair.setText("Tap again to unpair");
                ui.postDelayed(() -> unpair.setText("Unpair"), 3000);
                return;
            }
            unpair();
        });
        col.addView(unpair);
    }

    private View row(Schedule s, Schedule.Occurrence o, LocalDate today) {
        LinearLayout r = new LinearLayout(this);
        r.setOrientation(LinearLayout.VERTICAL);
        r.setGravity(Gravity.CENTER_HORIZONTAL);
        ZonedDateTime at = Instant.ofEpochMilli(o.at).atZone(s.zone);
        String day = at.toLocalDate().equals(today) ? ""
                : at.getDayOfWeek().getDisplayName(TextStyle.SHORT, Locale.getDefault()) + " ";
        int color = "moment".equals(o.block.kind) ? MOMENT : ACCENT;
        r.addView(text(day + s.clock(at.getHour() * 60 + at.getMinute()), 12, color, true, 0));
        TextView name = text(s.title(o.block), 15, TEXT, false, 0);
        name.setMaxLines(2);
        name.setEllipsize(android.text.TextUtils.TruncateAt.END);
        r.addView(name);
        r.setPadding(0, dp(4), 0, dp(4));
        r.setLayoutParams(lp(-1, -2, 4));
        return r;
    }

    private void sync() {
        if (busy) return;
        busy = true;
        render();
        bg.execute(() -> {
            SyncJob.run(getApplicationContext());
            ui.post(() -> {
                busy = false;
                render();
            });
        });
    }

    private void unpair() {
        String server = prefs.server(), token = prefs.token();
        prefs.unpair();
        SyncJob.cancel(this);
        Alarms.reschedule(this); // clears the alarm
        render();
        bg.execute(() -> {
            try {
                Api.unpair(server, token);
            } catch (Api.Error ignored) {
                // offline: the phone can remove it too
            }
        });
    }

    // ---------------------------------------------------------------- little view helpers

    private TextView title() {
        return text("Routine", 18, TEXT, true, 0);
    }

    private TextView text(String s, int sp, int color, boolean bold, int topDp) {
        TextView t = new TextView(this);
        t.setText(s);
        t.setTextSize(TypedValue.COMPLEX_UNIT_SP, sp);
        t.setTextColor(color);
        t.setGravity(Gravity.CENTER);
        if (bold) t.setTypeface(Typeface.DEFAULT_BOLD);
        t.setLayoutParams(lp(-1, -2, topDp));
        return t;
    }

    private TextView button(String label, boolean primary, View.OnClickListener click) {
        TextView b = text(label, 15, primary ? 0xFF1C1917 : TEXT, true, 8);
        GradientDrawable shape = new GradientDrawable();
        shape.setCornerRadius(dp(24));
        shape.setColor(primary ? ACCENT : SURFACE);
        b.setBackground(new RippleDrawable(ColorStateList.valueOf(0x40FFFFFF), shape, null));
        b.setMinHeight(dp(44));
        b.setPadding(dp(12), dp(10), dp(12), dp(10));
        b.setClickable(true);
        b.setFocusable(true);
        if (click != null) b.setOnClickListener(click);
        return b;
    }

    private LinearLayout.LayoutParams lp(int w, int h, int topDp) {
        LinearLayout.LayoutParams p = new LinearLayout.LayoutParams(w, h);
        p.topMargin = dp(topDp);
        return p;
    }

    private int dp(int v) {
        return Math.round(v * getResources().getDisplayMetrics().density);
    }

    private static String shortServer(String server) {
        if (server == null || server.isEmpty()) return "";
        try {
            URI u = new URI(server);
            if (u.getHost() == null) return server;
            return u.getHost() + (u.getPort() > 0 ? ":" + u.getPort() : "");
        } catch (Exception e) {
            return server;
        }
    }

    private static String ago(long ms) {
        long s = Math.max(0, (System.currentTimeMillis() - ms) / 1000);
        if (s < 90) return "just now";
        if (s < 3600) return (s / 60) + " min ago";
        if (s < 48 * 3600) return (s / 3600) + " h ago";
        return (s / 86400) + " days ago";
    }
}

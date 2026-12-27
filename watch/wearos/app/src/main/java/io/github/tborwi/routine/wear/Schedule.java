package io.github.tborwi.routine.wear;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.time.Instant;
import java.time.LocalDate;
import java.time.LocalTime;
import java.time.ZoneId;
import java.time.ZonedDateTime;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.Locale;

/**
 * The routine as the server sent it (GET /api/watch/schedule). The watch works
 * out each occurrence itself from the weekly blocks, so it keeps buzzing on time
 * when it has no connection for days.
 */
final class Schedule {
    static final class Block {
        long id;
        String kind; // big, small, moment
        String title; // already the kind's name when names are hidden
        int startMin;
        int durationMin;
        int days; // bit 0 = Sunday ... bit 6 = Saturday
        boolean notify;
    }

    static final class Occurrence {
        final Block block;
        final long at; // epoch ms
        final String key; // block:date:minute, the same occurrence always has the same key

        Occurrence(Block block, long at, String key) {
            this.block = block;
            this.at = at;
            this.key = key;
        }
    }

    String name = "";
    ZoneId zone = ZoneId.of("UTC");
    boolean twelveHour;
    int intensity = 70; // 0..100
    int durationMs = 600;
    boolean showName = true;
    int[] pattern = new int[0]; // on/off ms, for motors without strength control
    final List<Block> blocks = new ArrayList<>();

    static Schedule parse(String json) throws JSONException {
        JSONObject o = new JSONObject(json);
        Schedule s = new Schedule();
        s.name = o.optString("name", "");
        try {
            s.zone = ZoneId.of(o.optString("timezone", "UTC"));
        } catch (Exception e) {
            s.zone = ZoneId.of("UTC");
        }
        s.twelveHour = "12".equals(o.optString("clock", "24"));
        JSONObject set = o.optJSONObject("settings");
        if (set != null) {
            s.intensity = clamp(set.optInt("intensity", 70), 0, 100);
            s.durationMs = clamp(set.optInt("duration_ms", 600), 0, 10000);
            s.showName = set.optBoolean("show_name", true);
        }
        JSONArray p = o.optJSONArray("pattern");
        if (p != null) {
            s.pattern = new int[p.length()];
            for (int i = 0; i < p.length(); i++) s.pattern[i] = Math.max(0, p.optInt(i));
        }
        JSONArray bs = o.optJSONArray("blocks");
        if (bs != null) {
            for (int i = 0; i < bs.length(); i++) {
                JSONObject b = bs.getJSONObject(i);
                Block x = new Block();
                x.id = b.optLong("id");
                x.kind = b.optString("kind", "big");
                x.title = b.optString("title", "");
                x.startMin = clamp(b.optInt("start_min"), 0, 1439);
                x.durationMin = clamp(b.optInt("duration_min"), 0, 1440);
                x.days = b.optInt("days", 127) & 127;
                x.notify = b.optBoolean("notify", true);
                s.blocks.add(x);
            }
        }
        return s;
    }

    /** Occurrences of buzzing blocks with from <= at < to, earliest first. */
    List<Occurrence> upcoming(long from, long to) {
        List<Occurrence> out = new ArrayList<>();
        LocalDate first = Instant.ofEpochMilli(from).atZone(zone).toLocalDate().minusDays(1);
        LocalDate last = Instant.ofEpochMilli(to).atZone(zone).toLocalDate();
        for (LocalDate d = first; !d.isAfter(last); d = d.plusDays(1)) {
            int bit = 1 << (d.getDayOfWeek().getValue() % 7); // Monday=1 .. Sunday=7 -> Sunday=0
            for (Block b : blocks) {
                if (!b.notify || (b.days & bit) == 0) continue;
                long at = ZonedDateTime.of(d, LocalTime.of(b.startMin / 60, b.startMin % 60), zone)
                        .toInstant().toEpochMilli();
                if (at >= from && at < to) out.add(new Occurrence(b, at, b.id + ":" + d + ":" + b.startMin));
            }
        }
        Collections.sort(out, (a, b) -> Long.compare(a.at, b.at));
        return out;
    }

    String kindName(String kind) {
        switch (kind) {
            case "small": return "Task";
            case "moment": return "Moment";
            default: return "Appointment";
        }
    }

    String title(Block b) {
        return !showName || b.title.isEmpty() ? kindName(b.kind) : b.title;
    }

    /** "10:30–11:30", "10:30 · 15 min" or "10:30", the same words the phone uses. */
    String when(Block b) {
        switch (b.kind) {
            case "big":
                return range(b.startMin, b.startMin + b.durationMin);
            case "small":
                return b.durationMin > 0 ? clock(b.startMin) + " · " + duration(b.durationMin) : clock(b.startMin);
            default:
                return clock(b.startMin);
        }
    }

    String clock(int min) {
        min = ((min % 1440) + 1440) % 1440;
        int h = min / 60, m = min % 60;
        if (!twelveHour) return String.format(Locale.ROOT, "%02d:%02d", h, m);
        return String.format(Locale.ROOT, "%d:%02d %s", h % 12 == 0 ? 12 : h % 12, m, h < 12 ? "AM" : "PM");
    }

    String range(int from, int to) {
        if (!twelveHour) return clock(from) + "–" + clock(to);
        int fh = (from % 1440) / 60, th = (to % 1440) / 60;
        if ((fh < 12) == (th < 12)) {
            return String.format(Locale.ROOT, "%d:%02d–%s", fh % 12 == 0 ? 12 : fh % 12, from % 60, clock(to));
        }
        return clock(from) + "–" + clock(to);
    }

    static String duration(int min) {
        if (min < 60) return min + " min";
        return min % 60 == 0 ? (min / 60) + " h" : (min / 60) + " h " + (min % 60) + " min";
    }

    private static int clamp(int v, int lo, int hi) {
        return Math.max(lo, Math.min(hi, v));
    }
}

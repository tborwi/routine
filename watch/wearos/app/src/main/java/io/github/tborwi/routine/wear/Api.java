package io.github.tborwi.routine.wear;

import org.json.JSONException;
import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URI;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.util.Locale;

/** The few calls the watch makes to the Routine server (docs/API.md, "Watch API"). */
final class Api {
    static final class Error extends Exception {
        final int status; // 0 = no answer

        Error(int status, String message) {
            super(message);
            this.status = status;
        }
    }

    private Api() {}

    /**
     * Turns what the user typed ("routine.example.com", "http://10.0.0.5:8080/")
     * into a server address, or null when it is not one.
     */
    static String normalizeServer(String typed) {
        String s = typed == null ? "" : typed.trim();
        if (s.isEmpty()) return null;
        if (!s.matches("(?i)^https?://.*")) s = "https://" + s;
        try {
            URI u = new URI(s);
            if (u.getHost() == null || u.getHost().isEmpty()) return null;
            String scheme = u.getScheme().toLowerCase(Locale.ROOT);
            return scheme + "://" + u.getHost().toLowerCase(Locale.ROOT) + (u.getPort() > 0 ? ":" + u.getPort() : "");
        } catch (Exception e) {
            return null;
        }
    }

    static JSONObject startPairing(String server, String name) throws Error {
        try {
            return call("POST", server + "/api/pair/start", null,
                    new JSONObject().put("platform", "wearos").put("name", name));
        } catch (JSONException e) {
            throw new Error(0, e.getMessage());
        }
    }

    static JSONObject poll(String server, String poll) throws Error {
        try {
            return call("POST", server + "/api/pair/poll", null, new JSONObject().put("poll", poll));
        } catch (JSONException e) {
            throw new Error(0, e.getMessage());
        }
    }

    /** The schedule as JSON text, kept as is so it can be stored. */
    static String schedule(String server, String token) throws Error {
        return request("GET", server + "/api/watch/schedule", token, null);
    }

    static void unpair(String server, String token) throws Error {
        request("DELETE", server + "/api/watch/device", token, null);
    }

    private static JSONObject call(String method, String url, String token, JSONObject body) throws Error {
        String text = request(method, url, token, body == null ? null : body.toString());
        try {
            return text.isEmpty() ? new JSONObject() : new JSONObject(text);
        } catch (JSONException e) {
            throw new Error(0, "Not a Routine server");
        }
    }

    private static String request(String method, String url, String token, String body) throws Error {
        HttpURLConnection c = null;
        try {
            c = (HttpURLConnection) new URL(url).openConnection();
            c.setRequestMethod(method);
            c.setConnectTimeout(15000);
            c.setReadTimeout(20000);
            c.setInstanceFollowRedirects(false);
            c.setRequestProperty("Accept", "application/json");
            c.setRequestProperty("User-Agent", "Routine-WearOS/" + BuildConfig.VERSION_NAME);
            if (token != null && !token.isEmpty()) c.setRequestProperty("Authorization", "Bearer " + token);
            if (body != null) {
                byte[] b = body.getBytes(StandardCharsets.UTF_8);
                c.setDoOutput(true);
                c.setRequestProperty("Content-Type", "application/json");
                c.setFixedLengthStreamingMode(b.length);
                try (OutputStream o = c.getOutputStream()) {
                    o.write(b);
                }
            }
            int status = c.getResponseCode();
            InputStream in = status >= 400 ? c.getErrorStream() : c.getInputStream();
            String text = in == null ? "" : read(in);
            if (status >= 300 && status < 400) throw new Error(status, "The server redirects: use its final address");
            if (status >= 400) {
                String msg = "Server error " + status;
                try {
                    msg = new JSONObject(text).optString("error", msg);
                } catch (JSONException ignored) {
                    // not JSON
                }
                throw new Error(status, cap(msg));
            }
            return text;
        } catch (IOException e) {
            throw new Error(0, "Can't reach the server");
        } finally {
            if (c != null) c.disconnect();
        }
    }

    private static String read(InputStream in) throws IOException {
        try (InputStream i = in) {
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            byte[] buf = new byte[8192];
            int n;
            while ((n = i.read(buf)) > 0) {
                out.write(buf, 0, n);
                if (out.size() > 4 << 20) throw new IOException("answer too large");
            }
            return out.toString("UTF-8");
        }
    }

    private static String cap(String s) {
        return s.isEmpty() ? s : Character.toUpperCase(s.charAt(0)) + s.substring(1);
    }
}

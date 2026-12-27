# Routine for Wear OS

A small standalone Wear OS app (Wear OS 3 and newer: Android 11+) that keeps your routine on the watch and buzzes
on time with exactly the intensity and duration you set in Routine. Plain Java, no libraries, about 60 KB.

- Pairs with a code: no typing passwords on the watch.
- Buzzes from an exact alarm on the watch, so it is on time even when the phone is away or the watch is asleep.
- Strength: watches with amplitude control get one pulse at your intensity; others get a pulsing pattern.
- Shows a notification with the block's name and time (or only "Appointment", "Task" or "Moment" when names are hidden).
- Syncs every 15 minutes, after every buzz, and when you open it. Keeps working offline with the last routine it saw.
- Talks only to your Routine server. No analytics, no Google services needed.

## Install

The app is not in the Play Store. Download `routine-wearos.apk` from the
[latest release](https://github.com/tborwi/routine/releases/latest) and sideload it.

**From a computer** (needs [adb](https://developer.android.com/tools/releases/platform-tools)):

1. On the watch: **Settings → System → About → Versions**, tap **Build number** seven times to turn on
   **Developer options**.
2. **Settings → Developer options**: turn on **ADB debugging** and **Wireless debugging**, then tap
   **Pair new device**. The watch shows an address and a pairing code (the watch and computer must be on the same Wi-Fi).
3. On the computer:

   ```sh
   adb pair <address:port shown for pairing>      # type the pairing code
   adb connect <address:port shown on the Wireless debugging screen>
   adb install routine-wearos.apk
   ```

4. Turn **ADB debugging** off again when you're done.

**From an Android phone**: sideloading apps such as *Wear Installer 2* or *Bugjaeger* do the same steps from the phone.

To update, install the new APK the same way: your pairing and routine are kept. The APKs on the releases page
are all signed with the same key; one you built yourself has a different key, so uninstall the old app first.

## Use

1. Open **Routine** on the watch and type your server address, for example `routine.example.com`
   (`https://` is assumed; type `http://...` for a server without HTTPS).
2. The watch shows a code like `K7Q-2MX`. On your phone, open Routine → **Settings** → **Routine watch app**,
   type the code and tap **Pair**.
3. The watch lists what's next. **Test buzz** plays your vibration; **Sync now** fetches changes.

Allow notifications when the watch asks. If buzzes don't come, check that the watch is on your wrist (some
watches mute alerts off-wrist) and that **Alarms** may come through Do Not Disturb.

## Permissions

| Permission | Why |
|---|---|
| Alarms (`USE_EXACT_ALARM`, `SCHEDULE_EXACT_ALARM`) | buzz at the exact minute |
| Notifications | show what started |
| Vibration | the buzz |
| Internet, network state | reach your Routine server |
| Run at startup | set the next alarm again after a restart |

The app keeps the server address, its own token and the latest routine on the watch, and nothing else. Uninstall
it, or press **Unpair**, to remove them.

## Build

Needs Docker (or an Android SDK with build-tools 35 and Java 17).

```sh
./build.sh                # builds routine-wearos.apk in the ghcr.io/cirruslabs/android-sdk:35 image
```

Without a signing key the APK is signed with a debug key. To sign with your own key, create
`keystore.properties` here (it is git-ignored):

```properties
storeFile=/absolute/path/to/your.jks
storePassword=...
keyAlias=...
keyPassword=...
```

or set `ROUTINE_KEYSTORE`, `ROUTINE_KEYSTORE_PASSWORD`, `ROUTINE_KEY_ALIAS` and `ROUTINE_KEY_PASSWORD`.
`ROUTINE_VERSION=1.2.3` sets the version name and code.

## How it works

`MainActivity` is the only screen (connect, pair, what's next). `SyncJob` fetches `GET /api/watch/schedule`
(see [docs/API.md](../../docs/API.md#watch-api)) and keeps the whole routine, so `Schedule` can work out every
coming buzz in the account's time zone without the network. `Alarms` sets one `setAlarmClock` alarm for the next
buzz; `AlarmReceiver` plays it (`Buzz`), posts the notification, marks it done and sets the next one.
`SystemReceiver` sets the alarm again after a restart, an app update or a clock or time zone change.

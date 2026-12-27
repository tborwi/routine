# Watches

Routine reaches a watch in one of two ways:

1. **The Routine watch app** (Wear OS). The watch keeps your routine and buzzes on its own, on time, with
   exactly the intensity and duration from Settings. It works without the phone nearby.
2. **Phone notifications.** Routine notifies your phone, and the watch shows the phone's notifications, as nearly
   every smartwatch and fitness band does. The watch buzzes the way it buzzes for any notification.

| Watch | Best way | Also works |
|---|---|---|
| Google Pixel Watch, Samsung Galaxy Watch 4 and newer, and other **Wear OS** 3+ watches (TicWatch, OnePlus, Fossil, Xiaomi Watch 2, Montblanc, ...) | Routine watch app | Phone notifications |
| **Apple Watch** | Phone notifications from Routine on the iPhone Home Screen | ntfy or Pushover on the iPhone |
| **Samsung** Galaxy Watch, Watch 3, Active (Tizen) | Phone notifications | |
| **Garmin** | Phone notifications (Smart Notifications) | |
| **Fitbit** | Phone notifications | |
| **Amazfit / Zepp** | Phone notifications | |
| **Huawei / Honor** | Phone notifications | |
| **Xiaomi / Redmi** watches and bands | Phone notifications | |
| **Withings**, **Polar**, **Suunto**, **Coros**, **Pebble** and other watches and bands that show phone notifications | Phone notifications | |

## The Routine watch app (Wear OS)

Get `routine-wearos.apk` from the [latest release](https://github.com/tborwi/routine/releases/latest) and install it
on the watch (see [watch/wearos](../watch/wearos/README.md#install)). Then:

1. Open Routine on the watch and type your server address (for example `routine.example.com`).
2. The watch shows a code. On your phone, open Routine, then **Settings → Routine watch app**, type the code and
   tap **Pair**.
3. Done. The watch fetches your routine right away, then every 15 minutes and after each buzz. Open Routine on
   the watch to pick up a change immediately.

Good to know:

- The buzz is played as an alarm, so it also comes through Do Not Disturb when your watch lets alarms through.
  The notification then shows the block's name (or only "Appointment", "Task" or "Moment" when
  **Show activity name** is off).
- Some watches mute alerts while they are off your wrist: wear it to test.
- At 0% intensity the watch shows the reminder without vibrating.
- If you also turned on **This phone** for notifications, the watch may buzz twice (once from the app, once
  from the phone). Turn one of them off.
- To remove a watch, use **Unpair** on the watch, or **Remove** next to it in Settings on the phone.

## Phone notifications

Pick one of these on the phone that is paired with your watch. Then, in the watch's companion app, make sure
notifications from that app are passed to the watch (the tips below show where).

### Routine itself (Web Push, built in)

In Routine on your phone: **Settings → This phone → Turn on**. Routine must be opened through its `https://` address.

- **Android**: works in Chrome, Edge, Firefox and Samsung Internet. Tip: install Routine as an app first (browser
  menu → **Install app** or **Add to Home screen**). It then appears as its own app named Routine in your
  watch's notification settings, instead of as "Chrome".
- **iPhone** (iOS 16.4 or later): Safari → **Share** → **Add to Home Screen**, open Routine from the Home Screen,
  then turn notifications on in its Settings. Apple Watch shows iPhone notifications while the iPhone is locked
  and the watch is on your wrist.

### ntfy, Pushover, Gotify

Add them under **Settings → Other apps**. Each one also gets the intensity as its priority, so a strong buzz
setting asks for an urgent notification and 0% asks for a quiet one.

- [**ntfy**](https://ntfy.sh): free, open source, Android and iPhone. Subscribe to a topic in the ntfy app and give
  Routine the topic URL (for example `https://ntfy.sh/a-long-random-name`). A self-hosted ntfy server works too
  (for iPhone, the server needs `upstream-base-url` set, see the ntfy docs).
- [**Pushover**](https://pushover.net): paid after a trial, Android and iPhone, with its own Apple Watch and Wear OS
  apps.
- [**Gotify**](https://gotify.net): self-hosted, Android.

### Webhook

A webhook sends each reminder as JSON to any URL: Home Assistant (to buzz a watch through its companion app,
flash a light or announce it), Node-RED, or your own code. Format: [API.md](API.md#webhooks).

## Watch-specific tips

- **Apple Watch**: iPhone **Watch** app → **Notifications** → turn on **Mirror iPhone Alerts** for Routine (or ntfy/Pushover).
- **Samsung (Tizen)**: **Galaxy Wearable** app → **Watch settings** → **Notifications** → turn on Routine (or Chrome, ntfy).
- **Garmin**: **Garmin Connect** → device → **Notifications & Alerts** → **Smart Notifications**; on Android, allow the app under **App Notifications**.
- **Fitbit**: **Fitbit** app → device → **Notifications** → **App Notifications** → turn on the app.
- **Amazfit / Zepp**: **Zepp** app → **Profile** → device → **App Alerts** → add the app.
- **Huawei / Honor**: **Huawei Health** (or **Honor Health**) → device → **Notifications** → turn on the app.
- **Xiaomi / Redmi**: **Mi Fitness** → device → **Notifications** → **App notifications** → turn on the app.
- **Wear OS without the Routine app**: phone notifications are mirrored by default; check the **Pixel Watch**,
  **Galaxy Wearable** or **Wear OS** app if they don't show.

Menu names change between app versions; look for "notifications" in your watch's companion app.

## Watch apps for other platforms

The pairing and schedule API in [API.md](API.md#watch-api) is open to any watch app (watchOS, Garmin Connect IQ,
Zepp OS, Fitbit OS, HarmonyOS, Pebble, ...). It hands over the routine, the vibration settings and a ready-made
vibration pattern. Contributions are welcome.

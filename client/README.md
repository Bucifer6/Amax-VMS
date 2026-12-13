# Amax VMS client

The Flutter app for Windows, macOS, Linux, iOS and Android.

What it does so far:

- Logs in to an Amax VMS server with a username and password, and a code from an authenticator app for accounts with two-factor sign-in.
- Trusts the server's own certificate only after you compare its fingerprint with the `TLS certificate` line the server prints at start, then refuses any other certificate for that server.
- Desktop and tablet workspaces share a navigation rail. On phones use the bottom navigation bar.
  - **Live**: in a wide window, a searchable camera list beside a grid of tiles. Cameras are listed by group (such as Head office › Car park); fold a group away, or use **Show all** to fill the view with its cameras. The desktop monitoring desk has a camera explorer, saved wall tabs and an event monitor. Select Recent or Waiting to filter events. Select an event to review footage from ten seconds before the event. During review, select another camera to investigate the same moment, or choose Return to live to restore your wall. Use the 30-second replay button for the selected live feed. Open View options and select Spotlight for a large primary tile and three supporting tiles. Collapse the camera list for a wider video wall. Select a tile to open its recordings from the bar below the wall, or double-click a camera tile for full size. Drag a camera onto a tile, or select a tile and then a camera. Pick 1×1, 2×2, 3×3 or 4×4 tiles, and keep several named views; the app remembers them per server, also through a relay or in a fleet of servers. **Delete view…** asks first, and **Undo** brings the view back. Full screen (F11) shows the open view, follows changes to it, and keeps its map panels and replay button. A tile whose camera has gone says so. On a phone, every camera shows as a card, under its group's name. Tiles show live video over WebRTC (Adaptive Stream: the small stream while a tile is small enough for it to look sharp, the best stream when it is larger; for H.265 cameras, the server's H.264 copy), with the camera's name, state and a tile menu. A tile's buttons show while the pointer is over it, for a few seconds after a touch, or while the keyboard is on one of them, and always while a screen reader runs. Live video stops a couple of seconds after its page is covered or the app goes to the background, and starts again on return.
  - **Focus**: every camera as a cell of a honeycomb, coloured and labelled by what needs attention: alarm, motion, offline or online. In a wide window, pointing at a cell previews its live video beside the honeycomb; selecting it keeps the preview there with its alarms.
  - **Alarms**: tampering and input alarms wait here until an operator or admin acknowledges them; motion and analytics detections (person, vehicle, other objects) show on the cameras and timelines without needing it. The history lists every alarm, filtered by kind, with a button that plays the recording from just before it started.
  - **Maps**: site floor plans with each camera as a marker, coloured by its state, with a cone for its direction. Tap a marker to preview its live video or open its recordings. Admins create maps, upload a PNG or JPEG plan, place cameras, set their direction, and draw lines, areas and labels in a choice of colours. In a fleet of servers, maps, doors, rules and training pictures belong to the home server, so they offer only its cameras.
- Tapping a camera card, or Open in a tile menu or preview, shows the camera full size with its alarms. Operators and admins get pan, tilt and zoom buttons there for cameras that can move: hold a button to keep moving, or tap for a short step, and pick a speed or a preset. Admins can open **Camera settings** there to rename a camera, move it to a group, turn its recording off, choose how long its recordings are kept and whether to keep all of the video or, after a few days, only the minutes around events, or remove it, and add cameras from the Live page.
- Plays recordings: pick a day, then tap the timeline to play from any moment. Zoom it to 24 hours, 6 hours or 1 hour. Recorded time is shaded, with alarms and motion marked in a lane underneath. Operators and admins can **Set start** and **Set end** at the playhead and **Export clip** to an MP4 file; a progress bar shows how much of the clip is saved, and **Cancel** stops the export and deletes the part already saved. The app shows the finished file's SHA-256, which the server also keeps in its audit log. On phones the clip is saved in the app's documents folder. Operators can **Add bookmark** at the playhead (or **Bookmark the clip** once start and end are set) with a note; bookmarks show as flags above the timeline, and **Bookmarks** lists the day's notes, plays from one when tapped, and lets you remove your own.
- **Digital zoom** on the full-size camera view and on recordings: pinch, scroll with a mouse, or use the zoom buttons, then drag to look around. Tap the zoom level to go back to the whole picture.
- **Search** finds bookmarks (by their notes) and alarms (by kind, input or camera) across every camera, on every server in a fleet, for the last 24 hours, 7 days or 30 days, optionally for one camera. Tap a result to play the recording from that moment.
- Light and dark themes, or follow the system, from the account menu. Everyone can change their own password there, and turn on **two-factor sign-in** (scan the QR code with an authenticator app, or type the key). Admins can turn it off for a user who lost their phone, in Server settings, Users.
- Admins open **Server settings** from the account menu to see the **System** status (disk space, what each camera's recordings use, about how many days the disk holds), to add users and set their roles, passwords and sign-in, to add, pause, test and remove webhooks (the signing secret is shown once), and to read and filter the audit log.

Not yet: maps and drawings, PTZ control. Those come next.

Live video needs the server's ports 8889 (TCP) and 8189 (UDP) reachable from the app. Browsers and apps can't always play H.265 over WebRTC; if a tile stays black for an H.265 camera, set that stream to H.264 on the camera.

It remembers the server address, username and trusted certificate. It never saves passwords or session tokens, so you log in each time it starts. If a server ends the sign-in (it ran out, or you were signed out elsewhere), the app signs out of that server and asks you to sign in again; extra monitor windows close until you do. Extra monitor windows keep their own place and view, apart from the main window's settings.

## Build and run

Install Flutter 3.50 or later, then from this folder:

```sh
flutter pub get
flutter run -d windows   # or macos, linux, or a connected phone
flutter test
```

Linux desktop builds also need `clang cmake ninja-build pkg-config libgtk-3-dev libmpv-dev`, and the Linux app needs `libmpv` installed to play recordings (`sudo apt install libmpv2` on Ubuntu and Debian).

Recordings are played with media_kit (MIT), which uses libmpv (LGPL builds). The player only talks to a local proxy inside the app; the proxy fetches clips from the server over the pinned HTTPS connection with your login.

# Amax VMS client

The Flutter app for Windows, macOS, Linux, iOS and Android.

What it does so far:

- Logs in to an Amax VMS server with a username and password.
- Trusts the server's own certificate only after you compare its fingerprint with the `TLS certificate` line the server prints at start, then refuses any other certificate for that server.
- Shows a camera wall with each camera's online and recording state, kept up to date from the server's live events.
- Plays live video in every tile over WebRTC, using each camera's smallest stream. Tapping a tile opens the camera full size at its best stream. Players reconnect by themselves if a stream drops.

Not yet: recordings, maps and alarms. Those come next.

Live video needs the server's ports 8889 (TCP) and 8189 (UDP) reachable from the app. Browsers and apps can't always play H.265 over WebRTC; if a tile stays black for an H.265 camera, set that stream to H.264 on the camera.

It remembers the server address, username and trusted certificate. It never saves passwords or session tokens, so you log in each time it starts.

## Build and run

Install Flutter 3.50 or later, then from this folder:

```sh
flutter pub get
flutter run -d windows   # or macos, linux, or a connected phone
flutter test
```

Linux desktop builds also need `clang cmake ninja-build pkg-config libgtk-3-dev`.

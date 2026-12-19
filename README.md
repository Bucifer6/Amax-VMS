# Amax VMS

An internal video management system for Amax sites: ONVIF camera discovery, recording, live and recorded streaming, with client apps for Windows, macOS, Linux, iOS and Android.

The design is in the spec: https://claude.ai/artifact/5nyjZkDVwnKZCTWS58XJyS

## Screenshots

Made with sample data and still pictures in place of video (`client/tool/screenshots`).

| Live | Focus |
| --- | --- |
| ![Live page, dark theme](docs/screenshots/desktop-live-dark.png) | ![Focus page](docs/screenshots/desktop-focus-light.png) |
| **Maps** | **Alarms** |
| ![Site map](docs/screenshots/desktop-maps-light.png) | ![Alarm history](docs/screenshots/desktop-alarms-light.png) |
| **Phone** | **Server settings** |
| ![Phone, dark theme](docs/screenshots/phone-live-dark.png) | ![Users](docs/screenshots/settings-users-light.png) |
| **Sign in** | |
| ![Sign-in screen](docs/screenshots/sign-in-light.png) | |

The app uses the standard Amax colours: Amax navy (#003E79, from the logo)
and white, a deep navy dark theme, the Amax logo (`client/assets/brand`) and
the Inter font (SIL Open Font Licence, `client/assets/fonts/Inter-OFL.txt`).

## Layout

| Folder | What it is |
| --- | --- |
| `server/` | The Go server: camera discovery, recording, streaming and the HTTPS API |
| `client/` | The Flutter client app (see client/README.md) |

## Running the server

### Installers

Each release has one installer per computer, which asks which parts to install:

| | File | Parts |
|---|---|---|
| Windows | `amaxvms-…-windows-x64-setup.exe` | Server and app, app only, server only, or choose. The server goes in Program Files\Amax VMS as the `amaxvms` service, running as its own account `NT SERVICE\amaxvms`, with the firewall opened; the app in Program Files\Amax VMS\App. Uninstall from Settings, Apps |
| macOS | `amaxvms-…-macos.pkg` (Intel and Apple silicon) | Server and app; **Customize** picks one. The server goes in /usr/local/amaxvms and runs as the hidden `_amaxvms` user (remove the server with `sudo /usr/local/amaxvms/amaxvms uninstall`), the app in Applications |
| Linux | `amaxvms-…-linux-amd64-installer.run`, `…-linux-arm64-installer.run` | `sudo sh amaxvms-…-installer.run` asks for the server, the app (x64) and the relay, and installs them with apt, dnf or zypper; the server runs as the `amaxvms` user. `--components server,client --yes` installs without asking. The `.deb` and `.rpm` packages are also downloads of their own |

Then the app opens on that computer, finds the server and sets it up (see [First-run setup](#first-run-setup)). Upgrading is installing the new version over the old one: the installer runs [`install`](#install-as-a-service) again, which keeps the service's settings (data and recordings folders, address, retention) and the [recording disks](#recording-disks), and brings the service up to date, and the parts installed before are offered again. A server from a release before v0.19.0 moves on the upgrade to the account of its own the service now runs as (see below): its folders are given to that account first, which on a large recordings disk can take a few minutes. Should the update fail, the service is started again as it was. Removing the server keeps its data (database, certificate and recordings).

The installers are not yet code-signed, so Windows SmartScreen says "Windows protected your PC" (choose **More info**, **Run anyway**) and macOS says the developer can't be verified (right-click the file, **Open**). Signing needs a code-signing certificate and an Apple Developer ID.

### First-run setup

A new server has no accounts. When the app starts it looks for servers on its own computer and, by a UDP broadcast on port 7443, on the local network, and lists them under the Server box. A new server opens the setup, in three steps:

1. **Administrator account**: the first admin's username and password. From another computer the app also asks for the server's **setup code**, which only the server computer shows: at the end of the install, in the Admin Tool, or by `sudo amaxvms setup-code`. So nobody else on the network can claim a new server. A reverse proxy on the server computer (nginx, Caddy) makes every request look local, so a request that carries a forwarding header (`Forwarded`, `X-Forwarded-For`, `X-Real-IP`, `Via`) needs the code too. A proxy that adds none of them (nginx adds no `X-Forwarded-For` unless told to, and a TCP pass-through adds nothing) should be turned on only after setup. Setup checks the username and password before it saves anything, so a refused setup leaves the recordings folder as it was.
2. **Where to keep video**: the server's disks, with their free space; a disk of its own is picked when there is a big one. The server marks the folder and restarts to record there. A folder is given by its full path; one whose name holds a line break or other control character is refused.
3. **Cameras**: the cameras that answered the network-wide ONVIF search, ticked; The search goes out of every network card the server has, so a camera network on a second card (or beside a VPN) is reached. **Scan an address range** (`192.168.1.0/24`, `192.168.1.10-60`, `192.168.1.10 - 192.168.1.60`, `192.168.1.*`, or several separated by commas) finds cameras on another subnet or with discovery off; a camera can be added by its address. One camera login adds every camera ticked; ones that refuse it stay ticked to try again.

After that the app is signed in. Setup can't be run again once an account exists; there is no admin token any more (one left by an older version is deleted).

Download the binary for your platform from the Releases page, or build it with Go 1.26 or newer:

```sh
cd server
go build ./cmd/amaxvms
./amaxvms serve            # HTTPS API on port 7443, data in ./data
./amaxvms discover         # list ONVIF cameras on this network
./amaxvms probe -user admin -pass PASSWORD 192.168.1.20   # read one camera's streams
```

On first run the server creates a self-signed TLS certificate in its data folder and prints its setup code. Set it up from the app, or with the API from the same computer:

```sh
curl -k https://localhost:7443/api/v1/setup
curl -k -X POST https://localhost:7443/api/v1/setup \
  -d '{"username":"john","password":"at least 10 characters","recordings":""}'
```

From another computer add `"code":"XXXX-XXXX-XXXX"`. The answer holds a session token to send as `Authorization: Bearer <token>`.

ONVIF discovery uses UDP multicast, so the server must be on the same network segment as the cameras, and the firewall must allow UDP port 3702.

### Install as a service

To start the server with the computer and restart it if it stops, unpack the release and run `install` from that folder as an administrator. It copies the server and MediaMTX to the program folder, registers the service and starts it. Running it again with a newer release updates it in place; the data is kept.

| System | Command | Program | Data | Log |
|---|---|---|---|---|
| Linux (systemd) | `sudo ./amaxvms install` | `/opt/amaxvms` | `/var/lib/amaxvms` | `journalctl -u amaxvms` |
| macOS | `sudo ./amaxvms install` | `/usr/local/amaxvms` | `/Library/Application Support/Amax VMS` | `amaxvms.log` in the data folder |
| Windows | `amaxvms.exe install` in a command prompt opened with Run as administrator | `C:\Program Files\Amax VMS` | `C:\ProgramData\Amax VMS` | `amaxvms.log` in the data folder |

`install` takes `-data`, `-recordings`, `-listen`, `-retention-days`, `-min-free-gb` and `-allow-local-calls` (see [Events and webhooks](#events-and-webhooks)), the same as `serve`. Run again on a computer where the service is installed, it keeps the service's settings and changes only the flags given, so `install -allow-local-calls` leaves the retention and recordings folder as they were (`-allow-local-calls=false` turns it off again). `-recordings` puts video on a disk of its own (for example `-recordings D:\AmaxRecordings` or `-recordings /mnt/video/amaxvms`) while settings, the database and keys stay in `-data` on the system disk. Install marks that folder with a `.amaxvms-recordings` file; the server only records into a folder that has it, so a disk that is not connected stops recording with a clear error instead of filling the system disk. The server checks each recording disk every 10 seconds: that its folder is there with that file, that the file names that disk, that the disk can be read and written (a small test file is written and deleted) and how much room it has. A disk that fails a check counts as failed at once; one that failed counts as working again after three checks in a row pass, so a loose cable does not make recording start and stop every few seconds. While the disk in use is not connected, has become read-only, has read or write errors, does not answer within 5 seconds or can't be written by the server's account, no camera records, and recording starts again by itself once the disk works. A missing or unmarked recordings folder no longer stops the server starting: it starts, serves live video and the recordings it can read, and says in System health why nothing records. It never makes a missing `-recordings` folder itself (only `recordings` in the data folder), so a disk that is not mounted is never replaced by an empty folder on the system disk. If the folder given with `-recordings` holds the file of a recording disk the server knows that is no longer at its own folder (a drive letter or mount point that changed), the server uses that disk there from now on, and the audit log says so (`recording_disk.relocate`). The recordings folder in use is the server's first recording disk: when the server starts, it adds its own id and the disk's id to that file (and makes and marks `recordings` in the data folder when that is the folder in use). A folder whose file names another server, such as one an earlier install recorded into, is taken over with its recordings, and the audit log says so (`recording_disk.adopt`). The server waits at most 5 seconds for the folder as it starts, so a network folder whose server is down doesn't stop it starting: the file is brought up to date at a later start. The service runs as an account of its own, with no rights beyond its folders, so a flaw in the server can't take over the computer: `amaxvms` on Linux, the hidden `_amaxvms` on macOS and the virtual account `NT SERVICE\amaxvms` on Windows. The data and recordings folders belong to that account (on Windows they are limited to it, the system and administrators). A service installed by an earlier release, which ran as LocalSystem on Windows or as root on macOS, moves to its account when `install` is run again, as the installers do on an upgrade, or **Save and restart** is pressed in the Admin Tool (on Windows also when it is started from the server icon, the Admin Tool or `amaxvms service start`); its data and recordings folders, including one picked at first-run setup, are given to that account first. On Linux and macOS a folder picked at first-run setup is given only when root wrote that choice, as a service that ran as root did: the server keeps it in the `recordings-folder` file in its data folder, which its own account can write, so a flaw in the server must not be able to name, say, /etc and have the next upgrade give it away. Even then it must be a recordings folder (it has the `.amaxvms-recordings` file, or is empty), reached by its own path (no symbolic link) and not a system folder (such as /etc, /usr, /var, /opt, /Library or /System), a home, a disk's mount point or a hidden folder; otherwise `install` and the Admin Tool leave it as it is and say why. A folder the server made itself at setup is its own already, so nothing changes for it. If they can't be given on Windows, the service stays on LocalSystem for now, says why, and tries again the next time, so an upgrade still starts the server. A folder that is the account's already isn't gone through again, so upgrading a server with a large recordings disk is quick. A Windows service an administrator moved to another account, such as one with rights to a NAS share, keeps it and its folders' rights, also when settings are saved in the Admin Tool. A new data or recordings folder it is given there or with `install` is limited like the others, and that account gets full control of it as well as `NT SERVICE\amaxvms`; if the folder takes no Windows permissions (some NAS shares), `install` says so and how to give it with `icacls`, and carries on. If first-run setup can't make the recordings folder you chose, it says how to make it and give it to that account. `install` prints the setup code of a new server; `amaxvms setup-code` shows it later. `amaxvms uninstall` stops and removes the service and keeps the data and recordings.

On Linux the service starts after the disks in /etc/fstab are mounted, network folders included (`After=… local-fs.target remote-fs.target`), and a recordings disk that is missing at boot does not stop it starting: its entry in `ReadWritePaths` has systemd's `-` prefix (`ReadWritePaths=/var/lib/amaxvms -/mnt/video/amaxvms`). Mount a recordings disk with `nofail` in /etc/fstab so the computer still boots without it. While it is unmounted, `sudo chattr +i /mnt/video` (the empty mount point) stops anything being written into the mount point by mistake. Mount an NFS recordings folder with `soft,timeo=50,retrans=2,nofail,_netdev`, so a file server that goes away makes the disk fail its check instead of hanging; CIFS mounts are `soft` by default on current kernels, so add `nofail,_netdev`. An upgrade, which runs `install` again, adds these lines to an existing service.

### Amax Server Admin Tool

The Admin Tool looks after the service on the server computer itself, and works while the server is stopped:

- whether the service runs and the server answers, with Start, Stop and Restart;
- free space on the data disk and each recording disk;
- the port apps connect to, days to keep recordings and free space to keep on each recording disk (Save and restart rewrites the service; a `-recordings` folder the server lists as a recording disk is dropped from the service's settings then, and stays the folder in use);
- the recording disks: what is found at each one's folder now, its free space and recordings, **Add disk** and **Give access** (see [Recording disks](#recording-disks));
- the ports to open in the firewall;
- the certificate's fingerprint, remote access site ID and expiry date;
- encrypted settings backups saved in the data folder's `backups` folder, and restoring one (from that list or a file), which restarts the server;
- resetting an account's password when nobody can sign in (the new password is shown once; two-factor sign-in is turned off unless you tick to keep it);
- looking for a newer release, only when asked;
- the end of the server log.

**Forgotten password.** An administrator of the server computer can give any account a new password: in the Admin Tool (**Reset a password**), or from a command prompt opened with **Run as administrator** with `"C:\Program Files\Amax VMS\amaxvms.exe" reset-password` (`sudo /opt/amaxvms/amaxvms reset-password` on Linux, `sudo /usr/local/amaxvms/amaxvms reset-password` on macOS). With no username it resets the only admin account, or lists the accounts to choose from. It prints a new random password, signs the account out everywhere, turns the account back on and turns off its two-factor sign-in (`-keep-2fa` keeps it). The audit log records it. Nobody on the network can do this; only someone who can already open the server's data folder.

Open it from the Start menu (**Amax VMS, Amax Server Admin Tool**; Windows asks to run it as an administrator), or run `sudo /opt/amaxvms/amaxvms admin` on Linux or `sudo /usr/local/amaxvms/amaxvms admin` on macOS. It serves a page on 127.0.0.1 only and opens it in a window of its own (Edge or Chrome in app mode, without tabs or an address bar; the default browser when neither is installed or the window fails to open), and quits when that window closes. Under `sudo` on Linux the window runs as you, not as root, as Chrome and Edge won't run as root; if no window appears, copy the printed address into a browser on that computer. The link it prints holds a one-time key: it works once, and the page then keeps a key of its own in a cookie, so other users who read the link (from the browser's command line, say) and web pages can't use it. On a server without a screen, run it with `-no-browser -port 7444` and reach it over SSH (`ssh -L 7444:127.0.0.1:7444 server`).

On Windows the server also has an icon by the clock (**Amax VMS server icon**, started at sign-in for every user): its dot is green when the server runs, amber while it starts or stops and red when it is stopped, and its menu opens the app and the Admin Tool and starts, stops or restarts the server (Windows asks for an administrator). `amaxvms service start|stop|restart` does the same from an administrator's command prompt.

## Users and roles

The first admin is made at [first-run setup](#first-run-setup); admins add other users in the app (Settings, Users) or with the API:

```sh
curl -k -X POST -H "Authorization: Bearer $TOKEN" https://localhost:7443/api/v1/users \
  -d '{"username":"amy","password":"at least 10 characters","role":"operator"}'
curl -k https://localhost:7443/api/v1/auth/login -d '{"username":"amy","password":"at least 10 characters"}'
```

Login returns a session `token` to send as `Authorization: Bearer <token>`. A session lasts at most 30 days, and ends sooner when nothing has used it for 12 hours (a lost laptop, or a token copied from a log). An open app uses its session every few seconds, so it stays signed in. Upgrading from v0.18.4 or before signs nobody out: those sessions count their 12 hours from the upgrade. Ended sessions are deleted every hour. **Sign out everywhere else** (`DELETE /api/v1/me/sessions`) ends a user's sessions on other devices; an admin can sign a user out everywhere (`DELETE /api/v1/users/{id}/sessions`) without changing their password.

**Signed in now.** Admins see everyone signed in at the moment (in the app, Settings, Users, Signed in now; or `GET /api/v1/sessions`): the user, what signed in, the computer's name, the address it signed in from, when, when it was last used, and the live video it has open. The app names itself in an `X-Amax-Client` header when it signs in (such as `Amax app 0.22; Windows`) and sends the computer's name as `device`; a sign-in without the header is shown as `Amax app (older)` when it comes from an app before v0.22 (Dart's own `User-Agent`), and as `API` otherwise, such as a script. Both are cut to 100 characters, without control characters, format characters (such as bidi overrides and zero-width characters) or private-use characters. Sessions from before v0.22 stay signed in and show neither. An admin can sign out the sessions they pick, or everyone but themselves, which asks for their password again (a password sent is checked even within the 10 minutes, as the app always asks), is recorded as `sessions.end`, and closes their live video at once. Each session has an `id` of its own, unrelated to its token. Last used moves on at most once a minute.

| Role | Can |
| --- | --- |
| `viewer` | Watch live video and recordings, list cameras, see site maps, and look through alarms, incidents, bookmarks, doors, points, external data and footage searches |
| `operator` | Everything a viewer can, plus handling alarms (claiming, acknowledging, resolving, snoozing and forwarding them) and raising them by hand, working on incidents, seeing reports and [system health](#system-health), bookmarking, exporting and checking clips, recording on demand, moving PTZ cameras, switching camera outputs, pressing rule buttons and unlocking doors |
| `admin` | Everything: cameras, users, site maps, rules, alarm settings, integrations, access control, backups, server settings and the audit log |

Passwords are hashed with bcrypt. Changing a password or disabling a user ends their sessions. The last enabled admin can't be removed, disabled or demoted. After 5 failed logins from one address, logins from it are refused for 15 minutes (429, with a `Retry-After` header saying when to try again). An IPv4 address counts the same however it is written (`10.0.0.9` or `::ffff:10.0.0.9`). IPv6 is also counted by /64, because any device can take as many addresses in its /64 as it likes: after 20 failed logins from one /64, logins from all of it are refused for 15 minutes. A /64 is often a whole office, so it gets more than one address's 5, and a few people mistyping their passwords don't lock everyone out. Each account has a limit too, whatever the address: after 5 failed logins as one username in 15 minutes, each further try at that username waits first, 1 second, then 2, 4 and so on up to a minute, one at a time (429 with `Retry-After`). That slows someone guessing one user's password or code from many addresses to about one try a minute. The user isn't held up at all where they signed in during the last 30 days: their address, or their /64 for IPv6. These places are read from the audit log, so a restart or an upgrade doesn't forget them. Anywhere else, each wait lets one try through, to whoever asks first. So while someone keeps guessing, a user at a new address may not get in, and should sign in from a place they used before. Once signed in, a user's own checks (their password again to confirm a change, a password change, two-factor sign-in) wait the same way by their session instead of the account. Guesses at their username don't hold them up there, wherever they are now, and someone guessing the password with a stolen session is still slowed down. Usernames that don't exist are slowed the same way, so the answers don't tell which usernames are real. The limits hold for guesses sent all at once too: an attempt counts while its password is checked, so with 5 under way from an address the next waits for them. The server checks at most half as many passwords at a time as it has processor cores, so a flood of sign-ins can't take the cores that record; a sign-in that can't be checked within 5 seconds gets 503 and `Retry-After`. Every login, failed login and change is written to the audit log, even when the app goes away before the answer (an export stopped half-way is recorded as `export.incomplete`).

**Cameras a user sees.** Viewers and operators see every camera unless an admin limits them (Settings, Users, then Choose cameras): pick groups (a group includes its subgroups and cameras added to it later) and single cameras. A limited user's camera list, live and recorded video, alarms, bookmarks, exports, incidents, PTZ, site maps and live events only cover their cameras; to them, other cameras don't exist. Alarms with no camera (a point or door linked to none, a rule's own alarm) are for everyone: a limited user gets them live, finds them in the alarm history and report, can open, claim, acknowledge and forward them, can be forwarded them, and can put them in incidents. Admins always see everything. In the API this is `camera_access` on a user: `null` for all cameras, or `{"cameras":[1,2],"groups":["Head office"]}`. A new user is saved together with their list, so a list that is refused (400) creates no account.

**Two-factor sign-in.** Each user can turn it on in the app (**App settings**, **Security**, then **Two-factor sign-in**) with any authenticator app, such as Google Authenticator, Microsoft Authenticator, 1Password or Authy. After that, signing in needs the password and the 6-digit code from the app. A code works once. Wrong codes count towards the failed logins, from the address and as the account (or, once signed in, the session). Changing your own password, or setting up a new authenticator app in place of the one you use, needs a code from the app too, so a session left open and a password that got out can't take the account over; with an app from v0.19.0 or before, which doesn't ask for the code there, a user with two-factor sign-in changes their password from a newer app. If someone loses their phone, an admin turns it off for them in Settings, Users. The secret is stored encrypted, like camera passwords.

### Asking for the password again

Some changes ask for the admin's password again (and the code from their authenticator app, with two-factor sign-in) unless they signed in within the last 10 minutes, so a session token that got out can't make them alone:

- making a settings backup, and restoring one;
- keeping the audit log or event history for less time, and accepting a clock jump;
- adding a user, changing a user's role, password, cameras, two-factor sign-in or whether they are disabled, removing a user, signing a user out everywhere, and signing out sessions from the list of who is signed in now (`DELETE /api/v1/sessions/{id}`, `POST /api/v1/sessions/end`; a password sent with these is checked even within the 10 minutes);
- adding a recording disk, using a disk's folder as it is (`use_found`), keeping more free space on a disk (which deletes its oldest recordings sooner), and removing a disk that holds recordings or has not been counted yet (see [Recording disks](#recording-disks));
- a change that keeps less video, so a stolen session can't lose recordings.

These keep less video, and ask:

- changing a camera (`PATCH /api/v1/cameras/{id}`) so it keeps its recordings, or all of them, for fewer days (`retention_days`, `keep_all_days`; 0 counts as the server's retention), turns recording off, records at fewer times of the week (`record_schedule`, `record_template`), records only the main stream when it has two, records only around motion or detections where it kept more (`record_mode`), or keeps less before or after each event;
- removing a camera (`DELETE /api/v1/cameras/{id}`), whether or not it was recording: it stops recording, and what it recorded is then kept for the server's retention. A password sent with it is checked even within the 10 minutes, as the app always asks for it;
- putting cameras on the recording defaults (`POST /api/v1/cameras/recording-defaults`) when one of them recorded all the time or both streams;
- saving recording schedules (`PUT /api/v1/recording-templates`) so a camera that uses one records at fewer times of the week, including moving the cameras of a removed schedule to one that records less;
- removing someone else's bookmark (`DELETE /api/v1/bookmarks/{id}`), as a bookmark keeps the video it marks past the camera's retention;
- deleting an incident that holds alarms or clips, whose video it keeps (`DELETE /api/v1/incidents/{id}`), and taking out an alarm or clip someone else added (`DELETE /api/v1/incidents/{id}/items/{item}`).

What keeps as much video or more doesn't ask: renaming or moving a camera, keeping video longer, recording more of the week, more streams or all the time, and everyday work such as removing your own bookmarks or the video you added to an incident. Nor do a camera's own picture, stream and privacy settings, how far its picture is turned, its motion detection, or rules: they change what is recorded or when an event is raised, not what is kept.

Without the password the answer is 403 with `"password_required": true` (and `"two_factor_required": true` with two-factor sign-in), and the app asks for it. Send it as `"password"` and `"code"` in the request's JSON body where the endpoint above says so, or in the `X-Confirm-Password` (base64url, so any text fits) and `X-Confirm-Code` headers, which every one of them takes; the user, camera, recording schedule, bookmark, incident and recording disk endpoints and restore take only the headers, as their bodies hold other things. A wrong password or code counts as a failed sign-in and is recorded as `password.confirm_failed`. A new admin, or a user whose password an admin set, signs in afresh, which is why adding and changing users is guarded too: otherwise an old token could make a fresh session that skips every other check. With an app from v0.19.0 or before, which doesn't ask, sign out and in again first, then make the change within 10 minutes. An app from v0.19.1 asks for all of these when the server wants it.

### Audit log

The audit log records who did what, from where and when: every sign-in and failed sign-in, every change to cameras, users, rules and settings, every alarm handled, every incident change, export and report download, and who watched which camera. Admins search it in Settings, Logs, Audit log, or with the API: by who, by kind of action (such as `user.` for user changes, `alarm.` for alarm handling or `video.` for watching), by text in what was done, and by date range. It pages back as far as entries are kept, and **Download CSV** saves up to 100,000 entries that match; each download is itself recorded as `audit.export`.

**Who watched what.** Opening a camera's live video is recorded as `video.live`, and its recordings (listing or playing them) as `video.playback`, with the camera, the stream and, for recordings, the time asked for. A player asks again every few seconds, so each is recorded at most once every 10 minutes for each user and camera. Video refused to someone isn't recorded as watched. Exports are recorded as `export`, with the time the file really covers, its size and its SHA-256, then the time asked for when it differs, its gaps and any recording disk left out because it was not connected, for example `camera 5 2026-12-10T09:00:00Z to 2026-12-10T09:20:10.8Z (hi), 52428800 bytes, sha256 …; asked 2026-12-10T09:00:00Z to 2026-12-10T09:30:00Z; gaps 2026-12-10T09:12:02.9Z to 2026-12-10T09:12:07.9Z`. Times are in UTC, to the millisecond. Pictures saved from a live tile are recorded as `video.picture`, with the camera and the time on the picture; filtering by `video.` takes these in with the video watched (the apps call that filter **Video watched or saved**).

**How long it is kept.** Entries are kept for 365 days by default; an admin can choose 30 to 3660 days, or keep them forever. A server upgraded from v0.18.4 or before, which kept every entry, goes on keeping them forever until an admin chooses a time. Older entries are deleted once a day, and the deletion is itself recorded as `audit.prune`, with how many went. Keeping the log for less time asks for the admin's password again, unless they signed in moments ago, and is recorded as `settings.audit`. Open admin apps hear of the change from the `audit_settings.changed` event.

### Site logs

The site logs answer "what happened, and when?" for the whole site in one list, newest first: what happened to the server and its devices, with what users did. A camera that went offline last week can be found there. Admins open them in Settings, Logs, Site logs. Operators can read the entries for the cameras they may see through the API.

The server writes an entry as each of these happens (the `code` is the event's):

| Code | Type | Severity | Source |
| --- | --- | --- | --- |
| `camera.online`, `camera.offline` | device | information; offline is an error | the camera |
| `recording.started`, `recording.stopped` | device | information; stopped while the camera should be recording is a warning | the camera |
| `storage.pruned` | server | warning while a camera keeps video for a set time ("deleted early"); information when every camera keeps it until the disk is full ("deleted to make space") | the recording disk |
| `health.problem` | device for a camera's problem, access for an access system's, otherwise server | warning, or error for a critical problem | the camera, access system, integration or recording disk, or the server |
| `health.resolved` | as `health.problem` | information | as `health.problem` |
| `server.started`, `server.stopping` | server | information | the server, by its computer's name |
| `mail.failed` | server | error | the server |
| `access_system.connected`, `access_system.disconnected` | access | information; disconnected is a warning | the access system |
| `camera.network_lost`, `camera.network_unconfirmed` | device | warning | the camera: after its network settings changed, it did not answer, or a device took its login but did not show it is the same camera |

A camera's main stream counts, as for rules; its second stream is left out. An access system that can't be reached at first is logged once, then once each time the server connects to it and loses it, not at every retry. What users did comes from the [audit log](#audit-log) as type `user`, with the user as the source, the action as the code and what it was done to as the message; it is read with the rest, not copied, so it is kept as long as the audit log keeps it. An action that failed or was refused (such as `password.change_failed`) is a warning, anything else information. The server's own audit entries for a camera lost after a network change are listed once, as the camera's `camera.network_lost` or `camera.network_unconfirmed` above. The other entries are event history: they are deleted with the alarms and door events, as [Live view and recording](#live-view-and-recording) says, and at most the newest 500,000 are kept, even while event history is kept for good. An entry keeps the name its source had then.

Repeats are merged, so a camera that keeps dropping or a disk that is always full can't fill the logs. A source writes the same entry (the same code; for health problems the same problem, for email the same rule) at most 5 times an hour, counted from the first; a disk's `storage.pruned` once, when it starts deleting. The rest are counted, and when the hour is up (or the server stops) the last of them is written once, saying how many there were: `data.repeated` and `data.first_at`, the first of them; for `storage.pruned`, `data.files` and `data.bytes` add up what they deleted. So the newest entry of a source still says how it is now.

Search by type (Server, Cameras and devices, Users, Access control), severity, source, time and text, page back with **Load older**, and **Download CSV** saves up to 100,000 entries that match; each download is recorded in the audit log as `logs.export`. An operator gets only device events of the cameras they may see, whatever they ask for.

## API

All endpoints except health, setup, login and the ones other systems send to with a token of their own need `Authorization: Bearer <token>`. The role needed is shown for each. Every route the server answers is in these tables (and in the sections they link to); a test fails when one is missing or its role differs.

A request's headers must arrive within 10 seconds, and its body must keep coming: it has a minute to start and must then average at least 4 KB a second, so a large upload on a slow link has the time it needs. A client that sends more slowly is cut off, and a connection left idle between requests is closed after 2 minutes, so slow or silent clients can't hold connections open until the server runs out. Event streams and exports are not limited, as they send for as long as they last.

| Method and path | Role | What it does |
| --- | --- | --- |
| `GET /api/v1/health` | none | Server status and version: `status` (`ok`) and `version`, the release tag the server was built from, such as `v0.22.0` (`dev` for a build of your own). The app's **About Amax VMS** shows each signed-in server's `version` from it, without the `v` (Version 0.22.0), as it shows its own |
| `GET /api/v1/setup` | none | Whether the server still needs first-run setup: `{"needed", "this_computer"}`, and while it does, `host`, `version`, the recordings folder (`recordings`, `recordings_fixed`) and the computer's disks (`volumes`). See [First-run setup](#first-run-setup) |
| `POST /api/v1/setup` `{"username", "password", "recordings", "code", "device"}` | none | Makes the first admin and signs in (`device` and the `X-Amax-Client` header as for login): answers 201 with `token`, `expires_at`, `user` and `restarting` (true when a new recordings folder needs a restart). From another computer, or through a proxy, `code` is the setup code (403 with `"code_needed": true` without it); 409 once the server is set up |
| `POST /api/v1/auth/login` | none | Log in: `{"username", "password"}`, plus `"code"` from the authenticator app for users with two-factor sign-in (without it the answer is 401 with `"two_factor_required": true`). Optionally `"device"`, the computer's name, and an `X-Amax-Client` header naming the app (`Amax app 0.22; Windows`); without the header the session is listed as `Amax app (older)` for an app before v0.22 and `API` for anything else (see [Signed in now](#users-and-roles)). Raises `session.started`. 429 with `Retry-After` after 5 failures from an address (or 20 from an IPv6 /64) in 15 minutes, or while tries at that username wait after 5 failures (see [Users and roles](#users-and-roles)); 503 with `Retry-After` when the server is too busy checking other sign-ins |
| `POST /api/v1/auth/logout` | viewer | End this session |
| `GET /api/v1/me` | viewer | Who am I |
| `POST /api/v1/me/password` `{"current", "new", "code"}` | viewer | Change your own password. With two-factor sign-in, `code` from the authenticator app is needed too (403 with `"two_factor_required": true` without it, or when it is wrong). Ends your other sessions and returns a new `token` |
| `POST /api/v1/me/two-factor/setup` `{"password", "code"}` | viewer | Start two-factor sign-in: returns `secret` and an `otpauth://` `uri` for a QR code. Nothing changes until it is enabled. To replace an authenticator app already in use, `code` from that app is needed too (403 with `"two_factor_required": true` without it) |
| `POST /api/v1/me/two-factor/enable` `{"code"}` | viewer | Turn two-factor sign-in on with a code from the app |
| `POST /api/v1/me/two-factor/disable` `{"code"}` | viewer | Turn it off with a current code |
| `GET /api/v1/me/event-prefs` | viewer | Which events this user sees: `prefs` (`kinds` map of kind to `log`/`show`/`sound`/`popup`, `other`, `cameras`, `groups`, `min_priority` 0-4), `source` (`mine`, `role` or `built-in`) and `role_default` |
| `PUT /api/v1/me/event-prefs`, `DELETE /api/v1/me/event-prefs` | viewer | Save this user's own choices; `DELETE` forgets them and goes back to the role default |
| `GET/PUT /api/v1/event-prefs/defaults` `{"roles":{"operator":{...}},"reset_users":false}` | admin | Defaults per role; `reset_users` also clears the choices users of those roles made |
| `GET /api/v1/cameras` | viewer | Lists cameras and their streams. Below admin, each camera leaves out what would let someone reach it around the server: `username`, `device_url`, `tls_fingerprint`, `firmware`, `serial`, and each stream's `rtsp_url` and `tls_fingerprint`. Viewers and operators watch through the server's own streams. A camera whose stored password can't be read has `"password_unreadable": true` (enter its password again). Every camera has `turn`, how far apps turn its picture: 0, 90, 180 or 270 degrees clockwise, 0 until an admin sets it (see [Turning the picture](#turning-the-picture)) |
| `GET /api/v1/cameras/{id}` | viewer | One camera, with the same fields as in the list |
| `GET /api/v1/media` | viewer | Where to watch: ports and one path per stream. Also the server's time zone, as `time_zone` (such as "Europe/London") and `posix_tz` ("GMT0BST,M3.5.0/1,M10.5.0"), so the app reads recorded times on the server's clock; servers up to 0.19.1 leave them out. `streams`, `playback_port`, `time_zone` and `posix_tz` are given whether or not MediaMTX is installed, as the server serves recorded video itself. `recordings_available` says whether recorded video is being served now, and `live_available` whether MediaMTX runs, so live video can be watched. `available` keeps its old meaning, that MediaMTX is installed; only then are the live ports (`webrtc_port`, `hls_port`, `rtsps_port`) and `ice_servers` given. `retention_days` is given either way (servers up to 0.20.0 give it only with MediaMTX). Without MediaMTX, `reason` says why. Servers up to 0.19.1 answer only `available`, `reason` and `object_detection` without it. `analytics_interval_ms` is the time between the pictures the server's own analytics look at (`-analytics-interval`), in which a camera's `motion_seconds` is counted; servers up to 0.20.0 leave it out, and don't know `motion_seconds` or `detect_sensitivity` |
| `POST /api/v1/cameras/discover` | admin | Lists ONVIF cameras that answer on the local network. Each says whether it is added already (`added`, matched by its address, on HTTP or HTTPS) and, when it is, as which camera (`camera_id`); servers up to 0.21 leave both out |
| `POST /api/v1/cameras/scan` `{"range": "192.168.1.0/24"}` | admin | Looks for ONVIF cameras in an address range (the forms first-run setup takes), for cameras the network-wide search doesn't reach. One scan covers at most 1,024 addresses (a /22). A bigger range, the whole IPv4 space included, is refused with 400. Each device has `added` and `camera_id` as in `discover` |
| `GET /api/v1/devices` | admin | Every camera as a device, for the [devices table](#devices-table), read from the server's database in one query with no camera calls: `devices`, each with `camera_id`, `kind` (`camera`), `name`, `group`, `address`, `manufacturer`, `model`, `firmware`, `serial`, `mac`, `secure` (the server talks to it over HTTPS), `http_port`, `https_port`, `rtsp_port`, `status` (`connected`, `not_present` or `not_checked`), `checked_at` (when the server last read it; null when never), `read_at` (when a read last worked: `mac` and the ports are from then), `check_error` (why the last read failed, when it did), `replaced_at` (when it was last moved onto another device with Replace; null when never) and `added_at`; and `check_minutes`, how often each camera is read again (60). Servers up to 0.21 answer 404 |
| `POST /api/v1/devices/initialise` `{"address", "username", "password", "name", "group"}` | admin | Sets the first user, an administrator, on a factory-new ONVIF camera (one with no users yet, which takes its first without a login), then adds it with that user as `POST /api/v1/cameras` does (201 with the camera). `username` is 1 to 32 letters, digits, dots, dashes or underscores; `password` 8 to 64 characters; `name` and `group` are optional. Before it sends the user it asks the camera, without a login, for its users: a camera that lists any (one with ONVIF authentication turned off) is not factory-new and is not sent one. 409 when the camera is added already (a camera at the same host on any port or path counts), or with `"has_users": true` when it already has users (add it with one of their logins instead); 422 with `"refused"` (the camera's ONVIF fault, such as `PasswordTooWeak`, `PasswordTooLong`, `UsernameTooShort`, `UsernameTooLong`, `UsernameClash` or `TooManyUsers`) when the camera answered but refused the user, and `error` says what to change; 502 when it can't be reached, or answered with an error when asked for its users. When the user is set but adding fails, the answer has `"initialised": true` and says so: add the camera with the new login. Audited as `camera.initialise` (the address and user name, never the password), then `camera.add`. The login goes to the camera over its address as typed: plain HTTP unless it is an `https://` address. Servers up to 0.21 answer 404 |
| `POST /api/v1/cameras/recording-defaults` `{"cameras": [1, 2]}` | admin | Puts cameras (all of them when none are listed) on the defaults new cameras get: record on motion, with the server's own motion detection on, and keep only the main stream. Video already recorded is kept. Asks for your password again, in the headers, when a camera recorded all the time or both streams |
| `POST /api/v1/cameras` | admin | Adds a camera: `{"address": "192.168.1.20", "username": "admin", "password": "...", "name": "Front door", "group": "Head office/Car park"}` (name and group optional). The server reads its model and streams over ONVIF |
| `PATCH /api/v1/cameras/{id}` | admin | Renames a camera or moves it to a group: `{"name": "North gate"}`, `{"group": "Head office/Car park"}`, or `{"group": ""}` for none (a group is names separated by `/`); also `{"recording_off": true}`, `{"retention_days": 7}` `{"keep_all_days": 2}` (keep all video 2 days, then only the minutes around alarms, motion, detections and bookmarks) and `{"record_schedule": {"days": [1,2,3,4,5], "from": "18:00", "to": "07:00"}}` (record only then; `null` for always). `{"analytics": {...}}` sets the server's own analytics (see [Server analytics](#server-analytics)), or `null` turns them off; fields left out of it keep their stored values, so a save from an older app doesn't reset `motion_seconds`, `detect_sensitivity`, `threshold` or `ignore_zones`, nor a rule's `off`, `timeout_seconds` or `sensitivity` (each rule sent is matched to the stored rule it stands for). A change that keeps less video asks for your password again, in the headers (see [Asking for the password again](#asking-for-the-password-again)) |
| `DELETE /api/v1/cameras/{id}` | admin | Removes a camera. Its recordings stay for the server's retention. Asks for your password again, in the headers, unless you signed in within the last 10 minutes; a password or code sent is always checked, so a wrong one is refused (403). Servers up to 0.21 asked only when the camera was recording or kept its video longer than the server does |
| `GET /api/v1/cameras/{id}/snapshot` | viewer | A still picture from the camera (JPEG), for drawing zones or saving a picture; 502 when the camera can't give one |
| `POST /api/v1/cameras/{id}/pictures` `{"at": "<RFC 3339>"}` | viewer | Records in the audit log, as `video.picture`, that the user saved a picture of the camera's live video taken at `at` (the apps' **Save picture** on a live tile). The app makes the picture itself, so nothing is sent back: 204. Users limited to some cameras get 404 for the others. Servers up to 0.19.1 don't have it, and the apps save the picture all the same |
| `POST /api/v1/cameras/{id}/motion/preview` | admin | Tries the camera's pixel motion with draft settings on its own pictures, before they are saved, so the app can show the level against the threshold. The body is analytics settings, laid over the camera's saved ones as `PATCH` does (an empty body tries the saved ones); they are checked as a save is, and nothing is saved. A temporary detector takes the camera's pictures at the analytics interval, with privacy zones covered, for 2 minutes, then stops. One runs per camera: a new one takes the place of the last, so the app sends one each time a setting changes. At most 16 run at once on the server (429 after that). Answers the preview's status, as `GET` does. Servers up to 0.20 answer 404 |
| `GET /api/v1/cameras/{id}/motion/preview` | admin | What the camera's motion preview saw in its latest picture: `{"level": 0.004, "need": 0.009, "active": false, "box": [x0, y0, x1, y1], "running": true, "pictures": 12, "until": "..."}`. `level` and `need` are as in the live outlines; `active` is whether the draft settings would call it motion now; `box` is where it changed (all 0 when the level is under the need); `running` turns false once the preview has stopped; `pictures` counts the pictures looked at (the first only starts the comparison); `level` and `need` are 0 until `pictures` is at least 1, as the need's 2-cell minimum depends on the picture's shape; `error` says why the camera's pictures can't be had, while they can't. 404 when the camera has no preview |
| `DELETE /api/v1/cameras/{id}/motion/preview` | admin | Stops the camera's motion preview, when the app no longer shows it. 204 |
| `GET /api/v1/cameras/{id}/activity?from=...&to=...` | viewer | What the camera's timeline shows between two RFC 3339 times (the last 24 hours when left out; at most 7 days). `activity` lists periods of motion and detections (`kind` is `motion`, `person`, `vehicle`, `object`, `line_crossing`, `loitering` or `crowd`), by start, with `start` and `end`: periods of one kind less than 2 seconds apart are joined, cut to the window, and one still going ends now with `"open": true`. `kept` is false for plain motion on a camera that keeps only the video around detections. Activity that started more than 6 hours before `from` is left out. `alarms` lists the other alarms (those that need acknowledging) that ran in the window, newest first, at most 1,000, each with `id`, `kind`, `start`, `end` (null while going on) and `priority`. Also `record_mode`, `pre_event_seconds` and `post_event_seconds` (in use, defaults filled in), `motion_source` (`server` when the server's own motion detection runs, `camera` when the camera sent motion in the last 30 days, else `none`), `history_from` and `history_days` (how far back [event history](#live-view-and-recording) is kept; null and 0 when none is deleted) and `truncated`, true when there were more than 20,000 periods or 1,000 alarms. Users limited to some cameras get 404 for the others. Servers up to 0.19.1 don't have it |
| `GET /api/v1/cameras/{id}/settings` | admin | The camera's own settings, read over ONVIF: `picture` and `picture_options`, `streams` (each encoder with its options), `lens` for a motorised lens, picture rotation and IR lamp (see [Turning the picture](#turning-the-picture)), and its `web_page`. A part the camera can't give has `picture_error` or `streams_error` instead |
| `PUT /api/v1/cameras/{id}/settings/picture` | admin | Change picture settings (`brightness`, `contrast`, `saturation`, `sharpness`, `ir_cut`, `wdr`, `wdr_level`, `backlight`, `exposure`, `focus`, `white_balance`, `stabilization`, `defog`, `tone`, `noise_reduction`) within the options the camera gives; 400 for a value outside them |
| `PUT /api/v1/cameras/{id}/settings/streams/{token}` `{"width", "height", "frame_rate", "bitrate_kbps", "gop", "quality"}` | admin | Change one of the camera's encoders within its options; 404 for a stream the camera doesn't have |
| `POST /api/v1/cameras/{id}/settings/focus` `{"action": "near"}` | admin | Move a motorised lens' focus: `near` or `far` until `stop`, or `auto` to focus once. A move stops by itself after 5 seconds, so a lost `stop` can't leave the lens at its end; send `near` or `far` again to keep going |
| `PUT /api/v1/cameras/{id}/settings/orientation` `{"rotate": "ON", "degree": 180}` | admin | Turn the picture on the camera itself, over ONVIF: `OFF`, `ON` with an angle from the lens' `degrees`, or `AUTO` when `rotate_modes` offers it. 400 for one the camera doesn't offer; 502 with the lens' `rotate_problem` when its rotation can't be read. See [Turning the picture](#turning-the-picture) |
| `PUT /api/v1/cameras/{id}/turn` `{"turn": 90}` | admin | Turn the camera's picture in the apps instead, for a camera that can't turn it itself, or not by that angle: 0, 90, 180 or 270 degrees clockwise (400 for any other). Answers with the camera. Recording and streams carry on untouched, so it doesn't ask for your password again. Recorded as `camera.turn` (`camera 3 0° to 90°`); open apps get `camera.changed` |
| `PUT /api/v1/cameras/{id}/settings/ir-lamp` `{"state": "Auto"}` | admin | Switch the IR lamp `On`, `Off` or `Auto` |
| `GET /api/v1/cameras/{id}/device` | admin | The device's `address`, whether the server reaches it over HTTPS (`secure`), and its network cards (`network`); `error` when it can't be asked |
| `POST /api/v1/cameras/{id}/reboot` | admin | Restarts the camera: `{"status": "restarting"}` |
| `GET /api/v1/cameras/{id}/network` | admin | The camera's network settings (`settings`: `dhcp`, `address`, `prefix`, `gateway`, `dns_from_dhcp`, `dns`, `http_port`, `https_port`, `rtsp_port`), and `move` after a change: its `state` (`waiting` while the server looks for the camera, then `done`, `lost` or `unconfirmed`), `address` and `message` |
| `PUT /api/v1/cameras/{id}/network` | admin | Change them, with the same fields. The server follows the camera to its new address; 409 while it is still looking after the last change, 400 for an address another camera has. It moves the camera only to a device that shows it is the same camera: the same serial number, or for a camera that gives none, the same network card. Until then it sends the camera's password there only as an ONVIF digest, never plainly. Otherwise `move.state` ends `unconfirmed`, with that device's `address`, and System health asks an admin to check it and enter the address with Replace |
| `PUT /api/v1/cameras/{id}/privacy` `{"zones": [{"name", "points"}]}` | admin | Set privacy zones. The camera is asked to hide them itself; when it can't, they are saved anyway, the app covers them, and the answer says why. Either way the server covers them in black in every still it takes (`/snapshot`, training pictures) and in the pictures its own analytics look at, so nothing in them raises motion or detections or ends up in object pictures and look-alike searches. Object pictures kept before the zones were drawn are not changed. The camera's old masks stay until the new ones are in place, or are put back when they can't be |
| `POST /api/v1/cameras/{id}/password` `{"password"}` | admin | Change the password on the camera itself (8 to 64 characters) and the one the server keeps |
| `POST /api/v1/cameras/{id}/replace` `{"address", "username", "password"}` | admin | Move the camera onto another device, such as a new camera fitted in place of a broken one, keeping its name, settings and recordings; also how a changed address or password is entered. 409 when another camera uses that device (at its HTTP or its HTTPS address), 422 when it refuses the login. The devices table then shows the date (`replaced_at`) and reads the new device's MAC address and ports at once |
| `POST /api/v1/cameras/{id}/encryption` `{"video": true}` | admin | Check the camera again and use HTTPS and RTSPS where it can; `false` moves its video back to plain RTSP. See [Encryption on every link](#encryption-on-every-link) |
| `GET /api/v1/cameras/{id}/relays`, `POST /api/v1/cameras/{id}/relays/{token}` `{"active": true, "seconds": 5}` | operator | List the camera's outputs, or switch one on, off, or on for 1 to 600 seconds (see **Camera outputs** under [Rules](#rules)) |
| `POST /api/v1/cameras/{id}/record` `{"minutes": 30}` | operator | Record a camera now, for 1 to 480 minutes (asking again lengthens it), or stop with `{"stop": true}`; answers `{"until"}` |
| `POST /api/v1/cameras/{id}/alarm` `{"note"}` | operator | Raise an alarm on the camera by hand, with an optional note; it waits in Alarms to be acknowledged |
| `GET /api/v1/recording/manual` | viewer | The cameras you can see that are recording on demand (by an operator or a rule), with when each stops: `{"cameras": {"3": "2026-12-11T10:00:00Z"}}` |
| `GET /api/v1/analytics/live` | viewer | What the server's analytics outlined on each camera's latest picture in the last few seconds (people, vehicles and a site model's own classes; not motion, which servers up to 0.24 also outlined), for drawing over live video: `{"cameras": {"1": {"at": ..., "boxes": [...], "motion": {"level": 0.004, "need": 0.009, "active": false}}}}`. `motion` is the camera's pixel motion in its latest picture: `level` is the share of the watched picture that changed (in a zone, or anywhere without zones, and in no area to ignore), `need` the share that must change for motion, and `active` whether motion is going on. Only cameras with outlines are listed, as before; with `?motion=1`, cameras with motion but no outlines are listed too, with `"boxes": []`. Servers up to 0.20 send no `motion` and ignore `motion=1` |
| `GET /api/v1/users`, `POST /api/v1/users` | admin | List or add users: `{"username", "password", "role"}`, and optionally `"camera_access"` (saved with the account; a bad list gets 400 and adds no one). Adding one asks for your password again (see [Asking for the password again](#asking-for-the-password-again)) |
| `PATCH /api/v1/users/{id}` | admin | Change `role`, `password`, `disabled` or `camera_access`; `{"two_factor": false}` turns off a user's two-factor sign-in (for a lost phone). Asks for your password again. Your own password and two-factor sign-in are changed under `/api/v1/me`, which ask for your current password or a code: here they get 403 |
| `DELETE /api/v1/users/{id}` | admin | Remove a user. Asks for your password again |
| `DELETE /api/v1/users/{id}/sessions` | admin | Sign a user out everywhere: `{"ended": 2}`. Asks for your password again |
| `DELETE /api/v1/me/sessions` | viewer | Sign out on every other device; this one stays signed in: `{"ended": 1}` |
| `GET /api/v1/sessions` | admin | Everyone signed in now: `{"sessions": [...]}`, each with `id`, `user_id`, `username`, `role`, `client` (`Amax app 0.22; Windows`, `API`, or empty for sessions from before v0.22), `device` (the computer's name, or empty), `ip` (where it signed in from), `signed_in_at`, `last_used_at` (moves on at most once a minute), `expires_at`, `live_streams` (live video streams open now), `cameras` (the cameras they show) and `this` (the session you asked with). By user name, newest first. Servers up to 0.21 answer 404 |
| `DELETE /api/v1/sessions/{id}` | admin | Sign one session out: `{"ended": 1}`; 404 when it has already ended, 400 for your own session (sign out instead). Asks for your password again, in the headers, and checks one sent even within the 10 minutes. Recorded as `sessions.end`, raises `session.ended`, and closes its live video at once |
| `POST /api/v1/sessions/end` `{"ids": [...]}` or `{"all_but_me": true}` | admin | Sign out the sessions listed (at most 1,000; ones already ended are skipped), or everyone but you: `{"ended": 3}`. 400 for both or neither, a bad id, or your own session in `ids`. As for `DELETE /api/v1/sessions/{id}` otherwise |
| `POST /api/v1/backup` | admin | An encrypted settings backup file: `{"passphrase"}` (at least 8 characters). Unless you signed in within the last 10 minutes, also `"password"` (and `"code"`, with two-factor sign-in); without them the answer is 403 with `"password_required": true`. 409 when the settings are too big for a backup that could be restored. See [Settings backups](#settings-backups) |
| `POST /api/v1/restore?restart=1` | admin | Checks an uploaded backup (the body, at most 256 MB) with the passphrase in the `X-Backup-Passphrase` header (base64url) and uses it from the server's next start; `restart=1` restarts the server now. It replaces the settings and keeps the server's history; every session ends (see [Settings backups](#settings-backups)). Answers `{"manifest", "restarting"}`; 422 for a wrong passphrase or a file that isn't a backup. Asks for your password again, in the headers |
| `GET /api/v1/audit?actor=sam&action=user.&q=gate&after=...&before=...&before_id=900&limit=200` | admin | Audit entries, newest first: `entries` (each `id`, `at`, `actor`, `action`, `target`, `ip`) and, when there are older ones, `next_before_id` to send as `before_id` for the next page. `actor` is a whole name in any case, `action` the start of an action (`user.`, `alarm.`, `video.`), `q` text in the action, target or address, `after` and `before` RFC 3339 times, `limit` 1 to 1000 (default 200; more is taken as 1000). See [Audit log](#audit-log) |
| `GET /api/v1/audit.csv?actor=...&action=...&q=...&after=...&before=...` | admin | The entries the same filters pick as CSV, newest first, at most 100,000 (`X-Truncated: true` when there were more). Audited as `audit.export` |
| `GET /api/v1/logs?types=server,device&severities=warning,error&sources=camera:3,access_system:2,user:sam&from=...&to=...&q=gate&before_id=...&limit=200` | operator | [Site logs](#site-logs), newest first: `entries` (each `id`, `at`, `type`, `severity`, `source_kind`, `source_id` when it has one, `source_name`, `code`, `message` and, when there is more, `data`) and, when there are older ones, `next_before_id` to send as `before_id` for the next page. `types` are `server`, `device`, `user` and `access`; `severities` `info`, `warning` and `error`; `sources` a kind (`server`, `disk`, `integration`, `camera`, `access_system`, `user`) or a kind and an id, such as `camera:3`, with a user by name (`user:sam`), at most 500. Each is a comma-separated list, and empty picks all. `from` and `to` are RFC 3339 times; `q` is text in the message, source or code (for users: the action, what it was done to, the user or the address), in any case, letters such as Ö included; `limit` 1 to 1000 (default 200). Admins see everything; an operator sees only `device` entries of the cameras they may see. An `id` is `s` and a number for the server's own entries and `a` and the audit entry's id for a user's |
| `GET /api/v1/logs.csv?types=...&severities=...&sources=...&from=...&to=...&q=...` | operator | The entries the same filters pick as CSV (`id`, `at`, `type`, `severity`, `source_kind`, `source_id`, `source_name`, `code`, `message`), newest first, at most 100,000 (`X-Truncated: true` when there were more). Limited for operators as above. Audited as `logs.export` |
| `GET/PUT /api/v1/audit/settings` `{"retention_days": 365}` | admin | How long the audit log is kept: 30 to 3660 days, or 0 to keep it forever (default 365). `GET` also gives `default_retention_days`, `min_retention_days` and `max_retention_days`. Keeping it for less time needs `"password"` (and `"code"`, with two-factor sign-in) unless you signed in within the last 10 minutes; without them the answer is 403 with `"password_required": true` |
| `GET/PUT /api/v1/history/settings` `{"retention_days": 0}` | admin | How long event history is kept (see [Live view and recording](#live-view-and-recording)): 0 follows the video (default), or 7 to 3660 days. `GET` also gives `kept_days` (what applies now), `default_retention_days`, `min_retention_days`, `max_retention_days` and `site_logs` (true: the [site logs](#site-logs)' server and device entries go with it; left out by servers before 0.22). A set time where it followed the video, or a shorter one, needs `"password"` (and `"code"`) unless you signed in within the last 10 minutes, like the audit log's; recorded as `settings.history`, and open admin apps get `history_settings.changed` |
| `GET /api/v1/system` | admin | Version, disk size and free space, the free space kept (`min_free`), and recordings by camera: bytes, oldest kept, and an estimate per day. With several recording disks, `disk` and `min_free` add up the disks that take recordings (two folders on one disk count once; left out while none of them can be read), `disks` lists every recording disk as `GET /api/v1/recording-disks` does (without `grant`), each camera has `records_on`, the disk each of its recorded streams records onto now (`{"hi": 2, "lo": 1}`), and `recordings_available` says whether recorded video can be served now. Every figure comes from the disks' last checks and counts, so a disk that does not answer can't hold the page up |
| `GET /api/v1/status` | viewer | Each stream's state (online, recording, viewers) under `streams`, whether the media server is `available` (installed) and `running` (answering), `checked_at`, when it last answered, and `stream_errors`: cameras the server can't record, because they give no usable RTSP stream (`camera_id`, `error`) |
| `GET /api/v1/health/overview` | operator | Everything wrong with the system in one answer: `status` (`ok`, `warning` or `critical`), `checked_at`, `problems`, and the state of the `cameras`, `storage`, `integrations`, `access_systems`, `media_server`, `certificate`, `last_backup_at`, `ai` and `server`. `storage` adds up the recording disks that take recordings, lists each disk in `disks` (`id`, `label`, `state`, `reason`, `state_since`, `total`, `free`, `reserve`, `recordings_bytes`, and `path` for admins) and counts the cameras that record nowhere in `not_recording`. For admins, a problem they can deal with from System health lists what they can do in `actions`, such as `accept_clock`. See [System health](#system-health) |
| `GET /api/v1/streaming`, `PUT /api/v1/streaming` `{"max_outbound_mbps", "max_streams_per_user", "max_viewers_per_stream"}` | admin | Live video limits; `GET` also shows the live load and how cameras are reached. See [Many viewers at once](#many-viewers-at-once) |
| `POST /api/v1/system/clock/accept` `{"password": "...", "code": "123456"}` | admin | The server's clock jumped ahead and the new time is right: deleting old recordings, paused since the jump, starts again at the next sweep (every 5 minutes), and deleting old event history and audit entries within the hour. Needs the admin's password again, and the code with two-factor sign-in, unless they signed in within the last 10 minutes: without them the answer is `403` with `password_required` and `two_factor_required`. `204` when done; `409` when deleting is not paused for the clock. Audited as `settings.clock_accept` |
| `GET /api/v1/system/log?lines=500&filter=onvif` | admin | The newest lines of the server's log, with the media server's: `lines` (default 500, at most 3000), and `filter` keeps lines containing that text, case ignored |
| `GET /api/v1/recording-disks` | admin | Every recording disk, and the `pool` they make together. Each disk has `id`, `label`, `path`, `mode` (`record`, or `drain` when it takes no new recordings), `state` (`ok`, `full`, `draining`, `offline`, `no_access` or `error`), `reason`, `state_since`, `detail`, `takes_recordings`, `first`, `fixed` (the service's `-recordings` names it), `network`, `fs_type`, `total` and `free` (null while it can't be read), `reserve` and `reserve_set` (the free space kept on it, and whether it has its own), `recordings_bytes`, `streams`, `cameras`, `oldest`, `newest`, `empty_by` (for a disk that takes no new recordings, when retention will have emptied it; null when a camera keeps its video until the disk needs the space), `unstable`, `barred_until`, `shares_space_with`, `checked_at`, `added_at`, `added_by`, `in_use`, `retired` (a folder recorded into before `-recordings` changed, which takes no recordings until an admin lets it), `offline_since`, `away` and `stopped` (cameras that prefer it and record on another disk, or nowhere), and `grant`, how to let the server write to a disk it can't. `pool` has `total`, `free` and `reserve` of the disks that take recordings (two folders on one disk count once), `recordings_bytes`, `per_day`, `days_held_estimate`, `retention_target_days`, `retention_met`, `taking`, `not_recording` and `full`. It reads only what the disks' last checks found, so a disk that does not answer can't hold it up. See [Recording disks](#recording-disks) |
| `GET /api/v1/recording-disks/volumes` | admin | The computer's disks and mounted network shares, to pick a folder on: `{"volumes": [...]}` with `path`, `label`, `total`, `free`, `fs_type`, `network`, `disk_id` (the recording disk on it, if any: one whose folder is on that very disk, not on another disk mounted below it that is not listed) and `mount_warning`: `desktop` (Linux mounted it for someone who signed in, under /media or /run/media), `macos_login` (under /Volumes, which macOS mounts only once someone logs in) or `network`, when it may be missing as the server starts. 503 when the disks did not answer in time |
| `GET /api/v1/recording-disks/{id}` | admin | One disk as in the list, with the `bookmarks` whose video is on it and the `incidents` that hold those bookmarks, so an admin sees what a removal would lose |
| `POST /api/v1/recording-disks` `{"path", "label", "reserve_gb", "adopt"}` | admin | Adds a folder as a recording disk. The folder is made if it is not there (its parent must be), marked with the `.amaxvms-recordings` file, and must be empty or a recordings folder; it can't be a system folder, a person's home folder itself, a hidden folder, a disk's mount point, the data folder, a link, inside or around another disk's folder, on the same disk as another recording disk, or (on Windows) on a mapped drive letter, which the service can't see. A folder holding another server's recordings is refused (409 `foreign`, with `server`) unless `adopt` is true, which takes them over. `201` with the disk when added; `202` when it is listed but the server's account can't make or mark the folder yet, with `grant` saying how to let it (the disk starts by itself once it can); `200` when the folder holds a listed disk that is not connected at its own folder (a drive letter or mount point that changed), which moves there. Refusals: 400 `bad_path` with `why` (`relative`, `control`, `link`, `hidden`, `system`, `home`, `mount_root` or `data_folder`); 422 `not_connected` (the parent folder is not there or did not answer within 5 seconds; `why` `mapped_drive` for a mapped drive); 409 `nested`, `same_disk`, `not_empty`, `foreign`, `already_added`, `belongs_to` or `fixed`, with `disk_id` where another disk is in the way. Asks for the admin's password again (see [Asking for the password again](#asking-for-the-password-again)). Audited as `recording_disk.add` (and `recording_disk.adopt` or `recording_disk.relocate`) |
| `PATCH /api/v1/recording-disks/{id}` `{"label", "mode", "reserve_gb", "use_found"}` | admin | Renames a disk, stops (`drain`) or resumes (`record`) its new recordings, sets the free space to keep on it in GB (`null` for the server's), or uses its folder as it is (`use_found`, for a disk whose marker file was lost). Streams on a disk set to `drain` move to other disks, and its recordings stay until retention deletes them; draining the only disk that takes recordings while cameras record is refused (409 `last_disk`). Letting a retired disk take recordings checks first that it is not on the same disk as another (409 `same_disk`). Keeping more free space and `use_found` need the admin's password again. Audited as `recording_disk.update` |
| `DELETE /api/v1/recording-disks/{id}` | admin | Takes a disk out of the list, after its streams have moved to other disks. Its files stay in its folder, but its recordings can't be played from the server afterwards. Refused for the folder the service's `-recordings` names (409 `fixed`) and for the only disk that takes recordings, or a disk that cameras still record onto because no other disk can take them (409 `last_disk`); removing the folder in use moves recording to another disk that takes recordings, from now on and after a restart. Needs the admin's password again when it holds recordings, a camera records onto it now, or it has not been counted yet; the disk is counted again first, so video recorded since its last count (every 5 minutes) counts. `200` with `id`, `label`, `path`, `recordings_bytes`, `oldest` and `newest` of what was left there. Audited as `recording_disk.remove`, with what was left |
| `GET /api/v1/remote`, `PUT /api/v1/remote` `{"address", "join_key", "clear_join_key", "enrol_code"}` | admin | Remote access: the relay `address`, `join_key_set`, `site_id`, `status` (with `pending` and `match` while the relay's owner hasn't approved the server) and any `error`, `default_relay`, and once set `pair_link` (the QR code's link) and `relay_admin`. `enrol_code` is a one-time code from the relay's admin page, used once and never saved. An empty `join_key` keeps the saved one for the relay it was typed for; another relay (or port) needs it again (400, in the audit log as `remote.update.refused`). See [Remote access](#remote-access) |
| `GET /api/v1/alarms?camera=1&after=...&before=...&before_id=812&unacked=true&priority_min=3&state=waiting&kind=fire,smoke&claimed=me&sort=priority&limit=200` | viewer | Alarm history (detections, motion, tamper, inputs), newest first (by start, then by id). To page back, send `before` as the oldest alarm's `started_at`, exactly as the server sent it, and `before_id` as its id: the next page starts with the alarms that started in that same millisecond with a lower id, so none is lost or repeated. `before` alone leaves that millisecond out, as older servers, which ignore `before_id`, always do. `priority_min` (1 to 4) keeps that priority and above. `state` is `waiting` (everything not acknowledged that isn't snoozed, in hand or not; motion and detections, which need no acknowledgement, are listed too, so pick kinds with `kind` for a queue), `in_hand`, `snoozed`, `acknowledged` or `resolved`. `kind` is a list separated by commas. `claimed` keeps alarms by who has them, as `claimed_by` says now: `me` (you took it with "I'm on it", or it was forwarded to you; usernames match whatever their case), `others` (someone else has it) or `none` (nobody has it); anything else is a 400. A claim stays with an alarm once it is acknowledged, so `claimed=me` with no `state` is your own history. `claimed=me` and `claimed=others` read an index of the alarms someone has, so paging through them stays quick however much unclaimed motion is kept. Older servers ignore `claimed`, so apps filter what comes back too. `sort=priority` puts the most urgent first, then the newest. Each alarm has its `priority` (1 low to 4 critical) and `state`, and, when they apply, `claimed_by`, `forwarded_to`, `acked_at`, `acked_by`, `resolved_at`, `resolved_by`, `disposition`, `snoozed_until`, `snoozed_by`, `escalated_at` and `escalations`. Every alarm also has `has_picture`, true once its [event picture](#event-pictures) is saved, and `auto_acknowledged`, true when the server acknowledged it as it started (`acked_by` is then `Automatic`). See [Alarm handling](#alarm-handling) |
| `GET /api/v1/alarms/names?camera=1&after=...&before=...` | viewer | Each kind and source of alarm on the cameras you can see, once, such as the person alarms a camera's own "Day activity" rule raises: `{"names": [{"kind": "person", "source": "Day activity", "camera_ids": [1, 4], "count": 37, "origin": "camera"}]}`. Most alarms first, up to 500. `source` is empty for alarms that name none; `camera_ids` leaves out 0, so alarms with no camera have none. `origin` says what raised them: `camera` (what the camera itself detects and sends: motion, tamper, inputs and its own analytics), `server` (the server's own motion, object detection and analytics rules), `rule`, `manual`, `point` (an integration point, such as a tamper contact linked to the camera), `door` or `other`; it is worked out from the kind, the source and the points as they are now, so alarms from a tamper point since renamed or deleted count as the camera's. The same kind and source from two origins are listed apart. `camera` keeps to one camera. `after` and `before` (RFC 3339) bound when the alarms started, at most 90 days apart (400 beyond); `after` is 30 days before `before` (or now) when left out. The app lists a camera's own events with it, and offers its names as a rule's "Only from" sources. Servers 0.19 and 0.20 answer 400 `invalid alarm id` (they read `names` as an alarm id); older ones answer 404 |
| `GET /api/v1/alarms/{id}` | viewer | One alarm with its `history` (every entry: `at`, `by`, `action`, `text` and `detail`), its `notes` (the entries with text) and the response `plan` of the rule that raised it |
| `GET /api/v1/alarms/{id}/picture` | viewer | The alarm's [event picture](#event-pictures) (JPEG, about 320 pixels wide), with `Cache-Control: private, max-age=86400`, `Last-Modified` and `X-Taken-At` (when it was taken, RFC 3339). 404 when the alarm has none, or is on a camera you can't see |
| `POST /api/v1/alarms/{id}/ack` `{"note"}` | operator | Acknowledge an alarm, with an optional note |
| `POST /api/v1/alarms/ack` `{"ids": [1, 2, 3], "note"}` | operator | Acknowledge up to 200 alarms at once, with one optional note. Answers `{"acknowledged": [1, 3], "skipped": [2]}`: alarms you can't see, missing ones and ones already acknowledged are skipped |
| `POST /api/v1/alarms/{id}/claim` `{"release": false}` | operator | Say you are dealing with an alarm, or with `{"release": true}` let it go |
| `POST /api/v1/alarms/{id}/notes` `{"text"}` | operator | Add a note, up to 2000 characters |
| `POST /api/v1/alarms/{id}/resolve` `{"disposition": "false_environment", "note": "Fox on the fence"}` | operator | Close the handling of an alarm with an outcome from the alarm settings and an optional note. It acknowledges the alarm too if nobody had |
| `POST /api/v1/alarms/{id}/snooze` `{"minutes": 15, "note"}` | operator | Hide an unacknowledged alarm from the waiting queue for 1 to 480 minutes; it comes back by itself. `{"minutes": 0}` brings it back now |
| `GET /api/v1/alarms/{id}/forward` | operator | Who the alarm can be forwarded to: `{"users": [{"username", "role"}]}`, the enabled operators and admins, other than you, who can see its camera |
| `POST /api/v1/alarms/{id}/forward` `{"to": "alex", "note"}` | operator | Pass an unacknowledged alarm to another operator or admin who can see its camera. It is claimed for them |
| `GET /api/v1/alarm-settings` | viewer | How alarms are handled: `priorities` (an admin's priority for a kind, 1 to 4), `dispositions` (the outcomes: `code` and `label`), `require_disposition`, `escalation` (minutes by priority `"1"` to `"4"`, 0 for never) and `auto_acknowledge` (the kinds the server acknowledges as they start, sorted, `[]` for none), with the built-in `default_priorities` and `fallback_priority` |
| `PUT /api/v1/alarm-settings` | admin | Change the alarm settings. Fields left out keep their defaults, except `auto_acknowledge`, which stays as it is when left out or `null`, so saving from an app that doesn't know it changes nothing there; `[]` empties it. `auto_acknowledge` takes up to 100 kinds of 1 to 64 characters; 400 for motion or a detection, which need no acknowledging, or a kind listed twice |
| `GET /api/v1/bookmarks?camera=1&after=...&before=...&q=van&limit=200` | viewer | Bookmarks on recordings, newest first; `q` searches the notes |
| `POST /api/v1/bookmarks` | operator | Bookmark a moment or a stretch: `{"camera_id":1,"start":"...","end":"...","note":"Van at the gate"}` (`end` optional, note up to 500 characters) |
| `DELETE /api/v1/bookmarks/{id}` | operator | Remove a bookmark; operators only their own, admins any. 409 while an incident holds it. Someone else's asks for your password again, in the headers |
| `GET /api/v1/incidents?status=open&q=fence&limit=200` | viewer | Incidents, the most recently changed first: `id`, `title`, `status` (`open` or `closed`), `priority` (1 to 4), `owner`, `created_by`, `created_at`, `updated_at`, `closed_at`, `closed_by`, `summary`, `outcome` and `item_count`. `q` searches the title, summary and outcome (`12` or `#12` also finds incident 12). See [Incidents](#incidents) |
| `POST /api/v1/incidents` `{"title", "priority", "summary", "alarm_ids": [12, 13]}` | operator | Open an incident, with you as its owner and up to 200 alarms in it. Left out, the priority is the most urgent alarm's (normal with none). Answers 201 with the incident and its `items` |
| `GET /api/v1/incidents/{id}` | viewer | One incident with its `items`, oldest first: each has `type` (`alarm`, `bookmark`, `export`, `clip` or `note`), `camera_id`, `camera_name`, `at`, `end_at`, `text`, `added_by`, `added_at`, `bookmark_id`, and the `alarm` (with its notes and outcome), `bookmark` or `export` (with its `sha256`) it refers to |
| `PATCH /api/v1/incidents/{id}` `{"title", "priority", "summary", "owner", "status", "outcome"}` | operator | Change an incident. The owner must be an enabled operator or admin who can see it. `{"status": "closed", "outcome": "..."}` closes it (an outcome of 1 to 2000 characters is needed); a closed incident can only be opened again, with `{"status": "open"}`, by its owner or an admin (403 for anyone else) |
| `POST /api/v1/incidents/{id}/items` | operator | Add to an open incident: `{"type": "alarm", "ref_id": 12}`, `{"type": "bookmark", "ref_id": 3}`, `{"type": "export", "sha256": "..."}`, `{"type": "clip", "camera_id": 2, "at": "...", "end_at": "..."}` (up to 24 hours) or `{"type": "note", "text": "..."}`, each with an optional `text`. 409 for an alarm, bookmark or export already in it |
| `DELETE /api/v1/incidents/{id}/items/{item}` | operator | Take an item out of an open incident: only whoever added it, or an admin (403 for anyone else). An alarm or clip someone else added asks for your password again, in the headers |
| `DELETE /api/v1/incidents/{id}` | admin | Delete an incident, with the bookmarks it made. When it holds alarms or clips, asks for your password again, in the headers |
| `GET /api/v1/incidents/{id}/report` | operator | A printable report of the incident as one HTML file (audited) |
| `GET /api/v1/reports/alarms?after=...&before=...&camera=3&group=Head%20office` | operator | Alarm figures for a range (RFC 3339 times; the last 7 days when left out, at most 366 days), for one camera, a group (with its subgroups) or every camera you can see: `totals` (`alarms`, `acknowledged`, `resolved`, `escalated`, `waiting`, `false_alarms`), `by_priority`, `by_kind`, `by_disposition`, `false_alarm_rate`, `by_day`, `by_hour`, `top_cameras`, `time_to_ack` and `time_to_resolve` (median and 90th percentile, overall and by priority), `operators`, `alarm_rate` and `truncated`. See [Reports](#reports) |
| `GET /api/v1/reports/alarms.csv?after=...&before=...&camera=3&group=...` | operator | The same alarms as CSV, one row each, newest first (audited as `report.alarms.export`). `X-Truncated: true` when the range held more than 200,000 |
| `GET /api/v1/cameras/{id}/export?start=...&end=...&stream=hi&partial=1` | operator | Download a recorded clip (fragmented MP4, up to 2 hours). The server reads the recordings itself, wherever they were recorded. It joins breaks of up to 10 seconds in them, such as a camera's recorder starting again; a longer break, a change of video settings or a recording that can't be read ends the clip there. The answer ends with these trailers: `Amax-Sha256` and `Amax-Bytes`, to check the file against; `Amax-Clip-Start` and `Amax-Clip-End`, the time the file really covers (RFC 3339, UTC); and `Amax-Gaps`, the stretches between those two that it has no video for, plus any time asked for that may be on a recording disk that is not connected, as comma-separated `<from>/<to>` pairs (empty when none). Time asked for before the clip's start or after its end that simply has no recording is not among the gaps: compare the clip's start and end with the time asked for. A time that starts in a break, such as while the camera was off, gives a clip that starts at the first recording after it. `Amax-Gaps` lists at most 40, so the trailers fit in 4 KB; a clip with more is followed by `Amax-Gaps-More` with how many more, and its export record lists them all. When part of the time may be on a recording disk that is not connected, the answer is 409 with `code` `disk_unavailable` and `disks` (`id`, `label`, and `from` and `to` for the part of the time each is known to hold); `partial=1` exports what can be read, and the time left out is among the gaps; the clip then runs on across time such a disk may hold when the break between the recordings either side, outside that time, is 10 seconds or less, as the camera recorded onto that disk meanwhile. 404 when nothing was recorded in the time, or none of it can be read. The export is written to the audit log and the exports log. If the app goes away part way, or stops taking the file for 30 seconds while keeping the connection open (for example a phone app put in the background), the transfer is broken off, not ended, so a cut file is never taken for a whole one (`export.incomplete` in the audit log). That way a stalled export doesn't keep recording files open, which would stop them being deleted to free up space |
| `GET /api/v1/exports/verify?sha256=...` | operator | Says whether this server exported a file with this SHA-256, and which clip, by whom and when. Each match has `start` and `end`, the time the file covers, `asked_start` and `asked_end`, the time asked for, and `gaps` (`from` and `to`). An export made by 0.19.1 or earlier reads as having asked for what it covers, with no gaps. In the app: account menu, **Check an exported clip** (the file is hashed on the device, not uploaded) |
| `GET /api/v1/cameras/{id}/ptz` | operator | `{"supported": true, "presets": [{"token","name"}]}` for a camera with ONVIF pan, tilt or zoom; `{"supported": false}` otherwise |
| `POST /api/v1/cameras/{id}/ptz/move` `{"pan","tilt","zoom"}` | operator | Move at speeds from -1 to 1 (right, up and zoom in are positive). The camera stops by itself a second after the last move, so send it again while moving. Audited once a minute per user and camera |
| `POST /api/v1/cameras/{id}/ptz/stop`, `POST /api/v1/cameras/{id}/ptz/preset` `{"token"}` | operator | Stop, or go to a preset (audited) |
| `POST /api/v1/cameras/{id}/ptz/point` `{"x","y","w","h","out","aspect"}` | operator | Click to point: turn the camera to a spot on its picture (`x`, `y` from the top left, 0 to 1), or with a box (`w`, `h`) zoom so the box fills the view; `out` zooms out instead. Uses the camera's ONVIF moves in field-of-view units when it has them, Hikvision 3D positioning on Hikvision cameras that offer it, else an estimate from its zoom position. Answers `{"method","exact"}`; audited like moves |
| `GET /api/v1/cameras/{id}/talk` | operator | Whether operators can talk through the camera's speaker: `{"supported","codec","talking"}` (`talking` names who is talking now), or `{"supported":false,"error"}`. The camera's answer is remembered for 10 minutes |
| `GET /api/v1/cameras/{id}/talk/live?rate=16000` (WebSocket) | operator | Talk through the camera's speaker. The app sends its microphone as binary messages of 16-bit little-endian mono PCM at `rate` Hz (8000, 16000, 24000, 32000 or 48000); the server takes it down to 8 kHz G.711 and sends it to the camera over its ONVIF audio backchannel (RTSP with `Require: www.onvif.org/ver20/backchannel`, RTP interleaved on the RTSP connection). The server sends `{"state":"open","codec"}` once the speaker is open and `{"state":"ended","error"}` before closing; a text message `stop` ends it. One operator per camera at a time; it ends after 10 minutes or 10 s without sound. Audited as `camera.talk` |
| `GET /api/v1/maps`, `GET /api/v1/maps/{id}` | viewer | Site maps: name, plan size, and a layout of camera markers (position and direction as fractions of the plan), drawings (lines, arrows, rectangles, circles, zones, labels) and icons (`devices`: a symbol such as `smoke` or `fire_exit`, a label and size, an optional `point_id` or `door_id` whose state it shows, and the `cameras` it opens) |
| `GET /api/v1/maps/{id}/image` | viewer | The map's floor plan (PNG or JPEG) |
| `POST /api/v1/maps` `{"name"}`, `PUT /api/v1/maps/{id}` `{"name","layout"}`, `DELETE /api/v1/maps/{id}` | admin | Create, change or delete a site map |
| `PUT /api/v1/maps/{id}/image` | admin | Upload the floor plan as the raw PNG or JPEG body, or an ASCII DXF drawing (drawn into a PNG by the server: lines, polylines, circles, arcs, text and blocks), up to 15 MB. A drawing that would take too long to draw, such as blocks inserted inside each other millions of times over, gets 400 "the drawing is too complex"; past 50,000 labels, or past about a second's work drawing labels, the rest are left out. The server draws one DXF plan at a time, and gives each at most a minute, waiting included: one still waiting then gets 503 "another plan is being drawn", and one still being drawn gets 400 "the drawing is too complex". At most three DXF uploads are held at once, the one being drawn and two waiting; another gets 503 "other plans are being drawn" with `Retry-After: 60` as soon as the start of its file shows a DXF, before the rest is read. It stops drawing when the upload is cancelled. The app draws PDF plans itself and sends the first page as a PNG |
| `GET /api/v1/events` | viewer | Live events as Server-Sent Events. Viewers get camera, recording, media server, alarm, incident, bookmark, map, door, point and taught class events, and rules' popups, sounds and views; operators also get health events; admins also get the rest, such as security, storage, rule and settings events (see [Events and webhooks](#events-and-webhooks)) |
| `GET /api/v1/webhooks`, `POST /api/v1/webhooks` | admin | List or add webhooks: `{"url", "events": ["camera.*"]}`. The signing secret is in the create response only. Each has `last_success_at`, `last_failure_at`, `last_error`, `pending` and `failed` |
| `PATCH /api/v1/webhooks/{id}` | admin | `{"enabled": false}` pauses a webhook and drops the events waiting for it |
| `DELETE /api/v1/webhooks/{id}` | admin | Remove a webhook |
| `POST /api/v1/webhooks/{id}/test` | admin | Send a `webhook.test` event now and report the result |
| `GET /api/v1/rules`, `POST /api/v1/rules`, `PUT /api/v1/rules/{id}`, `DELETE /api/v1/rules/{id}` | admin | List, add, change or delete rules: `name`, `description`, `enabled`, `when`, `actions`, `cooldown` and the response `plan`. See [Rules](#rules) |
| `GET /api/v1/buttons` | viewer | The rule buttons you may press. See [Rules: buttons, times and actions](#rules-buttons-times-and-actions) |
| `POST /api/v1/buttons/{id}/press` `{"camera_id"}` | operator | Run a button's rule, for the tile it was pressed on (optional; one of the button's cameras) |
| `GET /api/v1/mail`, `PUT /api/v1/mail` | admin | The email server: `host`, `port`, `security`, `username`, `from`, and `password`, which is never sent back (`password_set` says there is one; `clear_password` removes it). An empty `password` keeps the saved one for the server it was typed for; another `host`, `port` or `security` needs it again (400, in the audit log as `mail.update.refused`) |
| `POST /api/v1/mail/test` `{"to"}` | admin | Send a test email with the saved settings: `{"ok"}`, with `error` when it failed |
| `GET /api/v1/email-groups`, `PUT /api/v1/email-groups` `{"groups": [{"name", "to"}]}` | admin | Email groups rules can send to; `PUT` replaces them all |
| `GET /api/v1/recording-templates`, `PUT /api/v1/recording-templates` `{"templates": [{"id", "name", "windows"}], "reassign": {"Office hours": "Nights"}}` | admin | Recording schedules cameras can share; `PUT` replaces them all and applies them to the cameras that use them. Send a schedule's `id` back to rename it: its cameras follow the new name. Removing a schedule that cameras use is refused (409, naming them) unless `reassign` says where they go: another schedule, or `""` for each camera's own. The answer lists the cameras `moved`; each gets a `camera.changed` event and is named in the audit log. When a camera would record at fewer times of the week, asks for your password again, in the headers |
| `GET /api/v1/access/systems`, `POST /api/v1/access/systems` | admin | List or add access control systems. See [Access control](#access-control) |
| `POST /api/v1/access/systems/test` | admin | Connect to a system once, without saving, and show the doors found |
| `PATCH /api/v1/access/systems/{id}`, `DELETE /api/v1/access/systems/{id}` | admin | Change a system (`name`, `address`, `username`, `password`, `client_id`, `disabled`, `silent_minutes`, `trust_new_certificate`) or remove it |
| `POST /api/v1/access/systems/{id}/token` | admin | A new token for a system that sends events, replacing the old one (shown once); 409 for a system the server connects to |
| `POST /api/v1/access/events` | none | An event from an access control system, signed in with `Authorization: Bearer acs_...`: `{"door", "door_name", "event", "person", "credential", "at"}`; `{"heartbeat": true}` says it is there with nothing to report (204). See [Wrong tokens](#wrong-tokens) |
| `GET /api/v1/doors` | viewer | The doors you can see, each with its last event |
| `GET /api/v1/doors/events?door=1&kind=forced&person=...&after=...&before=...&limit=100` | viewer | Door events, newest first; `kind` can be given more than once. Each has `door_name`, the door's name when it happened; a deleted door's events stay with `door_id` 0 (shown to users who see every camera) |
| `PATCH /api/v1/doors/{id}` `{"name", "cameras", "unlock_url"}` | admin | Rename a door, link it to cameras, or set its unlock address (stored encrypted and never shown) |
| `DELETE /api/v1/doors/{id}` | admin | Remove a door |
| `POST /api/v1/doors/{id}/unlock` | operator | Open a door through its access control system; recorded with who did it. 409 for a door with no unlock address |
| `GET /api/v1/integrations`, `POST /api/v1/integrations` | admin | List or add integrations: `type` (`serial`, `mqtt` or `http`), `name`, `enabled` and `config`; an HTTP integration's `token` is in the answer once. See [Integrations](#integrations) |
| `GET /api/v1/integrations/presets` | admin | Starting settings, such as fire panel line patterns |
| `POST /api/v1/integrations/test-line` `{"patterns", "kind", "line"}` | admin | What the patterns make of one panel line: `{"matched": false}`, or `{"matched": true}` with the `point`, `state` and `kind` it found (or `"reset": true`) |
| `PUT /api/v1/integrations/{id}`, `DELETE /api/v1/integrations/{id}` | admin | Change an integration (`clear_password` removes a saved password) or remove it. An empty password keeps the saved one for the broker it was typed for; another `address`, or turning `tls` off, needs it again (400, in the audit log as `integration.update.refused`) |
| `POST /api/v1/integrations/{id}/token` | admin | A new token for an HTTP integration, replacing the old one (shown once) |
| `GET /api/v1/points` | viewer | The points you can see (those linked to your cameras), with `state`, `kind`, `cameras` and when each changed |
| `PUT /api/v1/points/{id}` `{"name", "kind", "cameras"}` | admin | Name a point, say what it is and link it to cameras |
| `DELETE /api/v1/points/{id}` | admin | Remove a point |
| `POST /api/v1/points/events` | none | A point change from another system, signed in with `Authorization: Bearer int_...`: `{"point", "state", "text", "kind"}`, or `{"reset": true}`. See [Wrong tokens](#wrong-tokens) |
| `GET /api/v1/data?q=...&source=...&camera=...&after=...&before=...&before_id=...&limit=100` | viewer | Search external data, newest first (only records of cameras you can see). See [External data](#external-data) |
| `GET /api/v1/data/sources` | viewer | The systems that send data (`id`, `name`), for the search filter |
| `POST /api/v1/data` | none | A record from another system, signed in with its HTTP integration's `Authorization: Bearer int_...`: `{"text", "fields", "camera" or "cameras", "at"}`. See [Wrong tokens](#wrong-tokens) |

Camera passwords are stored encrypted (AES-GCM) in `data/amaxvms.db`, with the key in `data/secret.key`. Back up both together. A server that finds `amaxvms.db` with cameras or users in it but no `secret.key` beside it stops with a message, rather than make a new key that can't read the passwords: put the key back (or restore a settings backup), or move `amaxvms.db` away to start afresh. If one camera's password still can't be read, the other cameras carry on and that camera is marked to have its password entered again.

### Camera notes

- **Avigilon H3A:** ONVIF must be enabled with an ONVIF user created in the camera's web page. It supports ONVIF Profile S with H.264 and MJPEG.
- **Axis:** add an ONVIF user under System > Accounts > ONVIF accounts. Profile T cameras such as the P3268-LVE also offer H.265.
- Camera clocks are kept on the server's time automatically: see [Camera clocks](#camera-clocks).

### Devices table

**Server settings › Devices** lists every camera as a device: name, address, model, MAC address, status and security. The server keeps each camera's MAC address and ports in its database (table `camera_devices`), read over ONVIF when the camera is added or replaced and again every hour (4 cameras at a time, the first round a minute after the server starts), so opening the table asks no camera anything. A read that fails keeps what the last good one read and records why (`check_error`). A camera just added or replaced is read before any the hourly round is still waiting on, and one replaced while it was being read is read again straight after: what was read from the old device is not saved. Cameras added before this table show no MAC address until their first read. Status comes from the media server: **Connected** when it gets the camera's main stream, **Not present** when it doesn't; without a media server that answers, from the last read when it is under two hours old, else **Not checked**. Removing a camera removes what was read from it. See `GET /api/v1/devices` and `POST /api/v1/devices/initialise` under [API](#api).

### Turning the picture

A camera mounted on its side, or upside down, can turn its picture in two ways.

**On the camera, over ONVIF** (`PUT .../settings/orientation`). The camera then streams and records the picture turned. The settings' `lens` says what it offers:

- `rotate` (`OFF`, `ON` or `AUTO`) and `degree`, how far it is turned now; `rotate_modes` and `degrees`, what it offers. `degrees` is sorted, each 1 to 359. A camera that offers `ON` without a list of angles turns its picture half way round, as ONVIF says, so it offers `[180]`; one turned `ON` without an angle shows `degree` 180.
- `rotate_reboot` is true when the camera restarts to turn its picture, so its video stops while it starts again.
- `rotate_problem` is empty when rotation is offered. Otherwise it says why not in a sentence, such as "The camera does not offer rotation over ONVIF." or "Could not read the camera's rotation: the camera did not answer in time." The rest of the lens is still read. A camera that can't be read at all, such as one that can't be reached, still has a `lens`, with nothing offered and `rotate_problem` saying why.

The server asks the camera's Media service first and, when that offers no rotation, its Media2 service, which some cameras use for it alone; it changes the rotation through the one that offered it. It reads a list of angles given either way cameras give it: one number to each `Items`, as ONVIF has it, or all in one. A camera with several video source configurations has the one its first video profile (normally the main stream) uses turned; the other sensors of a multi-sensor camera are left as they are. The rest of that configuration, such as its lens description and scene orientation, is sent back as the camera gave it. A turn by 90 or 270 degrees changes the shape of the picture, and nothing on the server needs restarting for it. The server reads the camera's stream sizes again, and saves them when they changed, because the apps place privacy covers, detection boxes and click to centre by them: at once, or, for a camera that restarts to turn, once it is back (it tries for about 5 minutes). Open apps then get `camera.changed` with `"what": "rotation"`. Privacy zones, and motion and AI zones and lines, stay where they were drawn on the picture: a turn on the camera doesn't move them, so check them, and draw them again where needed, after turning it. A camera that restarts its stream to turn, as many do, is picked up again and starts a new recording file. One that changes the picture in its running stream carries on in the same recording file until the next one starts, at most 10 minutes later (1 minute for cameras that record on events).

Some makes, such as Axis and i-PRO, keep the rotation set in the camera's own web page apart from the ONVIF one. The app shows and changes the ONVIF setting, so a picture turned in the web page may show here as not turned. Turn it in one place only.

**In the apps** (`PUT /api/v1/cameras/{id}/turn`), for a camera that can't turn its picture itself, or not by the angle needed, such as one that turns only upside down. The camera's `turn` (0, 90, 180 or 270 degrees clockwise) tells every app how to show its video. Recordings and exports stay as the camera sends them.

In the app, both are under Camera settings > **Image and rotation** > **Rotation**, which the **General** tab links to. It offers the camera's own angles, and **Auto** when the camera has it, and asks before a change that restarts the camera. When the camera can't turn its picture, or its settings can't be read, it says why and offers **Turn in the app** instead. It offers **Turn in the app** as well when the camera can't turn its picture both 90° and 270°, such as one that offers only 180°. When the camera has privacy zones, or motion and AI zones or rules, the section says they don't turn with the picture and to check them after turning it. A server from 0.19.1 or before can't turn pictures in the app, and the section says so. The app turns live video, playback and object pictures in Search, and what it draws or sends from them (detection boxes, click to centre, the pan and tilt buttons) turns with the picture. The zone, line and privacy editors show the picture as the camera sends it. See the [app's README](client/README.md).

### Camera clocks

The server keeps every camera's clock on its own, so recordings, events and the time printed on the picture agree. It checks each camera a few seconds after it is added and then every hour (Settings > Setup > **Camera clocks**):

- **Automatic** (default): the server answers NTP on UDP port 123 and points each camera at itself (ONVIF `SetNTP`, then `SetSystemDateAndTime` with type NTP). A camera that is out by more than the allowed drift is set at once first. A camera that refuses NTP, or still drifts 15 minutes after being given it (its NTP blocked by a firewall, say), has its clock set directly instead and NTP is tried again a day later. If another time service already has port 123 (Windows Time acting as a server, chrony, ntpd), the server uses that service's answers instead of its own.
- **Set directly**: the server sets the camera's clock by ONVIF `SetSystemDateAndTime` (Manual) whenever it is out by more than the allowed drift (default 2 s), timed so it lands on the whole second.
- **Measure only**: nothing is changed; the page shows how far each camera is out.
- **Give cameras the server's time zone** (default on) also sends the server's zone as a POSIX TZ string (for example `GMT0BST,M3.5.0/1,M10.5.0`), so the time on the picture is local time with summer time.
- Each camera has a switch to leave its clock alone; it is still measured. The ONVIF user must be an administrator on the camera to change its clock.
- Corrections are logged and sent as `camera.clock_set` events (webhooks get them).
- `-ntp-listen` changes the NTP address (default `:123`; empty turns the server's own NTP off). Linux services already have the right to use port 123; on Windows the installer's firewall rule for `amaxvms.exe` covers it. Keep the server computer's own clock set from the internet.

| Endpoint | Role | Does |
|---|---|---|
| `GET /api/v1/clocks` | admin | Settings, the server's time, zone and NTP status, and every camera's last offset |
| `PUT /api/v1/clocks` | admin | Change the settings (`mode` auto/direct/off, `interval_minutes`, `max_drift_seconds`, `set_time_zone`) |
| `POST /api/v1/clocks/sync` | admin | Check and correct every camera now |
| `PUT /api/v1/cameras/{id}/clock` | admin | `{"sync": false}` leaves one camera's clock alone |
| `POST /api/v1/cameras/{id}/clock/sync` | admin | Check and correct one camera now |

### Settings backups

A settings backup holds the cameras, users, rules, site maps, doors, integrations and every other setting, the key that encrypts the camera passwords, and the server's TLS certificate, so apps keep trusting a replacement server. It carries the alarm, door and external data history, the incidents and the audit log too. Recordings, the people and vehicles saved for the footage search, alarms' [event pictures](#event-pictures), the site log's server and device events and the health problems raised now are not in it. It is encrypted with a passphrase you choose (AES-256-GCM, with the key made from the passphrase by PBKDF2-SHA256). Make one in the app (**Server settings › Backup**) or the Admin Tool.

The file holds every camera password, so the server needs your password again (and your authenticator code, with two-factor sign-in) unless you signed in within the last 10 minutes: a stolen session token alone can't take a backup (see [Asking for the password again](#asking-for-the-password-again)). If it says it needs your password, sign out and in again. A backup that would be bigger than the 256 MB a restore takes (many training pictures or large site map plans) is refused when you make it, with its size, rather than fail when it is needed.

Restoring finishes when the server next starts. It puts back the backup's settings: the cameras, users and their passwords, rules, site maps, doors and access systems, integrations, webhooks and every other setting, with the camera password key and the TLS certificate. What happened on the server stays as the server has it, so undoing a bad change doesn't undo the evidence recorded since the backup:

- **Kept from the server:** alarms with their notes and event pictures, incidents and their items, bookmarks, export records (so **Check an exported clip** still finds them), door events, external data, on-demand recording, the people and vehicles saved for the footage search, the site log's server and device events (all of the server's own; the backup has none), and the audit log. The backup adds only what the server doesn't have (from before, or from another server). What the server deleted since the backup stays deleted. Where both have a different one with the same number, the backup's gets a new number. A number the server used is never used again, so "incident 7" in the audit log stays that incident.
- **Also kept:** where the server had read each access system's events up to (so none are recorded twice), when it last heard from each system and integration, the state of each input point, the webhook messages waiting to be sent, the camera outputs waiting to be switched off, when the settings were last backed up, each user's last two-factor code (so it can't be given again), and the server's recording disks: which disks it records on, which disk each camera records on, and the recordings of an earlier install it took over. These describe the server computer's own disks, so a backup doesn't carry them.
- **Recordings** stay. A camera that records on motion or detections, and whose recording mode the restore changes (or that the server didn't have), keeps the video recorded before the restore, as the earlier mode left it.
- **Sessions** all end, so everyone signs in again: the backup's users and passwords are back, and a session ended since the backup must not work again.

The files it replaces stay in a `before-restore-<time>` folder in the data directory. The audit log gets a `settings.restored` entry naming who restored it (`server computer` from the Admin Tool) and how many audit entries, alarms, incidents, bookmarks and exports it kept. So a restore can't wind the log back. If the server's history can't be carried over (a damaged database, or a full disk), the restore is not applied: the server starts with its own settings, logs why, adds `settings.restore_failed` to the audit log and moves the backup's files to a `restore-failed-<time>` folder. Restore again once the cause is fixed.

Up to v0.19.0 a restore replaced all of this with the backup's, and brought back the sessions in it. Backups from v0.18 and v0.19.0 restore as before; only what is kept is new.

## Live view and recording

Live view and recording run in [MediaMTX](https://github.com/bluenviron/mediamtx) (MIT licence), which release downloads include beside `amaxvms`. When building from source, put the `mediamtx` binary next to `amaxvms`, on the PATH, or pass `-mediamtx /path/to/mediamtx`. Without MediaMTX the server still runs: there is no live video and nothing new is recorded (System health says "Live video and recording are off"), but the recordings already made still play and export, as the server serves recorded video itself (see below). Retention, the free-space guard and the check for recordings that can't be played run whether or not MediaMTX is installed.

The server writes MediaMTX's configuration from the camera list, so it never needs editing by hand. For each camera it pulls up to two streams once: the largest as `cam<ID>_hi`, and the smallest as `cam<ID>_lo` when the camera has another (Motion JPEG is skipped when there is anything else). Both are recorded in 10-minute fragmented MP4 files under `data/recordings`, kept for 30 days (`-retention-days`) unless the camera has its own setting. When `hi` is H.265, which WebRTC live video can't play on every device, the best other H.264 stream is also offered as `cam<ID>_web`: pulled only while someone watches it, and not recorded.

**Adaptive Stream**: the app shows `lo` in tiles small enough for it to look sharp, and switches a tile to `hi` (or `web`) when it is enlarged. A tile double-clicked to fill the view (or enlarged with Z) always plays `hi` (or `web`); its small stream plays on over it for a few seconds while that connects, so the picture doesn't go black.

**Layouts**: a view's tiles can be different sizes. In the app, the layout button on Live lists your layouts, and **Edit layouts…** at the bottom of its menu changes them: add, remove and order layouts, set up to 8 columns and rows, and click a solid line between two tiles to join them or a dotted line inside a tile to split it. A join also takes in any tile that would stick out, so every tile stays a rectangle; pointing at the line first shades every tile the click takes in and says how many. Dragging across tiles and choosing **Join tiles** joins several at once, and each tile's numbered button has the same choices for the keyboard and screen readers. **OK** saves the list and puts the layout you selected or changed in the open view. In a short window or with large text the dialog scrolls, keeping the drawing big enough to use. The list is kept on the device, for every server; see the [app's README](client/README.md).

Every media listener uses the server's TLS certificate, and nobody can publish streams into it. The server checks every viewer: MediaMTX asks it about live video, and the server answers requests for recorded video itself (see below). So log in with **your username and your session token as the password** (or `Authorization: Bearer <token>`). Then:

| Use | URL |
| --- | --- |
| Live, WebRTC | `https://<server>:8889/cam1_lo` (browser player) or `/cam1_lo/whep` |
| Live, HLS | `https://<server>:8888/cam1_hi/index.m3u8` |
| Live, RTSPS | `rtsps://<server>:8322/cam1_hi` |
| Recordings list | `https://<server>:9996/list?path=cam1_hi` |
| Recorded clip | `https://<server>:9996/get?path=cam1_hi&start=2026-12-10T09:00:00Z&duration=60` |

Viewers can fetch at most 30 minutes of recording in one request (the app plays shorter clips); operators and admins can fetch more, and export.

**Recorded video is served by the Amax VMS server itself** on port 9996, not by MediaMTX, whose own playback server is switched off. It answers the same `/list` and `/get` requests as the playback server of MediaMTX v1.22.1, with the same JSON and error messages, so the app and scripts written for it work as before. Export reads the recordings through the same service inside the server, not over port 9996. It runs whether or not MediaMTX is installed or running, so recordings play and export while MediaMTX restarts or is missing, and remote access reaches it through the relay either way. The differences: a camera's folder that isn't there answers 404 (`no recording segments found`), where MediaMTX answered 400; when a recording disk that may hold the recordings is not connected or does not answer at its last check (every 10 seconds), or its folder can't be read or stops answering for 5 seconds while the request reads it, the answer to `/list` or `/get` has an `Amax-Unavailable` header naming that recording disk by number, such as `1`. That is so on any answer, a 200 as well as a 404: a 200 with the header lists or plays what the other disks hold, and is missing what the disk named may hold, so a script should check for the header on every answer, not only on a 404. Recordings are looked for on the disk in use and on every other recording disk that can be read, unless its last count (every 5 minutes) found none of that camera's recordings from around the time asked. The disk in use is named when it can't be read and may hold some of the time asked (from that camera's oldest recording its last count found, or, when it found none, from that count on), as is another disk whose last count found recordings of the time asked; another disk that has never been counted is named only when it is the disk a stream of that camera prefers and the stream moved off it (so it recorded there before the disk failed), for the time up to the move; otherwise it is not, as it may be an old folder retired for good, and naming it would make every export ask for the rest of the time until an admin removes it. The header also gives the time that disk may hold, such as `2;from=2026-12-10T10:00:10Z;to=2026-12-10T10:03:20Z` (several disks are separated by commas). The app hatches that time red on Playback's timeline as **Disk not connected**, and export offers to save the rest; older apps show that time as having nothing recorded. A recording file that can't be opened or read is left out instead of failing the whole list with 500, and the `Amax-Skipped` header says how many were left out (one that can't be opened or read is also listed in System health, as "Some recordings can't be read"). Recordings named without a time zone, recorded by v0.16 or earlier, are listed too, in the server's local time. The `Server` header is `amaxvms`, and a browser request from an allowed origin also gets `Access-Control-Expose-Headers` listing `Amax-Unavailable` and `Amax-Skipped`. If the server can't listen on port 9996 (another program has it, or the system keeps it for itself), recordings can't be played, but export carries on, and so do live video and recording when MediaMTX is installed, the server keeps trying, and System health shows "Recorded video can't be served on port 9996" until it can (`playback.down`). As before, a request with a wrong session gets its 401 after a pause of up to 4 seconds. Release downloads bundle the MediaMTX version the server's recorded-video service follows (`MediaMTXVersion` in `server/internal/recordings`), never simply the newest; a test checks every workflow pins that version.

**Open video closes when access ends.** MediaMTX asks only when a stream opens, so the server keeps track of which session opened each stream. When a user is signed out (or signs out everywhere), is disabled or removed, has their password changed, or loses a camera, their open live video of it closes within seconds. Every 30 seconds the server also checks for other changes, such as a camera taken out of a group or a session that ended by itself. Streams that may still play are left alone. A stream may otherwise play until its session would end from not being used (12 hours from when it opened, at most); then the app opens it again in a few seconds. Up to v0.19.0 a stream could play until its session's 30 days were up.

The server subscribes to every camera's ONVIF events (PullPoint), so motion detection, tamper detection, digital inputs and analytics need to be turned on in the camera itself. Alarm history is kept as long as recordings by default (see **Event history** below), and alarms in an incident until it is deleted.

Camera analytics come in as detections. The server reads the ONVIF rule engine events (area intrusion `FieldDetector`, line crossing `LineDetector`, loitering, `ObjectDetection` with its classes) and the vendors' own, such as AXIS Object Analytics scenarios. When the camera says what it saw, the kind is `person` or `vehicle`; otherwise it is `object`, named after the camera's rule or scenario. A detection with no start and end, such as a line being crossed, is recorded as a moment. Detections, like motion, need no acknowledgement. Set up the rules (and, for AXIS Object Analytics, one scenario per class, such as "Humans in area") in the camera's own web page.

Recordings are kept for `-retention-days` (30 by default; 0 keeps them until the disk needs the space). Admins can give a camera its own retention, or turn its recording off, with `PATCH /api/v1/cameras/{id}` (`retention_days`, 0 for the default, up to 3650; `recording_off`) or in the app's **Camera settings**. A camera can also record **only at set times**: days of the week and a window such as 18:00 to 07:00 (in the server's time zone; a window past midnight counts from the day it starts). Outside it the camera doesn't record but live video still works; the server checks schedules every 20 seconds and MediaMTX starts or stops recording without dropping the live stream. The server, not MediaMTX, deletes old recordings, every 5 minutes, on each recording disk it can write to (one not connected is left alone until it is back), whether or not MediaMTX runs:

- each camera's recordings go once they are older than its retention;
- a removed camera's recordings stay until they reach the default age;
- recording on demand (by an operator or a rule) is kept for the camera's whole retention, even on a camera that otherwise keeps only the minutes around events. It still counts after a restart, and recording on demand carries on after one until its time is up;
- recording that a bookmark covers (a single-moment bookmark covers a minute either side) is kept until the bookmark is removed. This includes the bookmarks [incidents](#incidents) make for their alarms and recordings.

Retention goes by the server's clock. If the clock jumps more than a day ahead (a failed clock battery, a bad time server), deleting by age stops, so the jump doesn't make every recording look old. Event history (alarms, door events, the search index, external data) and the audit log wait too, and are looked at again hourly. It starts again when the clock is put right, when an admin chooses **The new time is right** on the problem in System health (with their password), or when the server restarts. The clock being set in the first 15 minutes after the server starts, as a time server does once the network is up on a computer without a clock battery (a Raspberry Pi starts at the time it was shut down), and the time a computer spends asleep don't count as jumps; on Linux the service also starts after the clock is synchronised where the system says when that is. Health shows it as a problem.

**Event history** (alarms with their notes, door events, external data, the footage search index, recording on demand and the server's and devices' entries in the [site logs](#site-logs)) is deleted once a day when it is older than its own retention, set by an admin with `GET/PUT /api/v1/history/settings`. By default (`retention_days` 0) it follows the video: it is kept as long as the camera that keeps video longest, and for a year (`default_retention_days`, 365) when video is kept until the disk needs the space. A set time of 7 to 3660 days keeps it that long whatever the video does. Two things keep history longer than that: alarms in an [incident](#incidents) stay as long as the incident, and a camera that keeps only its events' video after a while needs their alarms as long as that video, so history is kept at least that long (and not deleted while such a camera keeps video until the disk is full). `kept_days` says what applies now. Deleting a door or an access system keeps its door events, with the name the door had.

The server also keeps free space on each recording disk cameras record onto. Each minute it checks, and if free space is below `-min-free-gb` (by default 5% of the disk, between 1 and 50 GB) it deletes recordings, across all cameras, until there is that much free and another 1% of the disk (at most 10 GB), so it doesn't have to start again a minute later. It takes first from the cameras furthest through their retention, not simply the oldest files, so cameras kept for 90 days don't lose their video to those kept for 14. It never deletes the file a camera is recording into, or recording a bookmark covers. Admins get a `storage.pruned` event when that happens, and the app's **Server settings › System** tab shows disk space and what each camera uses. Each recording disk is looked after by itself: one that stops answering holds up only its own clean-up, which is skipped (and logged once) while the last is still running. Every 5 minutes the server also counts what each disk that can be read holds, by camera stream; System and System health show those counts, so they are up to 5 minutes old, and opening them never waits for a disk. After the server starts, each disk is counted first, before the rest of its clean-up; until the disk in use has been counted, System health says the recordings are not counted yet, and a warning that the disk can't keep the retention stays as it was rather than clearing and coming back.

**Which disk each camera records onto.** Each recorded stream of a camera (its main and second stream) has a recording disk of its own, kept in the database, and MediaMTX records each stream into its disk's folder. A server with one disk records every stream onto it, as before; admins can add more (see [Recording disks](#recording-disks)). A stream still homed on an older recordings folder, such as the one in use before `-recordings` changed, moves to the disk in use at once, as it did before, and nothing records into the old folder again; the server deletes nothing there to keep free space. Every minute, and two seconds after a disk changes state or the cameras change, the server checks where each stream records. A stream whose disk is not connected or fails, or that MediaMTX keeps failing to write to (three errors making or writing its files in a minute while the disk passes the server's own test; the camera's own faults that MediaMTX logs, such as video it can't record, don't count), moves at once to the disk with the most time left before it fills (a stream on a disk that is only slow to answer, or that MediaMTX fails, stays where it is when no other disk can take it), and goes back two minutes after its own disk works again, if that disk has room for six more hours of it. A disk where MediaMTX fails two streams within five minutes takes no new recordings for an hour. A stream on a full disk moves to a disk with six hours of room to spare, at most 20 streams a minute, a camera's second stream first and its main stream two minutes later, so one of them always records. A camera with an open alarm (one started in the last day and not yet acknowledged or ended), or an event in the last two minutes, waits up to ten minutes before a move that can wait. Once a day, after 02:00, when the disks are full, streams move from the disk with the most to keep for its size towards the one with the least, so each disk keeps about the same share of each camera's retention. A stream no disk can take does not record, and System health says so. Each move is in the server's log, for example `cam5_hi moves from "Disk 1" to "Disk 2": "Disk 1" is full`; a move loses up to one key-frame interval of that stream. Every 30 seconds the server also checks that each stream that should be recording writes new video: one whose newest file has not grown for a minute (two on a network disk) gets its disk checked at once and is shown in System health as not recording. If a stream that left a failing disk has written nothing on its new disk 45 seconds later, MediaMTX is restarted, at most once in ten minutes, as it may be stuck waiting on the old disk. Two recording disks whose free space stays the same while it changes are folders on one disk: the server treats them as one, and System health says so.

If the disk does fill up, recording stops with nowhere to write, and the files the media server was starting are left empty or cut off. Up to v0.19, one such file made MediaMTX's playback server refuse to list any of that day's recordings for the camera; the server's own recorded-video service now leaves it out, but it holds no video. So each minute the server also deletes the recording files that cannot be played, once they have gone two minutes without a change. Only a file whose own contents show it can't be played counts: one cut off or with no video in it. These files hold no video. It logs how many it deleted. The first check after the server starts looks at every recording. A file the server can't open or read at all (no permission, a failing disk, a network share that dropped out) says nothing about its video, so it is kept, checked again every minute, logged, and listed in System health ("Some recordings can't be read") until it can be read. The same goes for a file the recorded-video service could not open or read when someone played it. A file a bookmark or an incident keeps is never deleted: if it can't be played, it is moved to the `unplayable` folder in its recording disk's folder, where the recorded-video service doesn't look, so the recordings around it can be listed again. Retention and the free-space guard leave that folder alone; System health says it holds files ("Recordings that can't be played were moved aside") until they are deleted by hand.

A recordings folder on a disk of its own (one chosen in the app or with `-recordings`) is marked. If that disk drops out (a USB, iSCSI or network disk that unmounts), its cameras move to another recording disk that takes recordings; with none, they stop recording until it is back, so the system disk doesn't fill and no video is hidden under the disk once it returns.

Open these ports in the server's firewall: 7443 (API), 8889 and 8189/UDP (WebRTC), 8888 (HLS), 8322 (RTSPS), 9996 (recorded video).

### Recording disks

A server can record onto several disks. Admins add, rename, stop and remove them with the [`/api/v1/recording-disks` endpoints](#api); at the server computer, the Admin Tool's **Recording disks** table and the `amaxvms add-disk` and `amaxvms disks` commands add and list them too. In the app, admins do the same in **Server settings › Recording disks**, which lists each disk with its state, space and what records there; Server settings › System sums the disks up, and System health lists each disk on its Storage card with **Open recording disks**. Apps leave the page out for servers before 0.22, which keep recordings in one folder. Each disk is a folder, usually on a disk of its own: the server makes it if it is not there (its parent folder must be), marks it with the `.amaxvms-recordings` file, and records into it only while that file is there. Before it is added, the server checks that the folder is not a system, hidden or data folder, a person's home folder itself (a folder in one is fine), a disk's mount point, a link, or inside or around another disk's folder, and that it is not on the same disk as another recording disk: it compares the disks' ids and, where they can't be told apart (some network shares), writes and deletes a test file of 512 MB on the new disk while watching the free space of the others whose free space is within 1 GB of it. On Windows a mapped drive letter (such as `Z:`) is refused, as the service can't see it: give the share's `\\server\share` path. A folder of another server's recordings is taken over only when the admin says so (the app asks).

When the server's account can't make or mark the folder, the disk is listed but waits, and the app shows how to let the account write there: an `amaxvms add-disk` command to run as an administrator (or **Give access** in the Admin Tool), or a mount line or the NAS's share settings for a network disk or one with no owners (exFAT, FAT, NTFS on Linux); once the account may write to the folder, or to the folder above it, the server makes and marks the folder itself, checks that it is not on the same disk as another one (the test file above), and the disk starts within a minute. A disk listed already that is found at another folder (a drive letter or mount point that changed) moves there when that folder is added in the app, with its recordings.

At the server computer, an administrator adds a disk with `sudo /opt/amaxvms/amaxvms add-disk /mnt/video2/amaxvms` (`sudo /usr/local/amaxvms/amaxvms add-disk …` on macOS, `"C:\Program Files\Amax VMS\amaxvms.exe" add-disk "E:\Amax VMS Recordings"` in a command prompt opened with **Run as administrator** on Windows; `-label` names it, `-adopt` takes over another server's recordings found there, and `-data` picks another data folder than the installed service's), or with **Add disk** in the Admin Tool. Both check the folder by the same rules as the app, make it, mark it, list it and give it to the server's account, which the server's own account can't do in a folder only an administrator may write to; run on a folder the server lists already, they only give it to the account again (a folder that is the account's already is left as it is, but for its marker file). Even a listed folder must pass the rules on its path (not a system, hidden or data folder, a person's home folder itself, a disk's mount point or a link), a listed folder that has no `.amaxvms-recordings` file yet must also be empty (the server may not have been able to look inside when it was added in the app), and **Give access** asks first, naming the folder. They add a disk only once the server has started in its data folder since the upgrade (it then lists the folder it records into as its first disk), and a second disk only after first-run setup. They don't give a network folder or a disk with no owners: they print how to mount or share it instead (`add-disk` then exits with status 2), unless the disk is mounted with the server's account as the owner of everything on it already (`uid=` on exFAT, FAT, NTFS or a CIFS share; not NFS, which keeps each file's real owner). The running server picks a new disk up within 10 seconds and, before it records there, checks that it is not on the same disk as another one (the test file above); one found to share its space with another all the same is planned and cleaned up together with it, and System health warns about it. The audit log says the server computer added it. `amaxvms disks` (`-json` for a script) lists the disks: each one's folder, what is found there now, its free space and the recordings on it, and how to let the server write to one that waits; it changes nothing.

Each new stream goes onto the disk with the most time left before it fills. A disk can be stopped (it takes no new recordings, and its streams move to other disks within a minute or two while its recordings stay until retention deletes them) and resumed. Removing a disk moves its streams first and leaves its files in its folder, but the server no longer plays them. The folder the service's `-recordings` names can't be removed, nor can the only disk that takes recordings while cameras record; removing the folder in use moves recording to another disk, also after a restart. A disk recorded into before `-recordings` changed is listed as retired: it takes no recordings until an admin resumes it (once the server has checked, as for a disk added, that it is connected and on a disk of its own), and can be removed once it is gone for good. Adding a disk, removing one that holds recordings and keeping more free space on one ask for the admin's password again ([Asking for the password again](#asking-for-the-password-again)). Each change is in the audit log (`recording_disk.add`, `.adopt`, `.relocate`, `.update`, `.remove`), and open admin apps get a `storage.disks` event.

**How streams move.** A disk is full when it has about an hour of its own recording left above the free space it keeps. Its streams then move, at the next check (once a minute), to a disk with room for at least six more hours of them: a camera's second stream first and its main stream at least 2 minutes later, so a camera never loses both at once, and a camera with an alarm open or a recent event waits for it to end (10 minutes at most). A disk that stops taking recordings, drops out, becomes read-only, has disk errors or can't be written moves its streams at once. Each move starts a new recording file on the other disk at the camera's next key frame, so up to one key-frame interval of that stream is not recorded: 1 to 2 seconds with a fixed interval, longer with dynamic settings such as Axis Zipstream, and at most 1000 frames (40 seconds at 25 frames a second), the longest the server lets a camera be set to. Video recorded before a move stays where it was and plays and exports as one recording.

**Preferred disks and late mounts.** Each stream remembers the disk it was last placed on by choice. When it had to leave that disk (the disk dropped out, became read-only or could not be written), it goes back once the disk has worked for 2 minutes and has room for six hours of it. So a disk that mounts late at start-up, such as a network folder or a USB disk, gets its cameras back, while they record on another disk meanwhile rather than not at all: their second streams about 3 minutes after it appears (it must pass three checks and then work for 2 minutes, and moves are made at the once-a-minute check), and their main streams 2 minutes after that, or later for a camera with an alarm open or a recent event (10 minutes at most). A disk that drops out 3 times in an hour is marked unstable and takes no cameras until an hour after it last dropped out.

**When every disk is full**, each disk deletes its own oldest recordings, in the same order as with one disk (see above). Once a day, after 02:00, a few streams move between disks so each disk's share of the recording matches its size, and each camera then keeps the same share of its retention on every disk. Health says when the disks together can't hold the cameras' retention at today's rate.

**A disk that drops out** (pulled out, unmounted, a network folder whose server is down, or another disk mounted in its place) is found at its next check, within 10 seconds. Its cameras move to another disk; with none, they stop recording, rather than fill the system disk. Its video leaves the timeline, which shows that time as **Disk not connected**, and export offers to save the rest. When it is back and has passed three checks in a row, its video plays again, and retention and the free-space guard catch up on it.

**Reinstalling over the same folder.** A new install (a new data folder) given a folder another install recorded into, with `-recordings` or at first-run setup, takes it over by its `.amaxvms-recordings` file: the disk comes up working with its recordings, which play as this server's cameras with the same numbers, and the audit log says so (`recording_disk.adopt`). In the app, adding such a folder asks first (**Add anyway**). Upgrading keeps the recording disks and where each camera records; nothing needs doing.

**Network folders.** On Linux, mount NFS and CIFS folders as above (`nofail` and the `soft` options), with the server's account able to write there; the app's **Add disk** shows the mount line. On Windows give the share's `\\server\share` path, not a drive letter. The service's own account, `NT SERVICE\amaxvms`, reaches a share as the computer itself, so a NAS can't be given rights for it: on a domain, give the computer account (`DOMAIN\COMPUTER$`) Change rights on the share and Modify rights on the folder; off a domain, set the service to log on as an account the NAS knows (in Services) and give that account those rights. If the service already logs on as another account, give that account those rights. The app's **Add disk** says which applies. On macOS mount network folders for the whole computer with autofs, as a folder mounted by a signed-in user goes when they sign out. For example, add the line `/-  auto_amaxvms  -nosuid` to /etc/auto_master, put `/Volumes/amaxvms-nas  -fstype=smbfs,soft  ://user:password@nas/video` in a new file /etc/auto_amaxvms (make it readable only by root with `sudo chmod 600 /etc/auto_amaxvms`, as it holds the password), run `sudo automount -cv`, and add a folder in it, such as `/Volumes/amaxvms-nas/amaxvms`, as the disk; the share must let the server's account (`_amaxvms`) write there, which **Add disk** checks. Mount it under /Volumes, not under /System or /private, which the server refuses as system folders. macOS also mounts external disks only once someone signs in; to mount them at start-up, run `sudo defaults write /Library/Preferences/SystemConfiguration/autodiskmount AutomountDisksWithoutUserLogin -bool true` once. To stop Spotlight indexing the video on a disk, run `sudo mdutil -i off /Volumes/Video2`.

**What Amax VMS does not do.** It does not build RAID, mirrors, LVM, Storage Spaces or ZFS, or join or extend partitions: do that in the operating system and keep using the same folder. It does not copy or move recorded video between disks: video stays where it was recorded until its retention ends (to empty a disk, stop new recordings on it and wait, or remove it; its files stay). It does not record one stream on two disks at once, pin a camera to a chosen disk or keep archive tiers. Retention stays per camera, not per disk. It does not format or mount disks or keep network-share passwords, add disks by itself, record into a folder without its `.amaxvms-recordings` file, or record to cloud storage.

System and System health add up the disks that take recordings (two folders on one disk count once): their size and free space, how many days of video they hold at today's rate, and whether that meets the cameras' retention. Every figure comes from the disks' last checks (every 10 seconds) and counts (every 5 minutes), so a disk that hangs never holds up the app.

### Encryption on every link

| Link | How it is protected |
| --- | --- |
| App ↔ server API | HTTPS (TLS 1.2+), the app pins the server's certificate on first connection |
| App ↔ live video | WebRTC: DTLS-SRTP, always encrypted; the offer goes over the pinned HTTPS link |
| App ↔ recordings | HTTPS to the server's recorded-video service (port 9996), same pinned certificate |
| App ↔ server from outside | through the relay, still end-to-end TLS; the relay can't read it |
| Server ↔ camera control (ONVIF) | **HTTPS when the camera has it**, else HTTP; the password is never sent in plain text either way (WS-Security digest, or HTTP digest for cameras that ask for it) |
| Server ↔ camera video | **RTSPS when the camera offers it** (ONVIF Media2), else RTSP; MediaMTX answers digest challenges, so the password stays hidden whenever the camera supports digest |
| Server ↔ MediaMTX | loopback only; MediaMTX's API needs credentials made fresh at each start |
| Stored camera passwords | AES-GCM with `secret.key`, kept beside the database |

Cameras sign their own certificates, so no certificate authority vouches for them. When a camera is added, the server tries HTTPS (on the standard port, for an address typed without one) and asks Media2 for an RTSPS address, checks the camera really answers RTSP over TLS there, and **pins the certificate it saw** (trust on first use). From then on only that certificate is accepted: a camera that was reset shows "the camera's certificate has changed"; **Replace device** trusts the new one. Cameras that can't do TLS keep working over plain links: keep those on their own network (VLAN). Cameras added before this existed are moved to HTTPS and RTSPS at the next server start where they can. That check at each start never lowers a camera's security: an RTSPS stream whose port doesn't answer then, or that shows another certificate, stays as it was (the log warns), and only an admin's **Encrypt video** takes a camera's new certificate (it is in the audit log) or **Use plain video** moves its video to plain RTSP.

In **Server settings › Devices** each camera shows how its video comes in, with **Encrypt video** (check again) and **Use plain video** (for a camera whose RTSPS misbehaves; remembered). API: `POST /api/v1/cameras/{id}/encryption` with `{"video": true|false}`. Turning on HTTPS and RTSPS is done in the camera's own web page (Axis: System › Security / Plain config RTSPS; Hanwha and Hikvision: Network › HTTPS / RTSP).

### Many viewers at once

MediaMTX pulls each camera stream **once**, whatever the number of viewers, and copies it to each of them (no re-encoding). So cameras and the camera network carry the same load with 1 or 200 viewers; what grows is what the server sends out, and its memory (about 3 MB per WebRTC viewer).

The app keeps that down by itself: tiles play the camera's small stream (`lo`) and switch to the full one only when a tile is big enough to need it; live video stops when the app goes to the background or another page covers it; **Save data** (App settings, **Video**) uses small streams everywhere, for mobile data; and **Most live video at once** (App settings, **Video**) caps the live video each of the app's windows takes (the main window and each window opened for another monitor has a cap of its own, so two extra windows can take up to three times it), with tiles over the cap playing their small stream and showing a speed icon.

Admins set limits in **Server settings › System › Live video**, or `PUT /api/v1/streaming` (`GET` shows the live load):

- **Live video sent out, at most (Mbps)**: near it, new full-quality streams are refused and apps show the small stream instead (marked "Lower quality", retried after a minute); a fifth over it, new streams of any kind wait. Streams already playing are never cut.
- **Streams one user may watch at once** (default 64, over all their devices).
- **Viewers of one camera stream** (MediaMTX `maxReaders`).

Measured with `cmd/camsim` (8 simulated cameras at 720p, RTSPS) and `tools/loadtest` (WebRTC viewers) on one 4-core cloud machine that also ran the cameras and the viewers: 200 small-stream viewers took 35% of one core for MediaMTX and 750 MB; 64 full-quality viewers (210 Mbps out) took 33% of one core; 400 viewers 67% and 1.2 GB. The API server itself stayed under 1%. Not yet measured on real cameras or real phones.

```
cd server/tools/loadtest && go run . -server https://<server> -user <name> -token <session token> -paths cam1_lo,cam2_lo -viewers 100 -for 30s
```

## System health

**Health** (operators and admins) shows everything wrong with the system in one place, worst first, so a silent failure doesn't go unnoticed until someone needs the video. The server checks every 30 seconds:

| Area | Problem | Severity |
| --- | --- | --- |
| `server` | The media server (MediaMTX) is not installed, has stopped answering, or stopped 3 times in 10 minutes | critical |
| `server` | The server can't listen on the recorded-video port (9996), for example because another program has it, so recordings can't be played; export carries on, and so do live video and recording when MediaMTX is installed (`playback.down`, until it can) | critical |
| `cameras` | A camera is offline, or gives no stream the server can record (no usable RTSP address) | critical |
| `cameras` | A timed camera output (a pulse) ended but the camera did not switch it off, so a gate, door or light may still be on (`relay.stuck:<camera>:<output>`, until it is off) | critical |
| `cameras` | After a network change, a device took the camera's login at the new address but did not show it is the same camera, so the server did not move the camera there (`camera.unconfirmed:<camera>`). It clears once an admin enters the camera's address with Replace, or changes its network again | warning |
| `recording` | A camera should be recording now (by its schedule, or on demand) but isn't; or MediaMTX says it records, but no new video has reached its recording disk for a minute (two on a network disk), or it did not start recording on the disk it moved to | critical |
| `storage` | A recording disk has become read-only, has read or write errors, doesn't answer within 5 seconds, or (for a disk added later) its folder is a link to another folder (`storage.unreadable:<disk>`); or a disk cameras record onto has less than half the free space the server keeps (`-min-free-gb`), or a write to it was refused for want of space: deleting the oldest recordings can't keep up, so recording may stop (`storage.full:<disk>`; only disks cameras record onto). While the recordings folder in use is not one of the server's recording disks, these keys have no disk number (see below) | critical |
| `storage` | The recording disk in use is missing (unplugged or not mounted), has lost its `.amaxvms-recordings` file, or another disk is connected in its place (`storage.offline:<disk>`, or with no disk number as above). Critical when its cameras can't record anywhere else, so they stop; a warning when they record on another disk meanwhile, or while the media server is not installed. Another disk in the list that is not connected is a warning, as its recordings can't be played until it is back; if no camera records onto it, the advice says that if it is gone for good it can be removed in Server settings › Recording disks, and that its files are left as they are | critical or warning |
| `storage` | The server's account can't write to a recording disk (`storage.no_access:<disk>`). Critical when cameras that record onto it can't record anywhere else, else a warning | critical or warning |
| `storage` | MediaMTX keeps failing to write recordings onto a disk, though the server's own test of the disk passes (`storage.write_errors:<disk>`): its cameras record on other disks, and it takes new recordings again an hour later. With no other disk to take them, they keep recording on it, and it says so. A write refused for want of space or quota only makes the disk count as full for a minute | warning |
| `storage` | No recording disk can take recordings (every one is full, stopped or not connected, or can't be written to), so some cameras are not recording (`storage.no_disk`). The advice fits the disk's problem shown with it, and offers adding a disk | critical |
| `storage` | Two recording disks are folders on one disk, so the server treats them as one (`storage.shared_space:<disk>`) | warning |
| `storage` | A disk was told to stop new recordings, but no other disk has room for its cameras, so they keep recording on it (`storage.drain_stuck:<disk>`). Add a disk, or free space on another | warning |
| `storage` | A recording disk has dropped out 3 times within an hour (`storage.unstable:<disk>`); the warning clears an hour after the last time. The drop-outs are kept across a restart. Check its cable, power or network | warning |
| `storage` | The server's clock jumped more than a day ahead, so old recordings are not being deleted | critical |
| `storage` | At today's rate the disk can't hold every camera's retention, so the oldest recordings go early | warning |
| `storage` | The disk was full, so a camera's recordings were deleted before its retention was up (`storage.short:<camera>`): it keeps about this many days, or a stretch of them was deleted while older ones are kept; a recording disk that holds some of them and is not connected is named | warning |
| `storage` | Recording files the server can't open or read (no permission, a failing disk), which it keeps and checks again every minute (`storage.unchecked`) | warning |
| `storage` | Recording files that can't be played but that a bookmark or an incident keeps were moved to the `unplayable` folder (`storage.set_aside`), until they are deleted by hand | warning |
| `integrations` | An integration is not connected, or has sent nothing for longer than its **Expect a message every** setting | warning |
| `integrations` | A serial panel's or MQTT broker's points and alarms can't be saved, such as when the database refuses them, so its alarms may not have come in (`integration.cannot_save`). It names the integration and clears once a save works again. An MQTT broker sends QoS 1 messages again until they are saved; QoS 0 messages and a panel's lines are lost | critical |
| `access` | The server can't connect to an access control system it should, or one that sends its events has sent nothing for longer than its **Expect a message every** setting | warning |
| `time` | A camera's clock was last measured further out than the allowed drift, even in **Measure only** or for a camera whose clock is left alone | warning |
| `time` | The server's own clock is not kept right by a time server (Linux), so the cameras that follow it may all be wrong | warning |
| `certificate` | The server's certificate has expired (critical), or expires within 30 days | warning |
| `backup` | The settings were never backed up, or not for 30 days (the app's and the Admin Tool's backups both count) | warning |

While the media server is down, that is one problem: cameras are counted offline but not each listed, and their `camera.offline` and `recording.stopped` events wait until it is back. Cameras that are still not back 15 seconds after it returns get their own.

A problem must last a minute before it is raised, so a camera rebooting or the media server restarting doesn't raise one. Then the server sends a `health.problem` event, which the app shows at once, and a `health.resolved` event when it clears; both can start [rules](#rules). Each problem has a `key` that stays the same while it lasts, such as `camera.offline:3` or `integration.silent:2`. A recordings disk's problems carry the number of its recording disk, such as `storage.full:1`. While the recordings folder in use is not one of the server's recording disks, they have no number, as before recording disks (`storage.full`): for example a folder named by the `recordings-folder` file that is not in the list, or a `-recordings` folder whose `.amaxvms-recordings` file names another disk. The server's log says why when it starts. Each time the server starts, a problem raised under the key with no number, before the upgrade that makes the recordings folder a recording disk or by an earlier version run again for a while, is moved to the disk's key, so it is neither resolved nor raised again. The health page lists only raised problems, with when each began (`since`). Raised problems are remembered across a restart: one still there after the server starts again is not raised again (so no rule sends its message twice) and keeps when it began, and one that cleared while the server was off is resolved a minute after the start, once the server has had the chance to see it. A settings backup doesn't carry them: a server restored from one finds its problems afresh.

**Several servers.** Signed in to several servers, the app's **Site servers** list shows each one's name, address, version (`server.version`), cameras online out of all (`cameras.online` and `cameras.total`) and state as an icon and a word (**Working**, **2 warnings**, **1 critical**, **Not answering**, **Signed out**), from each server's own `GET /api/v1/health/overview`, asked every 30 seconds while the list shows and the app is in front (not in the background, and not while a server's System health covers the list, which checks that server itself). Selecting a server opens its System health. The top bar's health pill adds up every server the user is an operator or admin of, and counts the site's servers the app is not signed in to ("3 servers · 1 signed out"); it shows the most serious part ("2 servers · 1 warning"), with the rest in its tooltip and for screen readers. Nothing changes on the servers for this: each still answers for itself, with what its signed-in user may see. Viewers aren't asked, as the route is for operators and admins; a server older than 0.19, which has no overview, shows **Update needed**. While signed in, the app also asks the network for servers once an hour, and every 5 minutes while **Site servers** is open, with the same UDP broadcast on port 7443 as the sign-in form; a server that answers and isn't in the list brings up "Found a new server on this network: Depot (192.168.1.20)" with **Add**, once per server (several found together share one notice, which never holds up the app's other messages, such as an alarm's; not while the app is minimised or in the background, and a server already added through a relay counts as in the list). Nothing changes on the servers for this either: servers from 0.15 on answer this broadcast; an older one is not found, and can still be added by its address. With more than 8 servers, a **Search servers** box filters the list.

**The server's clock jumped ahead.** If the new time is right (the clock had been wrong for a long time and was set right while the server ran), an admin chooses **The new time is right** on the problem and enters their password: deleting old recordings starts again at the next sweep, and old event history and audit entries within the hour, now going by the new time. The problem lists `"actions": ["accept_clock"]` in the overview for admins; other problems, and other users, have no `actions`. Otherwise set the clock right, or restart the server.

Someone limited to some cameras sees the problems and counts of their cameras, the integrations and access systems linked to them (through points and doors), and the problems of the whole server, such as the media server or the disk.

**Integrations and access systems.** Each shows `connected`, `disconnected`, `silent` or `off` (turned off), with when it last sent something (`last_message_at`, `last_event_at`). A serial panel or MQTT broker counts any line or message on its topics (not retained ones, which the broker keeps from before); an HTTP integration any call with its token. An HTTP integration, or an access system that sends events, has no link the server can watch, so it shows connected while it is on. Give it an **Expect a message every** time (`silent_minutes`) to notice when it goes quiet: an access system's quiet time counts any call with its token, such as an event or a heartbeat.

## Events and webhooks

| Event | When |
| --- | --- |
| `camera.added`, `camera.removed` | A camera is added or removed |
| `camera.changed` | An admin renamed a camera, moved it to another group or changed another of its settings. A change to one thing says what in `data.what`, such as `privacy`, `network`, `turn` (with `data.turn`, how far apps turn its picture) or `rotation` (its stream sizes changed after the camera turned its picture). After a network change, `network_lost` (the camera did not answer) and `network_unconfirmed` (a device took its login but did not show it is the camera) come with `data.message`, and are kept in the [site logs](#site-logs) |
| `camera.online`, `camera.offline` | A camera's stream starts or stops arriving (checked every 3 seconds). A camera back within 20 seconds (a network blip) raises neither |
| `recording.started`, `recording.stopped` | Recording of a stream starts or stops |
| `recording.manual` | Someone started a camera recording by hand, or stopped it: `data.by` and `data.until` (empty when it stopped). Everyone who can see the camera gets it |
| `alarm.started`, `alarm.ended` | A camera reported a detection, motion, tampering or an input change. `data.kind` is `person`, `vehicle`, `object`, `motion`, `tamper` or `input`; `data.alarm_id` matches the alarm history. Every alarm event also has `data.priority`, 1 (low) to 4 (critical). An alarm of a kind the server [acknowledges automatically](#alarm-handling) starts with `data.auto_acknowledged` true and `data.acked_by` `Automatic`, and is followed at once by `alarm.acknowledged` |
| `alarm.picture` | An alarm's [event picture](#event-pictures) was saved, always after its `alarm.started`: `data.alarm_id`, `data.kind`, `data.priority` and `data.taken_at`. Fetch it from `/api/v1/alarms/{id}/picture`. Everyone who can see the camera gets it |
| `alarm.claimed` | Someone said they are dealing with an alarm, or let it go. `data.by` is who holds it now, empty when nobody does |
| `alarm.note` | Someone wrote a note on an alarm: `data.by` and `data.text` |
| `alarm.acknowledged` | Someone acknowledged an alarm. `data.by` is their username. When the server acknowledged it as it started, `data.by` is `Automatic` and `data.automatic` is true |
| `alarm.resolved` | Someone resolved an alarm: `data.by`, `data.disposition` (the outcome's code, empty for none) and `data.note` |
| `alarm.snoozed` | Someone snoozed an alarm for `data.minutes`, until `data.until`, or brought it back (`data.minutes` is 0). `data.by` and `data.note` |
| `alarm.forwarded` | Someone passed an alarm to another user: `data.by`, `data.to` and `data.note` |
| `alarm.escalated` | An alarm waited too long to be acknowledged: `data.priority`, `data.escalations` (how many times so far) and `data.waiting_seconds` (since it started). For an alarm a rule raised, `data.rule_id` names the rule |
| `alarm_settings.changed` | An admin changed the alarm settings |
| `map.changed` | An admin created, changed or deleted a site map. `data.map_id` names it |
| `bookmark.added` / `bookmark.removed` | Someone bookmarked a recording, or removed a bookmark. `data.id` names it |
| `incident.created` | Someone opened an incident. `data.incident_id`, `data.title`, `data.status`, `data.priority`, `data.owner`, `data.by` and `data.cameras` (the cameras of what it holds) |
| `incident.changed` | An incident changed: `data.change` is `edited`, `reopened`, `item_added`, `item_removed` (both with `data.item_id`, `data.item_type` and `data.item_camera_id`, 0 for a note or an alarm with no camera) or `deleted`; `data.previous_owner` when the owner changed. The same fields as `incident.created`. Someone limited to some cameras gets only theirs in `data.cameras`, and an item added to or taken from another camera as `edited`, so they learn nothing of cameras they can't see |
| `incident.closed` | Someone closed an incident. The same fields as `incident.created` |
| `security.login_failed` | Someone gave a wrong username or password (`data.username`, `data.ip`), or another system sent a wrong token to `/api/v1/data`, `/api/v1/points/events` or `/api/v1/access/events` (`data.token` is `integration` or `access system`, `data.username` is empty) |
| `security.login_blocked` | An address made 5 failed logins in 15 minutes and is blocked (`data.ip`; an IPv6 /64 such as `2001:db8:1:2::/64` after 20). With `data.username`, 5 logins as that username failed in 15 minutes, from anywhere, and further tries at it now wait. With `data.token`, the address sent 5 wrong tokens and its wrong tokens are refused |
| `session.started` | Someone signed in, or made the first admin at setup: `data.id` (the session's id in `GET /api/v1/sessions`), `data.user_id`, `data.user`, `data.role`, `data.client`, `data.device` and `data.ip`. Admins only |
| `session.ended` | A session was signed out: `data.reason` is `signed_out` (its user signed out) or `ended` (someone ended it: from Signed in now, Sign out everywhere else, or a user's End sessions), `data.by` who did it, and the same fields as `session.started` but `role`. Sessions that run out of time, or end because of a new password, a user who can no longer sign in or a restored backup, raise none. Admins only |
| `media.down` | The media server (MediaMTX) stopped answering 3 checks in a row, so no camera shows live video or records. `data.since` and `data.error`. Every stream is then shown offline and not recording, without a `camera.offline` for each. Viewers get it too, without `data.error` |
| `media.up` | The media server answers again: `data.down_since`. Cameras still not back 15 seconds later get their own `camera.offline` or `recording.stopped`. Viewers get it too |
| `health.problem` | A problem on the health page has lasted a minute: `data.key` (stays the same while it lasts, such as `camera.offline:3`), `data.area`, `data.severity` (`critical` or `warning`), `data.title`, `data.detail`, `data.since`, and when they apply `data.integration_id`, `data.access_system_id` and `data.cameras`. The camera is the event's own. Operators and admins; someone limited to some cameras gets those about their cameras and about the whole server. See [System health](#system-health) |
| `health.resolved` | A problem `health.problem` announced has cleared: the same fields, without `data.detail` |
| `audit_settings.changed` | An admin changed how long the audit log is kept: `data.retention_days` (0 keeps it forever). Admins only |
| `history_settings.changed` | An admin changed how long event history is kept: `data.retention_days`. Admins only |
| `storage.pruned` | The recordings disk was nearly full, so the oldest recordings were deleted early. `data.files`, `data.bytes`, `data.free`, `data.total`, and the recording disk, `data.disk_id` and its label `data.disk` (0 and "" while the folder in use is not one of the server's recording disks). Admins only |
| `storage.disks` | A recording disk changed: `data.disk_id`, `data.label`, `data.state`, `data.reason`, `data.mode` and `data.change`, which is `added`, `removed`, `updated` (renamed, stopped or resumed, or its free space to keep changed), `offline` (not connected or failing), `online` (working again), `access` (the server's account can't write to it), `full`, `unstable` (it keeps dropping out), `swapped` (two disks changed places, such as two drive letters, and their folders were swapped in the list; one event for each), `adopted` (another server's recordings taken over), `relocated` (found at another folder) or `moved` (streams moved between disks; `data.moves` says how many, and `data.disk_id` is 0). A disk's changes are sent at most once every 10 seconds, the newest state then. Admins only; the app reloads its disk list on it |
| `door.event` | An access control system reported a door event: `data.event_id`, `data.door_id`, `data.door`, `data.kind` (`granted`, `forced`, ...), `data.person` when known, and `data.cameras`. Someone limited to some cameras gets those of doors linked to one of theirs. See [Access control](#access-control) |
| `point.changed` | A point from an integration changed: `data.point_id`, `data.integration_id`, `data.key`, `data.name`, `data.kind`, `data.state`, `data.text` and `data.cameras`, filtered like door events. See [Integrations](#integrations) |
| `data.received` | Another system sent a record of external data: `data.record_id`, `data.source_id`, `data.source`, `data.text`, `data.fields` and `data.cameras`. Admins only. See [External data](#external-data) |
| `object.class` | A person or vehicle matching a class taught to the footage search was seen: `data.kind` (the class's name), `data.class_id`, `data.object_id`, `data.object_kind`, `data.started_at` and `data.ended_at` |
| `camera.clock_set` | The server corrected a camera's clock: `data.name`, `data.was_ms`, `data.now_ms` and `data.method`. Admins only. See [Camera clocks](#camera-clocks) |
| `rule.fired` | A rule ran: `data.rule_id`, `data.name`, `data.event` (what started it) and `data.results` (how each action went). Admins only |
| `rule.popup`, `rule.sound`, `rule.view` | A rule asks open apps to show a camera full size, play an alert sound, or open the saved view named `data.view`: `data.rule_id`, `data.name` and `data.note` |
| `mail.failed` | An email a rule sent could not be delivered: `data.rule` and `data.error`. Admins only |
| `server.started`, `server.stopping` | The server started (`data.version`) or is stopping. Admins only |
| `access_system.connected`, `access_system.disconnected` | The server connected to an access system it connects to with an integration user (`data.access_system_id`, `data.name` and `data.info`, what the system says it is), or lost it or could not connect to it at first (`data.error`). Not sent at every retry while a system stays away. Admins only. Kept in the [site logs](#site-logs) |
| `user.action` | Someone did something the audit log records: `data.kind` (such as `login`, `settings` or `door`), `data.action`, `data.actor`, `data.target` and `data.ip`. For rules and webhooks only; apps read the audit log instead |
| `webhook.test` | The test button was pressed |
| `events.resync` | Sent only to live clients (the app, and MQTT publishing), never to webhooks or rules: this client fell behind and missed `data.missed` events, so it should read alarms and other state again. Everyone gets it |

Rules and webhooks get every event, even a burst of hundreds at once (a network switch restarting takes many cameras offline together): events wait in a queue for them rather than being missed. A live client that can't keep up misses events instead of slowing the server down, and then gets `events.resync` as soon as it has caught up, within half a second, even if nothing else happens. Missed events are logged.

A webhook subscribes to event types, `"camera.*"` for a family or `"*"` for all. Each delivery is a JSON `POST` of the event. Deliveries are saved before they are sent, so they survive the receiver being down and the server restarting, and each webhook gets its events in order. One the receiver doesn't answer with 2xx is tried again after 5 seconds, 30 seconds, 2, 10 and 30 minutes, then every hour, and given up after a day. One it refuses for good (4xx other than 408, 425 and 429, or a redirect, which isn't followed) is given up at once, so the events after it aren't held up; `last_error` then says why, and where a redirect points. A wrong clock doesn't hold the queue up: a delivery never waits longer than its own wait above, even if it failed while the clock was ahead and the clock has since been set back, and it is given up once it has been tried for a day, even if by the clock it isn't a day old yet. Nor does a jump ahead make a delivery give up early, whether it happens while the server runs or while it is stopped: a delivery is given up for being a day old only once the receiver has been failing for a day while the server ran, and its age leaves out how far the clock has jumped ahead since the server started. Once the receiver has been failing for a day, the rest of a long backlog goes quickly, one try each. While the clock has jumped a day or more ahead (System health says so), a delivery isn't given up for looking old, only after a day of tries. If the server can't read a webhook or its waiting events for a moment, it tries again, after 5 seconds, then longer each time up to 5 minutes. Up to 10,000 events wait for each webhook; past that the oldest are dropped. The webhook list shows how each one is doing: `last_success_at`, `last_failure_at`, `last_error`, `pending` (events waiting) and `failed` (events given up). Turning a webhook off drops what is waiting for it. These headers come with each delivery:

| Header | Value |
| --- | --- |
| `X-AmaxVMS-Event` | The event type |
| `X-AmaxVMS-Delivery` | The event ID, the same on retries |
| `X-AmaxVMS-Timestamp` | Unix seconds when it was sent |
| `X-AmaxVMS-Signature` | `sha256=` + hex HMAC-SHA256 of `timestamp + "." + body`, keyed with the webhook's secret |

Receivers should recompute the signature, compare it in constant time and reject timestamps more than 5 minutes old. A delivery can arrive more than once, for example when the server stops while sending it and sends it again after it starts, so drop repeats by `X-AmaxVMS-Delivery`. Webhook secrets are stored encrypted, like camera passwords.

Webhooks, rule actions and chats, door unlock addresses and access control systems are called only at the address set: door unlock addresses, rule actions and chats follow a redirect only on the same device (such as from http to https, or to a result page after the call), never to another host or from https to http, and webhooks and access control systems follow none; the error says where a redirect that wasn't followed pointed. The server won't connect to this computer itself (127.0.0.1, `localhost`) or cloud metadata services (169.254.169.254 and the like). It checks the address it actually connects to, so a name that later points somewhere else can't get round this, and through a proxy it checks the name before handing it on. That way someone who gets hold of an admin login can't use the server, which sits on the camera network, to reach the media server's own API or the cloud account the server runs in. Private and link-local addresses (10.x, 172.16 to 31.x, 192.168.x, and the 169.254.x a device gives itself without DHCP) are allowed, as sirens, I/O boxes and access systems live there. To call something on the server computer itself, such as Node-RED or an access control server installed alongside, start the server with `-allow-local-calls` (`install -allow-local-calls` for the service). A refused call says so in the webhook's `last_error`, the rule's log line or the door's error.

Cameras are called at the address they were added with, whatever it is, as before. A camera's redirect is followed only on the camera itself (not to another host, nor from https to http), and the server won't fetch from this computer or a cloud metadata service on a camera's say-so, such as a snapshot address that points elsewhere. Up to v0.19.0 a camera, or whatever answered at its address, could send the server's calls to any address. The email server, MQTT brokers and serial converters can't be a cloud metadata service either; they can be on this computer (a mail relay or broker installed alongside) without `-allow-local-calls`, as before.

## Alarm handling

Every alarm has a **priority**: critical, high, normal or low. It comes from the alarm's kind when the alarm starts:

| Priority | Kinds |
| --- | --- |
| 4, critical | `fire`, `smoke`, `heat`, `call_point`, `panic`, `manual` (raised by hand) |
| 3, high | `tamper`, `door_forced`, `intruder`, `sprinkler`, `input`, `rule` |
| 2, normal | everything else, such as `person`, `vehicle` and `door_held` |
| 1, low | `motion` |

Admins can change the priority of any kind in the alarm settings (Settings, Alarm handling). An alarm keeps the priority it started with. Alarms recorded before priorities existed get their kind's priority when the server is upgraded.

An alarm is in one of these states:

- **Waiting**: nobody has acknowledged it.
- **In hand**: someone has claimed it (they are dealing with it) but not acknowledged it yet. Anyone can take it over.
- **Snoozed**: hidden from the waiting queue for 1 to 480 minutes, also called shelving. It comes back by itself when the time is up, or sooner if someone brings it back.
- **Acknowledged**: someone has seen it and is dealing with it, with an optional note.
- **Resolved**: someone has closed the handling with an **outcome**, such as "False alarm: weather, animals or light", and an optional note. Resolving an alarm nobody had acknowledged acknowledges it too.

The outcomes are set in the alarm settings: up to 30, each with a code (1 to 32 lower-case letters, digits or `_`) and a label of up to 100 characters. The defaults are `genuine` (Genuine: police or keyholder called), `false_environment` (False alarm: weather, animals or light), `false_equipment` (False alarm: equipment fault), `test` (Test or maintenance), `duplicate` (Duplicate of another alarm) and `other` (Other, see note). Admins can make picking an outcome necessary.

**Forwarding** passes an alarm to another operator or admin who can see its camera. It is claimed for them, and brought back if it was snoozed, so they see it. Their app hears it from the `alarm.forwarded` event. A viewer, a disabled user or someone who can't see the camera can't be picked.

**Acknowledging many at once** takes up to 200 alarms and one note for all of them. Each one is in the audit log and sends its own event, as if acknowledged on its own.

**Escalation.** Every 30 seconds the server looks for alarms nobody has acknowledged in time. By default that is 2 minutes for critical alarms, 5 for high and 15 for normal; low alarms never escalate. Motion and detections (person, vehicle, object, line crossing, loitering, crowd) need no acknowledgement, so they never escalate, whatever their priority. Admins can set 0 (never) to 1440 minutes for each priority. Such an alarm is escalated: counted, noted in its history and announced with `alarm.escalated`. It escalates again each time the same time passes, at most 10 times, and not once it is a day old. Alarms from before the server was upgraded from v0.18.4 or before never escalate, as nobody had to acknowledge them in time. Time spent snoozed doesn't count: the wait starts again when the snooze ends. Escalating never changes an alarm's priority. Rules can start on it, to email a supervisor or post to chat. An alarm a rule raised never starts rules when it escalates, so a rule that raises an alarm on escalation cannot feed itself.

**Acknowledging automatically.** Admins can list kinds that the server acknowledges as they start (Settings, Alarm handling), such as `manual` or a rule's own kind on a site where nobody watches them live. None are listed at first. Such an alarm is acknowledged by `Automatic` in the same moment it starts: it never waits, never escalates and never shows in the waiting queue, but it is kept and listed in the alarm history like any other, with `auto_acknowledged` true, and can still be resolved. Its history says it was acknowledged by `Automatic`, with `automatic` as the detail, and open apps get `alarm.started` and then `alarm.acknowledged` with `data.automatic`. Motion and detections, which need no acknowledging, can't be listed; any other kind can, critical ones too, so list only what nobody must respond to. Up to 100 kinds; alarms that started before a kind was listed are not changed. Changing the list is in the audit log as `settings.alarms`.

**History.** Each alarm keeps a timeline of what happened to it and who did it: claimed, released, acknowledged, resolved, snoozed, forwarded, escalated and notes. It is deleted with the alarm, and with its [event picture](#event-pictures), when old alarm history is pruned, unless the alarm is in an [incident](#incidents). Every change is in the audit log: `alarm.claim`, `alarm.release`, `alarm.note`, `alarm.acknowledge`, `alarm.resolve`, `alarm.snooze`, `alarm.wake`, `alarm.forward` and, for the settings, `settings.alarms`.

### Event pictures

When an alarm starts on a camera, the server saves a small picture of that moment with it, so the app can show what set it off without opening video. It is a JPEG about 320 pixels wide (a smaller picture is not enlarged), at quality 70. The app shows these pictures on its Focus page and in the event monitor; selecting one replays 30 seconds of the recording around the event (see the [app's README](client/README.md)).

- **Where it comes from.** When the server's own analytics looked at the camera in the last 3 seconds, it uses that picture. Otherwise it asks the camera for a still over ONVIF, as `/snapshot` does. Either way it covers the camera's privacy zones in black, as they are saved at that moment, before saving it, so a zone drawn just before an alarm is covered too.
- **Limits.** A camera is asked at most once every 5 seconds: alarms that start on it within that time share its picture, which is saved once for all of them, or have none when the camera couldn't give one. At most 4 cameras are asked at once, each for up to 10 seconds. Taking a picture never holds up an alarm: the alarm starts and is announced at once, and `alarm.picture` follows when its picture is saved. An alarm whose picture couldn't be taken has none (`has_picture` false), and the server logs why, at most once every 10 minutes for each camera. An alarm the server hears of more than a minute after it started gets none, as the picture would show a later moment.
- **Which alarms.** Every alarm on a camera: the camera's own events, the server's analytics, alarms raised by hand, and those from rules, points and doors linked to a camera. Alarms with no camera have no picture.
- **Who sees it.** Whoever can see the alarm, from `GET /api/v1/alarms/{id}/picture`. Someone limited to some cameras sees only their cameras' pictures.
- **How long.** As long as its alarm, within a limit on space. A picture is removed when old alarm history is pruned, once no alarm still kept shares it, and kept while its alarm is in an incident. All event pictures together take at most 1 GB of the server's database (about 70,000 pictures), even when event history is kept for ever. When new pictures would take more, the server removes the oldest, at most a minute later: first those only of motion and detections, then those of other alarms. It never removes the picture of an alarm in an incident this way. The alarm stays in history without its picture (`has_picture` false), and the server logs how many it removed. The database file doesn't shrink, but new pictures reuse the space. Settings backups leave pictures out, and a restore keeps the server's. A picture stays as it was taken: privacy zones drawn later don't change pictures already saved.

## Incidents

An **incident** gathers what an investigation needs in one place: the alarms, recordings, bookmarks, exported clips and notes about one event, such as a break-in that set off three alarms on two cameras. Each incident has a title, a priority (critical, high, normal or low), an owner, a summary and a status, open or closed.

- **Opening one.** An operator opens an incident, on its own or from one or more alarms, and becomes its owner. Left out, its priority is the most urgent alarm's. Anyone who works on it can change the title, priority, summary or owner. The owner must be an enabled operator or admin who can see the incident.
- **What it holds.** Alarms (with their notes and outcome), bookmarks, exported clips (found by their SHA-256 in the exports log), stretches of recording (a camera, a start and an end, up to 24 hours) and notes. Each can carry a note of its own. The same alarm, bookmark or export is in an incident once. The timeline lists them in the order they happened, with who added each.
- **Closing.** Closing needs an outcome of 1 to 2000 characters, saying how it ended. A closed incident can't be changed or added to; its owner or an admin can open it again, keeping its outcome. An item can be taken out, while the incident is open, by whoever added it or an admin. Taking out a clip or an alarm can remove the bookmark that keeps its video, so another operator can't. Only admins delete incidents. Up to v0.19.0 any operator could open a closed incident and take out other people's items.
- **Report.** **Open report** makes a printable HTML file: the title, status, priority, owner, times, summary, outcome and the whole timeline, with export hashes and who added what. It holds its own style, runs no scripts and loads nothing, so it can be emailed or printed as it is. Its footer says which server made it, when and for whom. Making one is in the audit log.
- **Who sees what.** Someone limited to some cameras sees an incident when it holds something about one of their cameras, or nothing about any camera (only notes and alarms with no camera, which are in their alarm queue too). Items about other cameras are left out of what they see, of the item count, and of their report, which then says so.
- **Kept until deleted.** Incidents are kept until an admin deletes them, as a legal hold. Alarms in an incident are not pruned with old alarm history. Adding an alarm or a stretch of recording makes a bookmark named after the incident, such as "Incident #12: Break-in at the yard", so its video is kept like any bookmarked recording; an alarm still going when it was added is kept to its end. A bookmark an incident holds can't be removed. Taking the item out, or deleting the incident, removes the bookmarks it made, and the video then ages out as usual. Renaming the incident renames its bookmarks.

Every change is in the audit log: `incident.create`, `incident.update`, `incident.close`, `incident.reopen`, `incident.item.add`, `incident.item.remove`, `incident.delete` and `incident.report`. Open apps hear of changes from the `incident.created`, `incident.changed` and `incident.closed` events.

## Reports

Supervisors and operators can see how alarms were handled over a range: the last 24 hours, 7 days, 30 days or any range up to 366 days, for every camera, one camera or a group (with its subgroups). Someone limited to some cameras only ever counts theirs, and alarms with no camera. A report covers the alarms that started in the range:

- **Totals.** How many alarms there were, how many were acknowledged, resolved and escalated, how many are still waiting now (not acknowledged and not snoozed; motion and detections, which need no acknowledgement, never wait), and how many were false alarms.
- **What they were.** Counts by priority, by kind and by outcome (resolved alarms given none count as "No outcome given"). The **false-alarm rate** is the share of resolved alarms whose outcome code starts with `false_`, such as `false_environment` and `false_equipment`; it is empty when none were resolved.
- **When.** Alarms each day, split by priority, and by hour of the day, in the server's time zone. Every day of the range is listed, even with no alarms.
- **Where.** The 10 cameras with the most alarms, with how many of theirs were false alarms. Alarms with no camera count in the totals but not here.
- **How fast.** The time to acknowledge and the time to resolve, counted from when the alarm started: the median and the 90th percentile (9 in 10 were handled at least this fast), overall and for each priority, in seconds. These are the response times alarm receiving centres report on (BS 8418, EN 50518). Alarms the server [acknowledged automatically](#alarm-handling) count as acknowledged in the totals, but not in the time to acknowledge, as nobody responded to them.
- **Who.** For each user, how many alarms they acknowledged and resolved, and their median time to acknowledge. Alarms acknowledged automatically are not counted for anyone.
- **Alarm rate.** The average number of alarms per 10 minutes over the range (up to now), and the most that started within any 10 minutes, with when. EEMUA 191 and ISA-18.2 see an average of up to about 1 alarm per 10 minutes as very likely acceptable for one operator, and more than 10 within 10 minutes as an alarm flood.

A report reads at most 200,000 alarms. A range with more covers the newest 200,000 and says `truncated`. **Download CSV** gives the same alarms with one row each: `id`, `started`, `ended`, `camera_id`, `camera`, `kind`, `priority`, `acked_at`, `acked_by`, `resolved_at`, `resolved_by`, `disposition`, `escalations`, `seconds_to_ack` and `seconds_to_resolve`. An alarm acknowledged automatically has `acked_by` `Automatic` and `seconds_to_ack` 0. Times are in the server's time zone with their offset. A text cell that a spreadsheet would run as a formula (one starting with `=`, `+`, `-` or `@`) starts with an apostrophe. Each download is in the audit log as `report.alarms.export`, with how many alarms it held and what it covered.

## Rules

Admins set rules in the app (Settings, Rules). A rule says **when**, optionally **which kinds**, **which cameras** (cameras or groups), **only while** (conditions) and **what times** (days of the week and a window such as 18:00 to 06:00, in the server's time zone), and then **what to do**. A rule can do several things at once.

When:

- an alarm or detection starts or ends (person, vehicle, motion, a detector from an integration, ...);
- an alarm nobody acknowledged in time is escalated (see [Alarm handling](#alarm-handling)), for any kind or chosen kinds, such as emailing a supervisor or posting to chat when a fire alarm is unattended;
- a camera goes offline or comes back;
- a door event from an access control system (access granted or denied, door forced or held open, ...), for any door or chosen doors;
- a detector or zone from an [integration](#integrations) goes active, reports a fault or goes back to normal, for any point or chosen ones, by kind (smoke, heat, call point, intruder, ...);
- someone fails to sign in;
- the disk fills up and the oldest recordings are deleted early;
- a problem on the [health page](#system-health) has lasted a minute (event `health.problem`), or has cleared (event `health.resolved`, for an all-clear message), in any area or chosen areas (`cameras`, `recording`, `storage`, `integrations`, `access`, `server`, `time`, `certificate`, `backup`), such as emailing the installer when a fire panel goes quiet and again when it is back. An integration's or access system's problem counts as on the cameras linked to it. A problem runs a rule once per cooldown. The rule's message is the problem's title, such as "Gate is offline", or "Resolved: Gate is offline" when it clears;
- something [taught to the footage search](#searching-footage-for-people-and-vehicles) is seen, such as a hi-vis vest or a forklift, for anything taught or chosen classes (event `object.class`). It comes a few seconds after the person or vehicle leaves the camera's view, once the search model has looked at its picture, and a bookmark from it starts just before it came into view.

**Only from.** A rule on an alarm starting, ending or being escalated can name sources (`when.source_names`, up to 50, each up to 100 characters), such as a camera's own analytics rule "Day activity" or a door's name: it then runs only for alarms whose `source` is one of them, whatever its case. With the rule's days and times, a rule can act on "Day activity" only by day. The names are tidied on save (spaces made single, once each, A to Z) and other events keep none. A `PUT` that leaves `when.source_names` out, as apps up to 0.20 do, keeps the saved names; `[]` clears them. `GET /api/v1/alarms/names` lists the sources seen in the last 30 days.

Only while: each condition names a detector or zone and the state it must be in, such as "only while the intruder alarm set point is active". All conditions must hold.

Then:

- turn a PTZ camera to a preset (the camera that raised it, or another one);
- add a bookmark, so it is easy to find in Search;
- send an email;
- call a URL (GET or POST), for an I/O box, a siren or another system;
- switch a camera output (relay) on for a few seconds, such as a gate, a light or a siren on the camera that raised it or another one;
- **raise an alarm** that operators see in Alarms until they acknowledge it (kind `rule`), with an optional message. It is high priority unless the action picks another (`"priority"`, 1 to 4);
- **show a camera**: every open app that can see the camera opens it full size, with the rule's message (event `rule.popup`);
- **post to chat**: Microsoft Teams (a "Post to a channel when a webhook request is received" workflow), Slack, Google Chat or Discord incoming webhooks, over HTTPS. The rule's note is posted as written; what happened, which can hold text from outside (such as a username someone typed at the sign-in page, cut to 64 characters), is posted as plain text, so it can't mention everyone or hide a link;
- **acknowledge alarms** on a camera (the one that raised it, or another one): only those of the kinds the action names (`"kinds"`), or else of the alarm's kind that started the rule, or else of any kind. Critical alarms, such as fire and panic, are never acknowledged by a rule: they need a person.

Events with no camera (a point with no linked camera, a failed sign-in, a full disk) still run rules that are not limited to cameras; actions that need a camera (PTZ, output, bookmark) then need one picked in the action. Alarms and popups a rule makes never start other rules. A point a rule sets can start other rules, but only 3 rules in a row, so rules that set each other's points stop too: rules cannot loop.

A rule runs at most once per camera (and per door or point) in its cooldown (once a minute by default), so a busy scene doesn't send a flood of emails. The cooldown holds back only the actions: the rule's response plan still goes with every alarm it matches. A button press always runs its rule. After running, the server sends a `rule.fired` event (to admins and webhooks) saying how each action went, and failures are logged. A rule whose saved settings can't be read (after a hand edit of the database, say) never runs and is listed with `broken` saying so; the other rules carry on, and saving it with new settings mends it.

**Email** goes through an SMTP server set once under Settings, Rules, Set up email: STARTTLS (port 587, for example Microsoft 365 `smtp.office365.com` or Google `smtp.gmail.com` with an app password), TLS (port 465), or none for a relay on a trusted network. The password is stored encrypted and never sent back to the app. "Save and send test" checks it.

**Camera outputs.** Cameras with relay outputs (ONVIF `GetRelayOutputs`) show switches under the video in the camera's full view for operators and admins: "On for 5 s", "On" and "Off". Each switch is in the audit log. A timed switch goes off again by itself, and still goes off if the server restarts in between. If the camera doesn't answer then, the server tries again after 5, 10, 20 and 40 seconds and then every minute, with the camera's current settings (such as a corrected password), until it works, the output is switched by hand or the camera is removed. Meanwhile it logs each failure and System health lists the output as possibly still on (critical), which raises a `health.problem` event a minute later, and `health.resolved` once it is off. Switching an output on again while it is timed lengthens the time, never shortens it; switching it off cancels it. API: `GET /api/v1/cameras/{id}/relays` and `POST /api/v1/cameras/{id}/relays/{token}` with `{"active": true, "seconds": 5}` (operators; seconds 1 to 600, or leave it out to stay on or off).

API: `GET/POST /api/v1/rules`, `PUT/DELETE /api/v1/rules/{id}`, `GET/PUT /api/v1/mail`, `POST /api/v1/mail/test`, all for admins.

## Server analytics

The server can look for motion itself, for cameras whose own motion
detection is missing or poor. In the app, open a camera's settings, go to
**Motion and AI** and, in the **Motion and object detection** card, turn
on **Motion detection on the server**, set the motion sensitivity (1 to
10) and, if needed, tap the picture to draw zones on it (with **Zoom in**,
**Zoom out** and **Fit** for small areas): only movement inside the zones
counts. The zone editor also has **Add area to ignore** (areas drawn
hatched and labelled "Ignored", where nothing counts, even inside a zone),
**Whole picture** (no zones, so the whole picture counts) and **Clear
all**. Two sliders set what counts as motion: **Sensitivity: how much a
spot must change**, and **Threshold: how much of the zones must change**.
While the card is open, **Motion now** shows how much of the zones changed
in the camera's latest picture, once a second, on a scale with a mark
where enough has changed, with the settings on the page before they are
saved. It says "Motion" once the settings would call it motion, after
**Movement must last**, and "Changing" while enough changes before
then. **Restore defaults** puts the sensitivity, threshold, zones and
areas to ignore back as a new camera's, after asking. **Movement must last** 1, 2, 3, 5 or 10 seconds before it is a
motion event: shorter catches more, longer ignores flicker and rain. The
card also says how much video is kept before and after each event, which
the timeline shows in blue either side of the red event, with **Change**
to open the Recording tab.

In the API these are the camera's `analytics` object (`PATCH
/api/v1/cameras/{id}`): `motion`, `sensitivity` (1 to 10; 0 is 5),
`zones`, `objects`, `targets`, `rules`, and:

- `motion_seconds`, 1 to 10: how long movement must last. The server
  counts it in pictures: the seconds divided by `-analytics-interval`,
  rounded up. 0 keeps the old rule of 2 changed pictures in a row (2
  seconds at the default interval; the app shows it as "Default (about
  2 s)" from `analytics_interval_ms`). People and vehicles are still looked
  for from the second changed picture, and until 5 still pictures in a
  row, as with the default, so a long wait doesn't miss someone walking
  through or stopping now and then.
- `threshold`, 1 to 10: how much of the watched picture must change at
  once for motion, from 0.15% (1) to 1.5% (10), 0.15% a step, but at
  least 2 of the cells the picture is compared in. `sensitivity` then
  sets only how much each spot must change. 0 follows `sensitivity`, as
  before the two were set apart: threshold 11 minus the sensitivity.
- `ignore_zones`, up to 8, as `zones` (named "Ignored 1" and so on when
  unnamed): areas to ignore. Nothing in them counts as motion, even
  inside a zone, and a person or vehicle standing in one (the bottom
  middle of its box) raises no person or vehicle event. The analytics
  rules keep their own areas: movement in an area to ignore still makes
  the server look for people and vehicles, so a rule whose area lies in
  one still works. A list of its own, rather than a flag on a
  zone, so a server or app that doesn't know it leaves them out rather
  than watching them. No zones means the whole picture, less the areas
  to ignore.
- `detect_sensitivity`, 1 to 10: how sure the detector must be that it
  sees a person or vehicle. It is a confidence floor from 0.70 (1) to 0.30
  (10), with 5 at 0.45; 0 keeps the old 0.45. The detector reports down to
  0.30 and each camera's floor is applied after, to everything that uses
  what it found: person and vehicle events, the analytics rules, the
  footage search and the outlines on live video.
- `rules`, up to 16, each with `name`, `type` (`line_crossing`,
  `intrusion`, `loitering`, `crowd` or `left_object`), `targets`, `line`
  and `direction` (line crossing) or `area`, `seconds`, `count`, `colour`,
  and:
  - `off`: true keeps the rule but raises nothing. The server doesn't
    follow objects for rules that are off.
  - `timeout_seconds`, 10 to 86,400: the event ends this long after it
    starts, and starts again only once what the rule watches for has
    stopped for 3 looks in a row: fewer objects in the area than the
    rule's number (none, for a number of 1), or the bag gone. 0 keeps the
    event on until then. Line crossing raises a moment, so it
    ignores it.
  - `sensitivity`, 1 to 10: the rule's own detection sensitivity, as
    `detect_sensitivity`; 0 uses the camera's. The rules get what the
    detector found down to the lowest floor any rule that is on asks for.
    The rules that share a floor follow objects, and tell whether a person
    is by a bag, from only what was found sure enough for them, so a rule
    with its own sensitivity doesn't change how the others behave. A
    stricter floor (below 5, for the rule or the camera) asks to be surer
    of the bag, not of its owner: a person by it found as sure as
    sensitivity 5 asks (0.45) still counts, so it never raises more left
    objects. The camera's own floor still applies to its person and
    vehicle events, the search and the outlines.
  - For area intrusion (objects in area), `seconds` is how long each
    object must be in the area (0 is at once, up to 3,600) and `count` how
    many must be in it at once (0 is 1). Rules with neither behave as
    before: an event as soon as one is in the area.

  A save that leaves `off`, `timeout_seconds` or `sensitivity` out of a
  rule, as an older app does, keeps the stored values of the rule it
  stands for: the stored rule of the same type and name with the same
  area (or the same line and direction), or, when it was renamed, the
  one of the same type in the same place, with the same drawing, whose
  name no rule sent has. Any other rule is new and gets the defaults, so
  a rule removed and another added in its place in an older app doesn't
  take the removed rule's settings, even with the same name (both apps
  name a new rule after its type, such as "Area intrusion"). A renamed
  rule with no area, or with the line the app gives a new rule (0.2,0.6
  to 0.8,0.6, both ways), counts as new too, as an added rule could be
  the same. So an older app can't switch a rule back on by saving, nor
  leave a rule it added switched off. A rule whose area or line is
  changed in an older app can't be told from one added in its place, so
  it gets the defaults too: a rule that was off is on again. Servers up to
  0.20.0 ignore the three fields and use `seconds` and `count` only for
  loitering, left objects and crowds.

The server takes a still picture from the camera's smallest profile at
least 960 pixels wide (else its largest) about once a second (`-analytics-interval`), using the camera's ONVIF snapshot
address, and compares it with a slowly learned background on a coarse
grid. Changes across most of the picture at once (lights, the IR filter
switching) are ignored. Motion it finds is an ordinary `motion` alarm with
source `server`, so it shows on tiles, in Alarms and Search, counts for
"keep only events", and can start rules. It is pure Go, with nothing extra
to install.

**Look for people and vehicles** (shown when the server has its model)
checks moving things with a built-in YOLOX-nano detector (Apache 2.0, see
`server/internal/detect/THIRD_PARTY.md`). It only runs while there is
motion, and a person or vehicle standing in a zone is a `person` or
`vehicle` alarm with source `server`. **Detection sensitivity** (1 to 10,
`detect_sensitivity`) sets how sure it must be: higher finds more people
and vehicles, and more false events. While something moves in a small
part of the picture, the detector also looks at a square around it at
full size, so people far from the camera are found too. If ONNX Runtime
loads but then keeps failing to run the model, the built-in engine takes
over and the server log says so. Turn it off with
`-detect-objects=false`. **Record all on motion** on the Recording
schedules page also turns this on for the cameras it changes.

### What runs the AI

The downloads and installers include ONNX Runtime (MIT licence), which
runs the models about ten times faster than the server's own Go engine.
The server finds it beside `amaxvms` (or use `-onnxruntime PATH`). With
`-ai-device auto` (the default) it uses a graphics card when the ONNX
Runtime library supports one (`cuda` for NVIDIA, `openvino` for Intel
graphics and NPUs, `coreml` on Macs), and the CPU otherwise. The bundled
library is the CPU build; to use an NVIDIA card, replace it with ONNX
Runtime's GPU build (and install CUDA 12 and cuDNN). If no ONNX Runtime
library is found, the built-in Go engine still works, more slowly. The app's
**Settings > System** page shows which is in use.

`amaxvms ai-benchmark` times the detector on the machine and says about how
many cameras with something moving it can check at once, for sizing a
server before cameras are added. On a 4-core test machine: about 23
pictures a second with ONNX Runtime on the CPU, about 2.6 with the built-in
engine.

### Searching footage for people and vehicles

While it looks for people and vehicles, the server follows each one
through the camera's view. When it leaves, the server saves a small
picture of it at its clearest, with its colours (a vehicle's body, a
person's top and bottoms) and anything a person was seen carrying
(backpack, handbag, suitcase, umbrella). In the app, **Search > People and
vehicles** finds them in plain words, such as `red car`, `white van`,
`person with a backpack` or `man in a blue jacket and black jeans`, and
plays the recording from just before each one was seen. Words the search
does not know are listed as left out. Only cameras with **Look for people
and vehicles** on are searched, and the entries are kept as long as the
alarm history.

![Searching for people and vehicles](docs/screenshots/desktop-search-objects-dark.png)

**Free-text search and look-alikes.** An admin can turn on a second, larger
model in **Settings > System** (one download of about 420 MB from this repository's releases, checked against its SHA-256 sums).
It is SigLIP 2 base (Apache 2.0), which understands pictures and words
together. The server then also describes every saved picture to itself in
the background (about a tenth of a second each on a CPU), and the search
takes any words, such as `astronaut in a white suit` or `man carrying a
ladder`: the matches come best first. **Find look-alikes** on a picture
lists the people or vehicles that look most like it, across all cameras.

**Teaching it something new.** An admin taps **Teach it something new**,
taps three or more pictures of the thing (twice for ones that look similar
but aren't it), names it (`hi-vis vest`, `forklift`, `delivery driver`) and
saves. A small classifier on top of the search model learns it in a
fraction of a second, on the CPU, and the server labels every saved
picture in the background. The name then works in searches like any other
word (`person in a hi-vis vest on the loading bay camera`), the pictures it
matches show it under their description, and **Taught** lists each class
with how many pictures match it. More examples, including some of what it
isn't, make it more accurate. A [rule](#rules) can start when one is seen.

![Teaching the search a new class](docs/screenshots/desktop-search-teach-dark.png)

| Endpoint | Role | Description |
|---|---|---|
| `GET /api/v1/objects?q=red+car&camera=1&after=...&before=...&limit=200` | viewer | People and vehicles seen, newest first, with `understood` (what was searched for, in words) and `ignored` (words left out). With the search model ready, words it doesn't know rank the results by the model instead (`free_text`, `ranked`, and each object's `match`) |
| `GET /api/v1/objects?like={id}` | viewer | The people or vehicles that look most like that one, best first |
| `GET /api/v1/objects/{id}/picture` | viewer | The object's picture (JPEG) |
| `GET /api/v1/ai/search-model` | viewer | The search model's state (`off`, `missing`, `downloading`, `loading`, `ready`, `failed`) and how many pictures are described |
| `POST /api/v1/ai/search-model/download` | admin | Downloads and loads the search model |
| `GET /api/v1/ai/classes` | viewer | The taught classes, with how many pictures match each |
| `POST /api/v1/ai/classes` | admin | Teaches a class: `{"name":"hi-vis vest","kind":"person","positives":[ids],"negatives":[ids]}`, at least 3 positives |
| `PUT /api/v1/ai/classes/{id}` | admin | Teaches it again with other examples |
| `DELETE /api/v1/ai/classes/{id}` | admin | Forgets a class |

### Training the detector on your own pictures

Taught classes recognise pictures the detector already found (people and
vehicles). To find **new kinds of things**, such as forklifts, hard hats,
pallets or a site's own vehicles, the detector itself can be trained on
the site's pictures:

1. In **Settings > System > Site detector**, an admin opens **Label
   pictures**, takes pictures from the cameras and drags a box around each
   thing to find, naming it (`forklift`). Aim for 100 or more boxes of each
   class, in different places, light and weather; pictures with none of them
   help too.
2. **Download training kit** saves the labelled pictures as
   `amaxvms-training.zip`.
3. On a computer with an NVIDIA graphics card, run
   [`packaging/models/train_detector.py`](packaging/models/train_detector.py)
   on the kit (the script says what to install: PyTorch and YOLOX, both
   Apache 2.0). It fine-tunes YOLOX-nano from its COCO weights, checks it
   on every fifth picture, and writes `amaxvms-detector.zip`. A few hundred
   pictures take minutes on a graphics card. The CPU works too, much more
   slowly.
4. **Install model** in the same place uploads it. The server runs it beside
   the built-in detector, on the cameras that look for people and vehicles,
   with the same GPU or CPU as the rest of the AI. What it finds raises
   alarms of its own kind (`forklift`), so it shows in Alarms and Search and
   [rules](#rules) can start on it. **Remove** goes back to the built-in
   detector alone.

| Endpoint | Role | Description |
|---|---|---|
| `GET /api/v1/ai/training` | admin | The training pictures (without the pictures) and how many boxes each class has |
| `POST /api/v1/ai/training` | admin | `{"camera_id": 1}` takes a picture from the camera now. A JPEG or PNG body (`Content-Type: image/jpeg`, `?camera=1` optional) adds one |
| `GET /api/v1/ai/training/{id}/picture` | admin | The picture |
| `PUT /api/v1/ai/training/{id}` | admin | `{"boxes": [{"class": "forklift", "box": [x0, y0, x1, y1]}]}`, as fractions of the picture |
| `DELETE /api/v1/ai/training/{id}` | admin | Removes a picture |
| `GET /api/v1/ai/training/kit` | admin | The training kit (zip, YOLO layout) |
| `GET /api/v1/ai/detector` | viewer | Whether a site detector is installed, its classes and how well it did in training |
| `PUT /api/v1/ai/detector` | admin | Installs the script's `amaxvms-detector.zip` (the body is the zip) |
| `DELETE /api/v1/ai/detector` | admin | Removes the site detector |

`GET /api/v1/cameras/{id}/snapshot` returns a still picture from a camera.

## Access control

Each door shows who came and went, and every alarm at a door comes with
the video of the cameras that watch it. The server gets door events in one
of two ways.

### Systems the server connects to (integration user)

For these the installer makes an integration user on the access control
system, and the admin adds it in **Doors > Access control systems >
Connect a 2N, Paxton Net2 or ACM system** (kind, address, user, password;
**Test** shows what the server finds before saving). The server finds the
doors, follows the events as they happen, reconnects by itself, and
operators get **Unlock** on doors the system lets it open. After a lost
connection or a restart it catches up on the events of up to the last hour
that it missed, from the last event it recorded, and does not report any
event twice. If that last event is ahead of the server's clock (the
system's clock was ahead when it happened), it doesn't catch up that time,
and reports what happens from then on. The password is stored encrypted and is only ever sent to the
address it was entered for: changing the address, or testing a saved
system at another address, needs the password typed again. The system's
HTTPS certificate is trusted the first time and pinned (**Trust new
certificate** after replacing the device).

| System | Integration user | Doors | Events | Unlock | Licence |
|---|---|---|---|---|---|
| 2N IP intercoms and access units | HTTP API account (Services > HTTP API) with System, Switches, Access Control (Monitoring + Control) and Logging (Monitoring) | each enabled switch | live: card, PIN, mobile key, fingerprint, user granted/rejected, door open/closed, door held, forced; missed ones from the device's log | switch trigger | none on 2N OS 2.35+ |
| Paxton Net2 | Net2 operator, plus the Local API client ID | Net2 doors | polled every 3 s: granted, denied, opened, closed, left open; missed ones from Net2's event list | `commands/door/open` | Net2 Local API licence from Paxton (approved integrators) |
| Avigilon ACM | identity with remote (REST) access and REST rights | ACM doors | not yet: ACM sends events through its XML collaboration licence | not yet | ACM REST API licence |

A new door is linked to any camera at the same address (a 2N intercom's
own camera). 2N access events don't say which switch they opened, so they
go to the device's first door. API: `POST /api/v1/access/systems` with
`kind` (`2n`, `net2`, `acm`), `address`, `username`, `password` and, for
Net2, `client_id`; `PATCH /api/v1/access/systems/{id}` (also `disabled`,
`trust_new_certificate`); `POST /api/v1/access/systems/test` checks one
without saving.

### Systems that send events (token)

1. In the app, an admin opens **Doors > Access control systems**, adds the
   system and copies its token (shown once; **New token** replaces it).
2. The system, or a small bridge script, sends each event:

   ```sh
   curl -X POST https://vms.example:7443/api/v1/access/events \
     -H "Authorization: Bearer acs_..." \
     -d '{"door":"12","door_name":"Front door","event":"granted","person":"Jane Smith","credential":"4411"}'
   ```

   `event` is one of `granted`, `denied`, `forced`, `held`, `opened`,
   `closed`. `at` (RFC 3339) is optional; the default is now. A door the
   server hasn't seen is added at its first event.
3. The admin links each door to its cameras (**Edit door**). `forced`,
   `held` and `denied` become alarms on those cameras (kinds `door_forced`,
   `door_held`, `access_denied`), so they show in Alarms and Search, keep
   their video under "keep only events", and can start rules. At a door
   with no camera yet, they are alarms with no camera, so a forced fire
   exit still reaches the operators.
4. Optional: an **unlock address** the server calls with POST to open the
   door, from the access control system's own API. Operators then get an
   **Unlock** button; each unlock is recorded with who did it. The address
   is stored encrypted and never shown again.
5. Optional: **Expect a message every** (`silent_minutes` when adding or
   changing the system, 1 to 10080 minutes, or 0 for no check). The
   server can't see a link to a system that sends its events, so it can't
   tell a quiet night from a system or script that has stopped; with this
   set, the system shows `silent` and the [health page](#system-health)
   raises a problem when nothing comes with its token for that long. A
   system with nothing to report can send `{"heartbeat": true}` with its
   token now and then (the server answers 204), so a quiet site doesn't
   look like a broken link. Systems the server connects to don't take this
   setting: the server watches the connection itself.

Live clients and webhooks get a `door.event` for each event. Users limited
to some cameras only see the doors of those cameras. The list of systems
gives each connected one's `status`, with `last_event_at`, its last door
event since the server started; the [health page](#system-health) shows
every system's state and last door event.

## Integrations

Server settings → Integrations links other systems that report **points**
(detectors, zones, inputs). An active point raises an alarm of its kind on
the cameras it is linked to (or with no camera), a fault raises a "fault"
alarm, and both end when the point returns to normal. Rules can act on
these alarms like any other. Points appear as `point.changed` events.

- **Fire or intruder panel**: most panels have a printer port (RS232). Wire
  it to an IP serial converter (Moxa NPort, USR-TCP232 and similar) set to
  TCP server mode at the panel's baud rate, and give its `host:port`. The
  server reads each printed line and tries the line patterns in order: Go
  regular expressions whose named groups `loop` and `device` (key `L1D12`),
  `zone` (`Z3`) or `point` name the detector, with an action of active,
  normal, fault or reset. A fire panel preset covers common English
  printouts; the dialog can try a line, and the menu shows the last lines
  received to tune patterns against.
- **MQTT**: subscribes to topic filters on a broker (TLS and sign-in
  optional). Each topic is a point; payloads `ON`/`OFF`, `1`/`0`, `alarm`,
  `fault` or JSON `{"state": "active", "text": "...", "kind": "smoke"}` set
  it. With a publish prefix, every server event is also sent to
  `<prefix>/<event type>` as JSON. The server keeps one session on the
  broker for each integration (client id `amaxvms-<id>-...`, clean session
  off), so messages sent with QoS 1 while it was disconnected or restarting
  are handed over when it is back. A QoS 1 message is acknowledged only
  once the server has recorded it. If it can't (the database is busy or
  the disk is full), the server connects again and the broker sends the
  message again; that brings the point's alarms in line even if its state
  was saved the first time. A message that can never be recorded, such as
  one whose topic is too long for a point, is acknowledged and skipped.
  The client id changes with the topics,
  and differs on a server restored from a backup onto another computer.
  Changing the topics or the broker, turning the integration off or
  deleting it drops the old session on the broker, and a message on a
  topic the integration doesn't have sets no point. A message over 256 KB,
  such as a camera snapshot on a wildcard topic, is skipped and logged once
  per topic.
- **HTTP**: other systems call `POST /api/v1/points/events` with
  `Authorization: Bearer int_...` and `{"point": "...", "state": "active"}`
  or `{"reset": true}`.

New points are named after their key; name them, set what they are and link
cameras by tapping them in the list. Renaming a point that is not normal,
changing its kind or its cameras, ends its alarms and starts them again
under what it is now; deleting it ends them.

**Expect a message every** (`config.silent_minutes`, 1 to 10080 minutes, or
0 for no check) suits a panel or system that sends something regularly,
such as a heartbeat or polling line. When nothing comes for that long, the
integration shows `silent` and the [health page](#system-health) raises a
problem. The list of integrations gives `last_message_at`, when it last
sent anything, kept across restarts (saved at most once a minute). When
the server can't save what a serial panel or MQTT broker sent, its
`status` gives `save_error` and `save_failing_since` until a save works
again, and the health page raises a problem. A message that could never be
saved, such as one whose topic is too long for a point, is only logged:
it doesn't count as a failed save.

### External data

Systems such as number plate cameras, tills or weighbridges can send text
records linked to cameras with an HTTP integration's token:

```
POST /api/v1/data
Authorization: Bearer int_...
{"text": "AB12 CDE entering", "fields": {"plate": "AB12CDE", "lane": "1"},
 "camera": "Gate", "at": "2026-12-11T09:30:00Z"}
```

`camera` is a camera's name, or `cameras` a list of ids; `at` is optional
(now). Records are searchable in the app's **Search › Data** (by text, field,
system, camera and time) and play the camera from that moment. Each record is
a `data.received` event, which rules can act on, and is kept as long as the
alarm history.

### Wrong tokens

`/api/v1/data`, `/api/v1/points/events` and `/api/v1/access/events` check
the token first. A request with a valid token is always taken, whatever
else has come from the same address: someone mistyping their password at a
workstation that shares an address with a panel (behind NAT, on the server
computer, or through a proxy) doesn't stop its alarms. Wrong or missing
tokens are counted per address on their own, apart from sign-ins, so a
bridge left on an old token doesn't lock people out of signing in either.
After 5 in 15 minutes, further wrong tokens from that address get 429 with
`Retry-After` until the 15 minutes pass. Each one counted is recorded in
the audit log as `intake.failed` and raises `security.login_failed` with
`data.token`, and the fifth raises `security.login_blocked`, so a rule can
tell someone that a system is sending a wrong token.

## Rules: buttons, times and actions

Besides camera, door, point and system events, a rule can start:

- **When an operator presses its button.** The rule's name is the button;
  it shows in the tile menu of the rule's cameras, or for the whole site in
  the live toolbar. Every press runs the rule, whatever its cooldown.
  `GET /api/v1/buttons`, `POST /api/v1/buttons/{id}/press`.
- **At set times of day** (`time.of_day`), on chosen days.
- **When another system sends data** (`data.received`), from chosen systems
  and containing some text.
- **When a camera is added, removed or changed, or its recording starts or
  stops; when the server starts or is stopping; or when an email a rule
  sent could not be delivered** (`mail.failed`; an email from such a rule
  that fails starts no more).
- **When someone does something the audit log records** (`user.action`),
  by kind: `login`, `logout`, `password`, `settings`, `camera`,
  `bookmark`, `export`, `ptz`, `output`, `door` or `alarm`.

Actions include **Call a URL** with GET, POST, PUT or DELETE, a body and
headers; **Publish an MQTT message** on one of the MQTT integrations;
**Record a camera** for 10 seconds to an hour even when its schedule says
not to (no pre-event recording); **Set a virtual input**, a point of an
HTTP integration other rules can use as a condition; **Play an alert
sound** in every open app, showing the rule's note; **Open a saved view**,
by its name, in every open app that has one; **Restart a camera**; and
**Turn a PTZ camera to its home position**. URLs, bodies, topics and
messages can hold `{rule}`, `{event}`, `{text}`, `{camera}`,
`{camera_id}`, `{kind}`, `{time}` and `{server}`; in a JSON body they are
escaped to fit inside quotes.

## Remote access

Sites can be reached from anywhere without port forwarding, a VPN or
Tailscale. The server keeps a few outbound connections open to a small relay
(`amaxrelay`); an app connects to the relay, which joins the two. TLS runs
end to end inside that pipe, so the relay never sees the video or passwords:
the app checks that the server's certificate matches the site ID in the
address, and normal sign-in and two-factor still apply. Live video tries a
direct peer-to-peer WebRTC path first (the relay answers STUN on UDP 3478 so
both sides learn their public addresses).

Run a relay on any small cloud server with ports 443/tcp and 3478/udp open:

```
amaxrelay new-key > /etc/amaxrelay/key
amaxrelay -domain relay.example.com -join-key-file /etc/amaxrelay/key
```

The easiest way is the Linux installer (`sudo sh amaxvms-…-installer.run
--components relay --relay-domain relay.example.com`), or the
`amaxrelay-<version>-linux-<arch>.deb`/`.rpm` package: it makes the join key
in /etc/amaxrelay/key and runs the relay as the `amaxrelay` service once
`AMAXRELAY_DOMAIN=` is set in /etc/amaxrelay/relay.conf. Releases also
include `amaxrelay-<version>-linux-<arch>.tar.gz` with a systemd unit
(`amaxrelay.service`; set your domain in it). `-domain` gets a Let's
Encrypt certificate by itself; `-cert`/`-key` use your
own instead. Without a join key, any server could use the relay, so `-open`
must be passed to allow that. A request to the relay must be done within 30
seconds (a joined connection then has no limit), and a connection left idle
between requests is closed after 2 minutes.

**Setting up a site (scan a QR code).** On the site, an admin opens
Server settings → System → Remote access and taps **Turn on remote
access**. The server uses the built-in Amax relay
(`relay.DefaultAddress`, `home-relay.bj82.ro:8443`; a build can set another
with `-ldflags "-X github.com/Bucifer6/amax-vms/server/internal/relay.DefaultAddress=relay.example.com"`)
and asks it to join. The page then shows a short code, such as
`3F0A-91BC`, and waits; the relay's owner approves the server showing that
code on the relay's admin page (below), and the page moves on by itself
within seconds. An installer who got a one-time **enrolment code** from the
relay's owner types it under **Enter enrolment code** instead, and the
server joins at once. Once the link is up, the page shows a **QR code**. In
the phone app, **Scan the server's QR code** on the sign-in page (or
Servers → Add a server) reads it and fills in the remote address; then
people sign in with their own account and two-factor as usual. On a
computer, **Copy link for a computer** copies the same link
(`amaxvms://add?relay=…&site=…&name=…`), which can be pasted as the server
address. The QR code holds nothing secret: only the relay, the site ID
(which pins the server's certificate) and the server's name. **Use another
relay** sets any relay, with an enrolment code or its join key. The same as
an API call: `PUT /api/v1/remote` with `{"address": "relay.example.com",
"enrol_code": "K7QD-M2XP"}` (used once, never saved) or `"join_key"`;
`GET /api/v1/remote` answers with `pair_link` (the QR code's link),
`relay_admin` and `status.pending`/`status.match` while waiting.

**The relay's admin page** is at `https://<relay>/admin` (for example
`https://home-relay.bj82.ro:8443/admin`). It opens with the relay's join
key, or with its own key given by `-admin-key-file`; `-no-admin` turns it
off. It lists servers waiting for approval (with their code, name and
address), approved servers (connected now or last seen) with **Remove**,
which cuts a server off at once, and **Make a code**: a one-time enrolment
code, such as `K7QD-M2XP`, that works once within 24 hours. Approved
servers are kept in `sites.json` in the relay's `-data` folder
(`/var/lib/amaxrelay`), so a relay restart keeps them. Servers with the
join key still work as before and don't appear in the list. At most 50
servers wait at once, and a request older than 7 days is dropped. Approval
only decides who may use the relay: each site's own certificate, sign-in
and two-factor keep its video private, whoever runs the relay.

**By hand.** The join key still works: **Use another relay** takes the
relay address and its join key (or `PUT /api/v1/remote` with
`{"address": "relay.example.com", "join_key": "..."}`). The join key is
only sent to the relay it was typed for: changing the address needs it
again, as does the email server's password and an MQTT broker's (up to
v0.19.0 they went to the new address). Turning remote access off and on
again with the same relay keeps it. The page shows the
remote address, such as `relay.example.com/5bdfc49c5df696a24cf8`, which people
can also type in the app instead of the server's local address. The site ID is the
first 20 hex digits of the SHA-256 of the server's certificate.

## Releasing

To publish a release, change `VERSION` (for example to `0.4.0`) in a pull request and merge it. The `auto-release` workflow tags the merge commit `v0.4.0` and builds the server archives (with MediaMTX) and the client apps into a GitHub release. A version that already has a tag is skipped. Publishing a release by hand in GitHub (new `v*` tag) still works too.

### iPhone and iPad

The release has `amaxvms-client-vX.Y.Z-ios-unsigned.ipa`. Apple only lets signed apps run, so sign it before installing: with a free or paid Apple developer account, re-sign it in Xcode or a tool such as Sideloadly or AltStore, or build it yourself from `client/` with `flutter build ipa` and your own signing team. A free account's signature lasts 7 days.

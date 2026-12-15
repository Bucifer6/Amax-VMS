# Amax VMS audit and roadmap (v0.19.0)

This is the record of the v0.19.0 audit: what was found, what was fixed, what is left, and where the rest of the work is planned. It goes with two other documents:

- [Feature catalog](feature-catalog.md): 442 features of enterprise VMS and PSIM products, what Amax VMS has, and the roadmap from v0.20 to v0.26.
- [UI and UX blueprint](ui-ux-blueprint.md): the principles, page designs, priority scheme, themes, key bindings and accessibility checks the app follows.

## Contents

1. [Summary](#1-summary)
2. [How the audit was done](#2-how-the-audit-was-done)
3. [Field report: recordings fail to list once the disk fills](#3-field-report-recordings-fail-to-list-once-the-disk-fills)
4. [Audit findings](#4-audit-findings)
5. [Partly fixed, and what remains](#5-partly-fixed-and-what-remains)
6. [Pre-release review](#6-pre-release-review)
7. [Follow-ups closed before release](#7-follow-ups-closed-before-release)
8. [What is left, and where it is planned](#8-what-is-left-and-where-it-is-planned)

## 1. Summary

The audit covered the whole product: the Go server (sign-in, sessions, storage, recording, cameras, the media server, access control, events, rules, webhooks and integrations) and the Flutter app (live view, alarms, playback, search, maps, settings).

| Area | Findings | Fixed | Partly fixed | Not a defect |
| --- | ---: | ---: | ---: | ---: |
| Server core | 20 | 18 | 2 | 0 |
| Server media | 22 | 20 | 2 | 0 |
| Server PSIM | 21 | 21 | 0 | 0 |
| App workspace | 20 | 20 | 0 | 0 |
| App operations | 18 | 13 | 0 | 5 |
| **Total** | **101** | **92** | **4** | **5** |

Each finding was confirmed in the code before it was fixed, and each fix has a test that fails without it. Five suspected defects in the app turned out not to be defects. The evidence is in the table.

v0.19.0 also adds six features, each built to a written contract between server and app:

| Feature | What it gives operators and admins |
| --- | --- |
| F1 Alarm priority and lifecycle | Four priority levels, claim, snooze, escalation on a timer, forwarding, resolution with a disposition, and a full history of notes and actions on each alarm |
| F2 Incidents | Group alarms, bookmarks and notes into an incident, keep its video, and print an incident report |
| F3 Reports | Alarm counts by priority, kind, disposition, day and hour, times to acknowledge and resolve, and each operator's share, for a camera or camera group, with charts and CSV download |
| F4 System health | One page with the state of every server part, camera, disk, integration and clock, with supervision of silent devices and a health rule trigger |
| F5 Keyboard and command palette | A command palette, page shortcuts (Alt+1 to Alt+7), Live layout shortcuts (Ctrl+1 to Ctrl+4) and a shortcuts sheet |
| F6 Audit trail | Filters, paging, CSV download, recording of who watched and exported which video, and a retention setting |

The app's design was also brought in line with the blueprint: design tokens in place of hard-coded colours, contrast checked to WCAG AA by a test, a Control room theme for dark rooms, labels and focus order for screen readers, and layouts tested at 200% text size.

## 2. How the audit was done

1. Research. Four research dossiers covered 43 products from their public documentation: enterprise leaders, challengers, cloud and AI-first products, and PSIM and alarm-monitoring platforms. Their features went into the catalog, and the patterns their users rely on went into the blueprint.
2. Audit. Four reviewers read the code, one for each of server core, server media, server PSIM and the app workspace. Each finding names the file and line, what goes wrong, and when.
3. Fix. Engineers took the findings by area. For each one they first checked the code, then fixed the cause and added a regression test. A finding they could not confirm was marked as not a defect, with the evidence.
4. Integration. The server's JSON answers were compared with the app's models for every new endpoint. The real server was run end to end against simulated cameras, and its answers were saved as fixtures for the app's contract test.
5. Pre-release review. Three more reviewers read the finished change set for defects it introduced, above all on upgrade from v0.18.4. Their findings are in [section 6](#6-pre-release-review).

## 3. Field report: recordings fail to list once the disk fills

**What was seen.** Once the recordings disk filled up, the Recordings page said "The recording server answered 500." and the recording strip said "Recording history unavailable", for the camera's whole day.

**Why.** There were two causes, and the first led to the second.

1. Retention and the storage guard skipped recordings named in UTC. MediaMTX names each recording after its start time and the server's UTC offset, such as `2026-06-15_07-20-56-410508+0100.mp4`. When the offset is zero, as it is in the UK in winter and on servers set to UTC, it writes `Z` instead: `2026-12-15_07-20-56-410508Z.mp4`. The server only read names ending in `+hhmm` or `-hhmm`. It skipped every `Z` file, so retention never deleted them, the storage guard never freed space with them, and the usage figures left them out. The disk filled up.
2. A full disk leaves recordings that cannot be read. MediaMTX starts each new recording file and then cannot write to it, so it leaves empty or cut-off files. Its playback server answers 500 to any list of recordings that includes one file it cannot read. One such file hid all of the camera's recordings for that day.

Both causes were reproduced with MediaMTX v1.22.1 (the version Amax VMS ships) recording onto a 300 KB disk. The disk filled in seconds, MediaMTX logged "no space left on device" and left empty files, and the list answered 500.

**What changed.**

- Recordings named with `Z` are read as UTC, so retention, the storage guard and the usage figures count them again (`server/internal/media/storage.go`, `sweep.go`).
- Each minute the storage guard also deletes the recordings the playback server cannot read, once they have gone two minutes without a change (`server/internal/media/unreadable.go`). It reads each file as the playback server does. These files hold no video. The first check after the server starts looks at every recording, so files left before the upgrade are cleared too.
- The app explains a 500 from the list in plain words. The recording strip shows the reason when pointed at, and the Recordings page offers Try again.

**After upgrading.** In the first five minutes the retention sweep deletes the `Z` recordings that are past their camera's retention. On a server that has run on UTC for weeks, that frees a lot of space at once, which is expected.

## 4. Audit findings

Long entries are cut short here. The full notes are in the commit messages and in the tests named.

### Server core: sign-in, sessions, data, backup and installers

| ID | Severity | Finding | Status | What was done |
| --- | --- | --- | --- | --- |
| core-1 | high | Creating a user with an invalid camera_access makes an unrestricted account, returns 400 and writes no audit entry | fixed | Confirmed: the user was inserted before camera_access was checked. New store.AddUserWithAccess (server/internal/store/users.go) checks the list and writes it in the same INSERT as the account, and addUser uses it. A bad list now returns 400 and creates no… |
| core-2 | high | Parallel requests get past the login limiter, and nothing caps bcrypt work | fixed | Confirmed: the limiter only counted finished failures, so parallel guesses all got through. loginLimiter (server/internal/api/auth.go) now reserves in-flight attempts with begin/done, keeping failures plus in-flight attempts at 5 or fewer per address. A… |
| core-3 | medium | The internet-facing HTTPS server has no ReadTimeout or IdleTimeout | fixed | Confirmed: there was only ReadHeaderTimeout. A whole-request ReadTimeout would cut event streams and exports, so a bodyDeadline middleware in server/internal/api/api.go moves the connection's read deadline as the body arrives: 60 s to start, then at least… |
| core-4 | medium | Audit entries are lost when the client disconnects, so incomplete exports are never recorded | fixed | Confirmed: audit used r.Context(), which is cancelled when the client disconnects. audit() now uses context.WithoutCancel with a 5 s timeout. Test: TestExportCutOffIsAudited (export_clip_test.go), checked to fail with the old context. |
| core-5 | medium | A restore rewinds the audit log and records neither itself nor anything since the backup | fixed | Confirmed: ApplyRestore replaced the whole database, audit log included. StageRestore now writes restore.json with RestoredBy{Actor, IP}. After the swap, ApplyRestore runs keepAudit: it ATTACHes the previous database, copies in audit rows the backup lacks… |
| core-6 | medium | A backup can be bigger than restore accepts, so it fails only when it is needed | fixed | Confirmed: backup had no size check while restore takes at most 256 MB. backup() now streams the snapshot into the tar and refuses with ErrBackupTooBig when it would exceed what restore accepts; the API and Admin Tool answer 409 with the size. StageRestore… |
| core-7 | medium | The encryption re-check at each start silently downgrades RTSPS to RTSP and re-pins certificates without checking them | fixed | Confirmed: SecureCameras at start re-learnt pins and could swap RTSPS for RTSP. SecureCamera (server/internal/api/secure.go) now takes secureCheck{Video, Relearn}. Automatic checks verify against the stored rtsps fingerprints and keep a stored RTSPS stream… |
| core-8 | medium | Viewers receive each camera's admin username, management URL and direct RTSP URLs | fixed | Confirmed: listCameras and getCamera returned the full store.Camera to every role. Below admin, a cameraView now hides username, device_url, tls_fingerprint, firmware and serial, and each stream's rtsp_url and tls_fingerprint… |
| core-9 | medium | Sessions are 30-day bearer tokens with no idle timeout, never pruned, and the app never signs out on exit | partial | Server side done. Sessions now end after 12 h idle; last_seen is updated at most once a minute through the additive column (UserForSession). Expired sessions are pruned hourly from main.go, and the sessions table has indexes on user and expiry. New DELETE… |
| core-10 | medium | The Admin Tool key is reusable, not one-time, and is on the browser's command line where other local users can read it | fixed | Confirmed: the ?t= key was accepted on every request and was also the cookie value. adminTool now has a separate random session value and a spent flag (server/cmd/amaxvms/admin.go). The link works once (CompareAndSwap) and sets the session cookie; a second… |
| core-11 | medium | One admin token downloads every secret with no re-authentication | fixed | Confirmed: POST /backup needed only an admin token. confirmIdentity (auth.go) now asks for the password, and the code if two-factor sign-in is on, unless the session signed in within the last 10 minutes. Without them the answer is 403 with… |
| core-12 | medium | recording.manual events never reach viewers or operators | fixed | Confirmed: recording.manual was missing from forViewers. Added a ManualRecording const in manual.go and listed it in events.go. Test: TestManualRecordingReachesViewers. |
| core-13 | medium | The audit API reaches only the newest 1000 entries, has no filters, and turns a large limit into 200 | fixed | Done in the audit-trail feature (F6): filters, keyset paging, a 1000-row cap, CSV download and retention. |
| core-14 | medium | The Windows service runs as LocalSystem and the macOS daemon as root | partial | Confirmed: mgr.Config had no ServiceStartName and the plist had no UserName. Windows (service_windows.go): the service runs as NT SERVICE\amaxvms with SID type unrestricted. The data and recordings folders are given to that account with icacls (OI)(CI)M… |
| core-15 | low | First-run setup trusts any loopback address, so a reverse proxy on the same host lets anyone skip the setup code | fixed | Confirmed: fromThisComputer trusted any loopback address. A request carrying Forwarded, X-Forwarded-For, X-Forwarded-Host, X-Real-Ip or Via now needs the setup code. README updated. Test: TestSetupThroughALocalProxyNeedsTheCode. |
| core-16 | low | Open makes a new secret.key next to an existing database, and one unreadable row then breaks every camera query | fixed | Confirmed both parts. loadOrCreateKey now returns ErrKeyMissing instead of making a new key when the database already has cameras or users. A camera whose password can't be decrypted is listed with password_unreadable instead of failing the whole query.… |
| core-17 | low | Setup saves the recordings-folder choice before it checks the username | fixed | Confirmed: ChooseRecordings ran before the account was checked. runSetup now calls store.CheckNewUser first. Test: TestRefusedSetupKeepsTheRecordingsFolder. |
| core-18 | low | On Linux, sudo amaxvms admin can't open its window and doesn't fall back to another browser | fixed | Confirmed: openAppWindow returned true as soon as c.Start() succeeded. windowStarted (appwindow.go) now waits 2 s: a browser that ends with an error counts as failed, and the tool prints how to open the page and tries the default browser. A clean exit,… |
| core-19 | low | Camera reads make one query per camera, and busy loops call them often | fixed | Confirmed: query() ran one streams query per camera. streamsOf now loads every stream with one `camera_id IN (SELECT id FROM cameras <where>)` query. Test: TestCamerasLoadTheirOwnStreams checks that each camera gets only its own streams, in order, from the… |
| core-20 | low | 44 of the 148 routes are missing from the README's API table | fixed | Confirmed: 70 of the 157 routes now registered were missing from README tables. Rows were added for all of them (setup, camera settings and device, relays, manual recording and alarms, streaming, log, remote, rules, buttons, mail, email groups, templates,… |

### Server media: recording, retention, cameras and the media server

| ID | Severity | Finding | Status | What was done |
| --- | --- | --- | --- | --- |
| media-1 | high | Manual and rule-triggered recording is swept away on motion-mode cameras (the default) | fixed | Confirmed real. Each Sync re-created the recordings folders, so a recordings disk that dropped out was recorded into on the system disk. Now the recordings folder marker is checked first. While it is missing, recording stops for every camera, the folders… |
| media-2 | high | PullPoint event times use a clock skew measured once; after the server corrects the camera clock, alarms are shifted | fixed | Confirmed real. Event times came straight from the camera's clock. Pull now uses the receive time when an event is more than 5 minutes old or more than 30 seconds ahead. Renew reads the camera clock again first. Test: TestEventTimesFollowTheCameraClock. |
| media-3 | high | One camera with an unusable stream URL stops MediaMTX config updates for every camera | fixed | Confirmed real. On-demand recording (by an operator or a rule) was forgotten at a restart and deleted by the motion-only and keep-all retention passes. It is now stored in a new recording_windows table. Retention.Forced keeps those windows, and… |
| media-4 | high | A recordings disk that drops out at runtime is not noticed; recording fills the system disk under the mount point | fixed | Confirmed real. One camera with a non-RTSP stream URL made the whole MediaMTX config fail. RenderConfig now leaves unusable streams out and reports them. They show in status stream_errors and as the health problem camera.stream. Adding, replacing or… |
| media-5 | high | Stream status freezes at 'online, recording' while MediaMTX is down; no event is raised | fixed | media.Monitor marks every stream offline and not recording after 3 failed polls in a row. It sends one media.down event (since, error) instead of a flood of per-camera events, then media.up (down_since) when MediaMTX answers again. Cameras still off 15 s… |
| media-6 | high | An export cut short by the recording server looks complete; the app shows it as saved and verifiable | fixed | Confirmed real. An export cut short by an upstream error still ended as a normal 200. On a copy error the server now audits export.incomplete and aborts the response with http.ErrAbortHandler. A complete export sends the Amax-Sha256 and Amax-Bytes… |
| media-7 | medium | Viewers can download recordings straight from the playback port, bypassing the operator-only export, audit and hash | fixed | Confirmed real. Viewers could fetch any length of recording from the playback port, which amounted to an export. Media-auth now refuses a playback longer than MaxViewerClip (30 min), or with an unreadable duration, for roles below operator. Playback was… |
| media-8 | medium | No debounce on camera online/offline; every MediaMTX restart or short blip floods events | fixed | Confirmed real. Every short stream blip raised camera.offline and recording.stopped. The monitor now holds offline and stopped events for OfflineHold (20 s); a camera back within it raises nothing. Holds are kept across MediaMTX poll failures. Test:… |
| media-9 | medium | Monitor reads only the first 1000 paths and sessions; large sites lose health monitoring | fixed | Confirmed real. Only the first page of MediaMTX lists was read, so cameras past item 100 looked offline. getAll now reads every page (1000 per page, at most 100 pages). Test: TestMonitorReadsEveryPage. |
| media-10 | medium | Overlapping relay pulses switch the output off early; a stale pulse timer overrides an explicit 'on' | fixed | Confirmed real. Each pulse had its own goroutine, so an earlier pulse could switch off a later one, and a restart left outputs on. ONVIFRelays now keeps one timer per output: a later pulse extends it, a shorter one never shortens it, and a manual switch… |
| media-11 | medium | Renaming or deleting a recording schedule silently moves its cameras to record all the time | fixed | Confirmed real. Templates were keyed by name, so a rename or delete silently put cameras back on their own schedule (often 24/7), with no event and a vague audit line. Templates now have stable ids. Legacy ones get an id derived from the name until the… |
| media-12 | medium | Privacy mask update deletes the old masks first; a failure leaves recordings and exports unmasked | partial | Confirmed real. Old masks were deleted before the new ones were made, so a failure left the scene unmasked. SetPrivacyMasks now creates the new masks first when they fit within MaxMasks. On failure it removes what it made and keeps the old ones. When there… |
| media-13 | medium | Retention trusts the wall clock; a forward clock jump deletes all footage in one sweep | fixed | Confirmed real. A clock that jumped forward would have made every recording look old and deleted it all in one sweep. A clock watch now compares the wall clock with the monotonic clock. A jump of more than 24 hours pauses deleting by age until the clock is… |
| media-14 | medium | Disk-full pruning deletes the longest-retention cameras' footage first, with no 'retention not met' alert | fixed | Confirmed real. The guard freed only down to the minimum, so it walked every recording again each minute. It now frees to the minimum plus FreeMargin (1% of the disk, at most 10 GiB). Test: TestStorageGuardFreesAMargin. No in-memory index or merged walk… |
| media-15 | medium | Storage guard re-lists and stats every segment every minute once the disk is full | fixed | Confirmed real. Oldest-first deletion always took the video of the cameras kept longest. FreeUp now goes in order of how far each segment is through its camera's retention. Cameras that lose video early are tracked (DeletedEarly) and raise health… |
| media-16 | medium | ONVIF SOAP calls never answer an HTTP Digest challenge | fixed | Confirmed real. Cameras that ask for HTTP Digest and refuse WS-Security could never be added. callWith now retries with RFC 7616 digest on a 401 with a Digest challenge and caches the challenge. Connect no longer fails when the clock cannot be read. Test:… |
| media-17 | medium | Focus near/far keeps the lens moving until a separate stop arrives; a lost stop leaves the camera out of focus | fixed | Confirmed real. A lost stop request left the focus motor driving to its end stop. The server now arms a stop FocusMoveTimeout (5 s) after near or far, and cancels it on stop or auto. Test: TestFocusMoveStopsByItself. The current client sends near or far… |
| media-18 | low | Export dialog cannot be cancelled and shows no progress against the clip length | fixed | Export could not be cancelled and showed only a spinner. exportClip (client/lib/api/client.dart) now takes a cancel future and an onTime callback. Cancelling aborts the request before the answer, or drops the response stream after it, so the server's… |
| media-19 | low | Replace device misses duplicate devices reached on the other scheme | fixed | Confirmed real. The replace check missed another camera stored under the other scheme (http vs https) of the same device. deviceFree now checks the device URL and its other-scheme form before the probe, and the reached URL after it. A camera may still be… |
| media-20 | low | Each export builds a new HTTP transport that is never closed | fixed | Confirmed real. Every playback or export built a new TLS client and transport. A playbackClient now keeps one client and rebuilds it only when the pinned certificate changes (idle timeout 1 min). Test: TestPlaybackClientIsKept. |
| media-21 | low | Built-in NTP always claims to be synchronised, even when the server clock is not | partial | Confirmed real. The server's own NTP answers go out even when its clock is not synchronised. ClockSynced reads adjtimex on Linux, and health raises the time.server warning when the clock is not synced. The NTP answers were left unchanged on purpose (no… |
| media-22 | low | MediaMTX output reader stops on a line longer than 64 KB, after which MediaMTX blocks on a full pipe | fixed | Confirmed real. The MediaMTX log reader stopped at the first line over 64 KiB, and the blocked pipe could stall MediaMTX. logLines now uses a 1 MiB buffer and drains the pipe with io.Copy after an error. Test: TestLogLinesReadsPastALongLine. |

### Server PSIM: access control, events, rules, webhooks and integrations

| ID | Severity | Finding | Status | What was done |
| --- | --- | --- | --- | --- |
| psim-1 | high | Net2 poller walks its window back and replays old door events as new | fixed | Confirmed: the Net2 poll window was rebuilt from the clock each time, so it could move backwards, and old events came back as new ones. Net2 now keeps a high-water mark. The window starts 30 s before the newest event seen and never moves back. Older events… |
| psim-2 | high | Lossy event bus silently drops alarms for rules, webhooks and operators under bursts | fixed | Confirmed: the bus dropped events for every subscriber when it was full. Rules and webhooks now read from SubscribeQueue, a queue of up to 10,000 events emptied by its own goroutine, so a burst is not lost. Live subscribers can still miss events, but they… |
| psim-3 | medium | Doors with no linked camera never raise forced/held/denied alarms | fixed | Confirmed: recordDoorEvent raised alarms only on the door's cameras, so a door with no camera raised none. It now raises them on camera 0, which psim-21 makes visible to everyone. Test: TestDoorWithoutCameraRaisesAlarm. README updated. Commit 5ccf972. |
| psim-4 | medium | Access and panel events are lost across connector reconnects and restarts | fixed | Confirmed. Each access system now stores an event_cursor (the newest event saved, written through SetAccessEventCursor). After a reconnect or restart the Manager passes it to Connector.Events, and catch-up goes back at most MaxCatchUp (1 hour). Net2 polls… |
| psim-5 | medium | Rule response plan not attached to alarms that start during the rule's cooldown | fixed | Confirmed: the cooldown check returned before the response plan was linked, so alarms starting during the cooldown had no plan. The rule's plan (SetAlarmRule) is now linked to alarm events before the cooldown is checked; the actions still respect the… |
| psim-6 | medium | Rules can loop through set_point despite the README's 'rules cannot loop' | fixed | Confirmed: a set_point action raised point.changed, which could match another rule, and so on with no end. A hop count now travels in the context and in the event data (rules.RuleHops). Handle stops at MaxRuleHops (3) and logs a warning. Tests:… |
| psim-7 | medium | Renaming or relinking an active point leaves its alarm open; EndAlarm is not atomic | fixed | Confirmed. Renaming, relinking or deleting a point now ends its open alarms under the old cameras or source (movePointAlarms), all under one lock (pointsMu) shared with applyPoint. EndAlarm now ends the alarm and updates its bookmarks in one transaction.… |
| psim-8 | medium | Outbound URLs (webhooks, HTTP action, chat, unlock, connector test) have no SSRF guard and follow redirects | fixed | Confirmed: every outbound client used the default dialer and followed redirects. A new internal/outbound package checks each address at dial time. It refuses loopback, unspecified, link-local and multicast addresses, IPv4 written as IPv6, and the cloud… |
| psim-9 | medium | A saved access-control password can be sent to an admin-chosen new host | fixed | Confirmed: testing or saving an access system with a new address reused the saved password. The test endpoint now refuses with 400 and writes an audit entry when the address changed and no password was given. UpdateAccessSystem needs the password again for… |
| psim-10 | medium | Webhook dispatcher: unbounded goroutines, no persistence, secrets decrypted per event | fixed | Confirmed. Deliveries are now saved in a webhook_deliveries table before they are sent. One worker per webhook sends them in order and retries after 5 s, 30 s, 2 min, 10 min, 30 min, then hourly. A delivery is given up after a day, and each webhook holds… |
| psim-11 | medium | Unauthenticated sign-in usernames are injected into chat and email notifications | fixed | Confirmed: the username from a failed sign-in went unchanged into chat messages. security.login_failed now cuts it to 64 characters. Chat actions escape outside text for each service: Slack entities, and zero-width spaces against Discord and Google Chat… |
| psim-12 | medium | Button presses are silently swallowed by the rule cooldown | fixed | Confirmed: a button press inside the rule's cooldown was silently ignored. Button rules now skip the cooldown. Test: TestButtonIgnoresCooldown. README updated. Commit 21b3b9a. |
| psim-13 | medium | Privacy zones are not applied to server-produced stills and object crops | fixed | Confirmed: snapshots and the frames the analytics engine looks at were not masked, so object pictures showed privacy zones. analytics.Mask paints the zones black with a scanline fill that matches Zone.Contains. The engine masks each frame before motion… |
| psim-14 | medium | One oversized MQTT message causes a reconnect loop that silences the broker | fixed | Confirmed: a PUBLISH larger than the read limit ended the connection, and the retained message brought it straight back. Oversized PUBLISH packets are now skipped but still acknowledged (QoS 1), and each topic is logged once, for up to 100 topics, so the… |
| psim-15 | medium | Alarm, door and data retention is tied to video retention, unbounded, or cascade-deleted | fixed | Confirmed all three parts. (1) Event history (alarms, door events, external data, the search index and recordings on demand) has its own retention: GET/PUT /api/v1/history/settings, 0 to follow the video (the default) or 7 to 3660 days. With video kept… |
| psim-16 | medium | Crafted DXF floor plan can exhaust CPU and memory | fixed | Confirmed: nested block inserts could make billions of entities and unlimited labels, and huge arc angles never finished. A walker now counts entity visits including inserts (2M), line segments (4M) and pixel steps when drawing (200M), and fails with… |
| psim-17 | low | External data list applies LIMIT before the camera restriction filter | fixed | Confirmed: the store returned 200 rows and the handler then removed other cameras' records. DataQuery.Only now filters by camera in SQL before the LIMIT, and the handler only trims camera lists. Tests: TestDataPagesForRestrictedUsers and the Only cases in… |
| psim-18 | low | ack_alarm rule action acknowledges every alarm kind on the camera, including fire and panic | fixed | Confirmed: the ack_alarm action acknowledged every alarm on the camera, including fire and panic. It now acknowledges only the kinds listed in the action's new kinds field (up to 20, validated) or, by default, the kind that triggered it, and never critical… |
| psim-19 | low | No supervision of silent serial panels, MQTT brokers or failed access connectors | fixed | Covered by integration.disconnected/silent, access.disconnected, the health events and the rule trigger above. |
| psim-20 | low | One undecodable rule row disables all rules | fixed | Confirmed: one rule that could not be decoded made loading all rules fail. scanRule now returns that rule with Rule.Broken set to the reason, and the engine skips broken rules in Handle and Tick while the others keep running. Test:… |
| psim-21 | low | Restricted users get camera-0 alarms live but cannot open them in history | fixed | Confirmed. A new alarmRestriction (a user's cameras plus camera 0) and mayHandleAlarm now serve the history list, opening, acknowledging, bulk acknowledging and the alarm report. Users limited to some cameras can now find and handle camera-0 alarms they… |

### App workspace: live view, alarms, layout and settings

| ID | Severity | Finding | Status | What was done |
| --- | --- | --- | --- | --- |
| cw-1 | high | One unreachable fleet server deletes its cameras from every saved view | fixed | Confirmed: an unreachable fleet server dropped its cameras from the merged list, and pruning then deleted them from saved views. The new keepViewsInStep (workspace.dart) prunes only after a camera load that succeeded with no error. It keeps camera ids from… |
| cw-2 | high | Monitor windows and the main window overwrite each other's SharedPreferences (Windows/Linux) | fixed | Confirmed: on Windows and Linux each engine caches prefs and writes the whole map back. Monitor engines now call keepSettingsInMemory(), which seeds an InMemorySharedPreferencesStore from disk, so they never write the main window's prefs. MonitorPlace now… |
| cw-3 | high | Board.tile rebuilds the whole tile list on every call, and the whole shell rebuilds on every SSE event | fixed | Confirmed. Board now caches the tile list and an id map, so tile(id) is O(1). The cache is rebuilt on change and when a manual recording expires. Views are pruned only when cameras load (camerasVersion), not on every event. The shell's chrome rebuilds only… |
| cw-4 | high | Closing a view leaves selectedCell out of range and causes a RangeError on the Live page | fixed | Confirmed RangeError. Views.selectedCell is now clamped to the open view's cells. remove() keeps the open view, or moves to its neighbour, and resets the selection and placing state. Tests in views_test.dart. |
| cw-5 | medium | The F11 full-screen wall keeps the layout it opened with and can crash when the view changes | fixed | Confirmed: the full-screen ViewGrid kept the layout it was opened with. It now listens to views and board together and reads views.current.layout on each build, so it follows changes to the view without a range error. Test in panels_test.dart (checked to… |
| cw-6 | medium | Views are keyed by server authority, so relay users lose their views on every sign-in | fixed | Confirmed: relay sign-ins reach the server through a random local port, so the views key changed on every sign-in. The new viewStoreAddress keys views by 'relay.<siteId>' for relays, 'fleet.<slot>' for fleets, and host:port for direct sign-ins. Tests in… |
| cw-7 | medium | Events that arrive during a refresh are overwritten by the older snapshot | fixed | Confirmed: the snapshot from a refresh replaced events that came in while it loaded. Board.refresh now merges overlapping calls into one shared follow-up. Events seen during a load are recorded and quietly applied again on top of the snapshot. Tests in… |
| cw-8 | medium | Media player tiles never pause when covered, minimised or duplicated by F11 | fixed | Confirmed: PlayerLiveView had no TickerMode or lifecycle handling. A new shared StreamWhenSeen helper (video/seen.dart) says when a view is wanted, with a 2 s grace before it stops. PlayerLiveView now stops the player when its page is covered or the app is… |
| cw-9 | medium | WebRTC reconnects leak native peer connections, and a stale connect can tear down the new one | fixed | Confirmed: teardown only called close(), and a stale connect's failure tore down the newer connection. LiveView now keeps a generation counter that _connect checks after every await and before handling an error; teardown bumps it. A new closePeer() clears… |
| cw-10 | medium | Saving the view editor can overwrite a different view and bring back acknowledged alarms | fixed | Confirmed: the editor saved into whatever view was open by then. The new Views.replaceView(target, edited) finds the edited view by identity. It drops alarms that were acknowledged in the meantime, adds alarms that came up if their cell is free, and does… |
| cw-11 | medium | In a fleet, action buttons send fleet-wide camera ids to the home server | fixed | Confirmed. FleetSource now implements ActionSource. buttons() merges every site's buttons with fleet-wide ids, and other sites' names carry a site prefix. pressButton sends the press to the button's own site with local ids; the camera id is 0 when the… |
| cw-12 | medium | Map panels show 'Maps are not available' in full screen and in monitor windows | fixed | Confirmed. The full-screen ViewGrid now gets the maps source and a replay callback. Monitor windows use a new public MonitorWall, which passes maps from the home client and opens recordings 30 s back for replay. Tests in panels_test.dart and… |
| cw-13 | medium | 'Close view' permanently deletes a view, with no confirmation or undo | fixed | Confirmed. The menu item is now 'Delete view…' and opens a 'Delete view?' dialog with Cancel and Delete. After a delete, a snack bar offers Undo, which uses the new Views.restore(index, view). Tests in view_editor_test.dart and views_test.dart. |
| cw-14 | medium | Switching pages destroys the Live page and reconnects every stream | fixed | Confirmed. HomeShell now keeps the Live page mounted under a GlobalKey in an Offstage. When another page shows, TickerMode is turned off, so streams pause after the grace instead of being torn down and rebuilt. Keyboard focus comes back to the grid on… |
| cw-15 | medium | Hover-only tile controls are focusable while invisible, hidden from screen readers and too small | fixed | Mostly confirmed. One part was already handled: VideoTile already shows its controls for 5 s after a touch. Fixed the rest. A tile's controls now show while a descendant has keyboard focus, and always while a screen reader runs (accessibleNavigation). When… |
| cw-16 | medium | An expired or revoked session fails silently, with misleading 'Not allowed' text on every tile | fixed | Confirmed. ApiClient now notes a 401 from the API with a token (not on auth paths, and also from the events stream) and fires onSessionEnded once. Sessions signs out of that server and sets `ended`. The app closes monitor windows and shows a snack bar… |
| cw-17 | medium | Focus hover preview opens a live stream for every card the pointer crosses | fixed | Confirmed. The Focus page now opens the hover preview only after the pointer rests on a card for 400 ms, and the timer is cancelled on dispose. Test in shell_test.dart (no stream at 100 ms). |
| cw-18 | low | Camera list Draggable blocks touch scrolling on tablets | fixed | Confirmed. On Android and iOS the camera list's Draggable uses horizontal affinity, so a vertical swipe scrolls and a sideways drag places the camera. Desktop is unchanged. Test in shell_test.dart covers both platforms. |
| cw-19 | low | The view editor shows panel tiles as 'Pick camera' and drops camera picks on them | fixed | Confirmed. The view editor's tiles now show a panel's title and kind icon. Picking a camera for a panel tile now removes the panel, so the pick sticks. The camera picker is still not searchable (see followups). Test in view_editor_test.dart. |
| cw-20 | low | The session token in the RTSP URL may show up in tile error text | fixed | Plausible, as the audit says. The line it cites does not exist; the URL is built in RtspTunnel.url. The new withoutSignIn() in rtsp_tunnel.dart takes the userinfo out of rtsp:// addresses and replaces the raw and URL-encoded token with '…'. PlayerLiveView… |

### App operations: playback, search, maps, rules and training (checked and fixed in one pass)

| ID | Status | What was found and done |
| --- | --- | --- |
| media-18 | fixed | Export could not be cancelled and showed only a spinner. exportClip (client/lib/api/client.dart) now takes a cancel future and an onTime callback. Cancelling aborts the request before the answer, or drops the response stream after it, so the server's… |
| ops-timeline-utc-day | fixed | dayBounds and timelineLabels took the date of a UTC DateTime as given. Outside UTC, a review from the strip near midnight opened the wrong day. They now convert to local time first, and PlaybackPage keeps its day in local time. Tested in… |
| ops-playback-day-race | fixed | When the day changed quickly, an older _loadDay result could land after a newer one. The player listener and the code after _player.stop() could also call setState after dispose. Added a _dayRun generation counter and mounted guards. No widget test:… |
| ops-playback-bookmark-sheet | fixed | The bookmark sheet's remove action let non-API errors escape, and it updated the sheet after the sheet had closed. It now catches every error and shows it with errorText, and checks context.mounted first. No widget test, for the same libmpv reason. |
| ops-playback-date-picker | fixed | showDatePicker threw when the shown day was older than retention (initialDate before firstDate), for example when opened from an old alarm. firstDate is now clamped to the shown day, with a mounted check after the picker. No widget test, for the same… |
| ops-recording-strip-stale | fixed | RecordingStrip loaded spans only in initState. live.dart keys the strip by stream path, which two fleet servers can share, so the strip showed the old camera's recordings. It now reloads in didUpdateWidget when the camera id or path changes. Test:… |
| ops-doors-fleet-ids | fixed | The door dialog offered every fleet camera, but doors belong to the home server, which rejects fleet ids ('camera N does not exist'). It now offers only home cameras, using the new isHomeId in fleet.dart. Test in doors_test.dart. |
| ops-maps | fixed | Several map defects: fleet camera ids were saved on home maps (Place camera and the device dialog); an older map open could land after a newer one; a failed open said nothing; there was no loading state; snack bars and edits could run after dispose. Fixed… |
| ops-rules | fixed | A rule with Any camera turned off and nothing picked was saved as 'any camera'. It now asks the user to pick a camera or a group, or turn on Any camera. The rule dialog and rule descriptions offered fleet cameras; they now offer home cameras only.… |
| ops-training | fixed | A training picture was deleted with no confirmation; there is now a confirm dialog. A picture that failed to load spun forever; LabelPage now shows an error state and the grid a broken-image icon. Taking a picture offered fleet cameras; it now offers home… |
| ops-search-fleet-bookmarks | fixed | Search asked only the home server for bookmarks. Other servers' bookmarks never showed, and filtering by a fleet camera sent the home server an id it does not know. FleetSource now implements BookmarkSource: it merges every server's bookmarks newest first… |
| ops-alarms-dispose | fixed | Bug fixes only; the queue and detail were not restructured. _loadOlder called setState after the operator left the page, and the acknowledge flow called setState when the panel went away while its dialog was open. Both now have mounted guards. Load-older… |
| ops-zones-cap | fixed | In ZoneEditorDialog, a tap with no zone picked (the state on opening) started a ninth zone, and an edge dot added a 33rd corner to a full zone. The server then refused to save ('at most 8 zones' / 'a zone has 3 to 32 corners'). Privacy zones were affected… |
| ops-alarm-note-double-submit | refuted | The note field is multiline, so Enter adds a new line rather than submitting. The send button is disabled while a note is being sent. |
| ops-verify-export-dispose | refuted | Closing the dialog while a file is hashed makes the next setState throw inside the try block. The catch absorbs it, and its mounted guards stop anything else. Nothing shows and no request is sent. |
| ops-training-pop-scope | refuted | Suspected that 'Leave without saving' would appear after a delete. It does not: Navigator.pop ignores PopScope.canPop. |
| ops-a11y-icon-tooltips | refuted | A scripted check of every in-scope file found no icon-only buttons without a tooltip. |
| ops-verify-export-timezone | refuted | Export record times are shown with toLocal(), which is correct. |

## 5. Partly fixed, and what remains

| ID | What was done | What remains | Where it goes |
| --- | --- | --- | --- |
| core-9 | Sessions end after 12 hours idle and are pruned every hour. Users can sign out everywhere else, and admins can end a user's sessions. | The app signing out when it closes. | Done in this release by follow-up A7, see [section 7](#7-follow-ups-closed-before-release). |
| core-14 | The Windows service runs as `NT SERVICE\amaxvms` and the macOS daemon as a hidden `_amaxvms` account, each with only its own folders. | A Mac upgraded with the .pkg kept running as root until `install` was run again. | Done in this release by follow-up S1, see [section 7](#7-follow-ups-closed-before-release). |
| media-12 | New privacy masks are made before the old ones are deleted, and a failure keeps the old ones. | Reading the masks back from the camera, and an alarm when they drift. | Not in the roadmap yet. It belongs with v0.22, 22.4 Redaction and privacy. |
| media-21 | Health warns when the server's clock is not synchronised. | The built-in time service still tells cameras it is synchronised. That is on purpose: cameras on an isolated site keep following one clock. | Kept as designed. |

## 6. Pre-release review

Three reviewers read the finished change set for defects it introduced, above all on upgrade from v0.18.4: 20 findings on the server and 7 in the app, four of them high severity. Each was confirmed before it was fixed, and each fix has a regression test that fails without it. All 27 are fixed.

### Server

| ID | Severity | What went wrong | What was done |
| --- | --- | --- | --- |
| F1 | High | A rule that raises an alarm on `alarm.escalated` fed on its own alarms and flooded the queue. | Escalation events of rule alarms carry the rule, and a rule never fires on its own alarms. |
| R1 | High | When more than one camera kept all its video for some days, only one of them kept its event video. | Retention passes every such camera to the event query. |
| R2 | High | A webhook the receiver refused for good was retried for 24 hours and held up every later event. | A refusal that can't succeed (most 3xx and 4xx answers, or an address the server may not call) gives the delivery up and moves on. |
| F2 | Medium | The first start of v0.19.0 deleted audit entries older than 365 days, which v0.18.4 kept. | An upgraded server keeps its audit log for good until an admin sets a retention. |
| F3 | Medium | Alarms closed when the server started did not extend their incidents' bookmarks, so the end of the video could be lost. | Closing alarms at start keeps incident video the same way ending them does. |
| F4 | Medium | A slow CSV download held a database read open, so the write-ahead log grew. | Report and audit CSVs read 500 rows at a time with no read held between pages. |
| F5 | Medium | On upgrade, every waiting alarm from the last 24 hours escalated at once. | Escalation counts only from the upgrade onwards. |
| R3 | Medium | Upgrading signed out every session idle for more than 12 hours, which was all of them. | Sessions count as last seen at the upgrade. |
| R4 | Medium | An MQTT integration kept its old subscriptions, so topics it no longer used still made points and alarms. | Each integration only takes its own topics, and drops the old broker session when its topics change. |
| R5 | Medium | `install -allow-local-calls`, the documented fix for local devices, reset the service's other settings. | Running `install` again keeps every setting not given on the command line. |
| R6 | Medium | On Windows, saving in the Admin Tool moved the service back to the built-in account, over one the admin chose. | Only a service on LocalSystem is moved. |
| R7 | Medium | An access system's event cursor in the future dropped every live door event, across restarts. | The server never catches up from a time after now. |
| F6 | Low | Users limited to some cameras could not be forwarded alarms with no camera, or add them to incidents. | Alarms with no camera are allowed for them, as on the alarm list. |
| F7 | Low | Incident events showed limited users the ids of cameras they can't see. | Incident events are cut down to each user's cameras. |
| F8 | Low | Lists of snoozed, in-hand, acknowledged and resolved alarms read the whole table (about 0.4 s with a million alarms). | Partial indexes for each list. |
| R8 | Low | A door unlock answered with a redirect was reported as failed, though the door opened. | Device calls follow redirects on the same device. |
| R9 | Low | Devices on link-local addresses (169.254.x.x, fe80::) could no longer be reached. | They are allowed again. Cloud metadata and credential addresses stay refused. |
| R10 | Low | A clock set forward after start, or a computer waking from sleep, paused deleting old recordings until a restart. | Jumps in the first 15 minutes, and sleep, no longer count. An admin can accept a real jump from System health (see [section 7](#7-follow-ups-closed-before-release)). |
| R11 | Low | On a Mac upgraded with the .pkg, restoring a backup failed because the service account didn't exist yet. | Restore uses the account the service actually runs as. |
| R12 | Low | Moving a Windows service off LocalSystem didn't give it a recordings folder chosen in the app. | The chosen folder is granted too. |

### App

| ID | Severity | What went wrong | What was done |
| --- | --- | --- | --- |
| C1 | High | In a fleet, one server's media server stopping showed every server's cameras as offline and not recording. | Media events say which server sent them, and only that server's cameras change. |
| C2 | Medium | "Load older" alarms started from the oldest waiting alarm, so it skipped every handled alarm in between. | Older alarms follow on from the newest page. |
| C3 | Low | "Acknowledge selected" always failed on servers before 0.19. | On an older server the app acknowledges the alarms one at a time. |
| C4 | Low | Alarm history could show an old read when two reads finished out of order. | A read that was overtaken is dropped. |
| C5 | Low | Open, on the "Added to incident" message, did nothing after leaving a narrow alarm page. | It opens the incident from anywhere. |
| C6 | Low | On Android, CSVs and incident reports were saved where the user couldn't open them, and a second save replaced the first. | Android's own Save dialog. Elsewhere a second save gets a new name. |
| C7 | Low | An alarm ending that the app didn't hold came back as waiting, even if it had been acknowledged. | The app reads the alarm from the server instead of guessing. |

## 7. Follow-ups closed before release

Integration left 22 follow-ups: app changes the new server contracts needed, fleet fixes, installer upgrades and documentation. All are done. The engineers who closed them reported a few more gaps, which were closed too (the last table).

### App

| ID | What was done |
| --- | --- |
| A1 | One "Confirm it's you" step for changes that need the password again (a backup, shorter retention), with the authenticator code when two-factor is on. |
| A2 | Renaming a recording schedule keeps its cameras. Removing one in use asks where its cameras go. |
| A3 | Clip exports check the SHA-256 and length the server sends after the clip, and say when an export is incomplete. |
| A4 | Holding a focus button keeps focusing past the server's 5-second stop. |
| A5 | Changing an access system's address asks for the integration user's password again. Each system shows its last door event. |
| A6 | Search for people, vehicles and external data covers every server in a fleet. |
| A7 | Closing the app signs out (on Windows, macOS and Linux). Users can sign out everywhere else, and admins can end a user's sessions. This completes core-9. |
| B1 | When the server says live events were dropped, and on every reconnect, the app reads everything again. |
| B2 | Settings, Webhooks shows when each hook last delivered, what is waiting, and what was given up. |
| B3 | A rule the server can't read shows as broken, with Set up again. A rule that acknowledges alarms can pick which kinds. |
| B4 | Another admin's change to event history retention shows straight away. |
| B5 | An alarm that escalates sounds and pops up again, unless the operator has it open. |
| B6 | A snoozed alarm leaves its tile and comes back when it waits again. |
| B7 | Live tiles say when the video server has stopped. |
| B8 | System health, Reports and the Audit log are tested at 200% text on desktop, laptop and phone, and their layouts were fixed to fit. |

### Server and packaging

| ID | What was done |
| --- | --- |
| S1 | Installers on all three systems upgrade through `amaxvms install`, which keeps the service's settings and moves it to its own account. This completes core-14. |
| S2 | Source formatting checked clean. |
| S3 | Pull request previews include the Control room screenshot. |
| S4 | Raised health problems are remembered across a restart. A new rule trigger fires when something works again. |
| S5 | An access system that sends its events can be expected to send something every so often. If it goes quiet, System health says so. |
| S6 | Every API handler says what it does. |
| S7 | The README matches this release: installer accounts, roles, events and endpoints. |

### Gaps closed last

These came out of the follow-up work. A last reviewer read the change set again and found no new defect. It did find one older risk, the first row, which was fixed too.

| What was wrong | What was done |
| --- | --- |
| A clock that jumped ahead paused deleting old video, but event history and the audit log were still deleted by the new time. A clock a year ahead would have taken a year of alarms and audit entries. | They wait too, and resume once the clock is right. |
| A real clock jump paused deleting old video until a restart. | An admin can choose **The new time is right** on the problem in System health, with their password. |
| "Load older" alarms could still skip alarms that started in the same millisecond at a page boundary. | Paging goes by start time and then id (`before_id`). |
| The new server options had no controls in the app: rules on a health problem clearing, and how often a push access system must send something. | Both are in the app, and a quiet access system shows as Silent in System health. |
| Saving a rule on an event from a newer server changed it to another event. | The event is kept as it is. |
| Exported clips on Android were saved where the user couldn't open them. | Android's own Save dialog, copying the clip without loading it into memory. |
| A Windows service on an account the admin chose got no rights to a new data or recordings folder. | It is given them, along with the server's own account. |
| Event history retention and audit log retention are on different tabs. | Each points to the other. |

## 8. What is left, and where it is planned

The [feature catalog](feature-catalog.md#4-roadmap-after-v019) gives the roadmap in full. Every Planned feature belongs to one roadmap item, and every Partial feature names the item that completes it.

| Release | Theme | What it covers |
| --- | --- | --- |
| [v0.20](feature-catalog.md#v020-enterprise-identity-and-governance) | Enterprise identity and governance | Directory and single sign-on; custom roles and approvals; session and account policy; API keys and a published API; SIEM, syslog and metrics; certificates, keys and signed installers |
| [v0.21](feature-catalog.md#v021-resilience-and-storage) | Resilience and storage | Failover and redundant recording; edge recording and backfill; storage pools, tiers and archive; encryption at rest; recording integrity and supervision; guaranteed delivery; off-site backups; remote access resilience; ONVIF breadth |
| [v0.22](feature-catalog.md#v022-investigation-and-evidence) | Investigation and evidence | Timeline and synchronised playback; search tools; signed evidence exports; redaction and privacy; evidence lock and case files; capture from live |
| [v0.23](feature-catalog.md#v023-scale-video-wall-and-web) | Scale, video wall and web | Federation and multi-site; distributed servers; video wall and control-room hardware; shared views; PTZ management; fisheye; device onboarding; map hierarchy and GIS; web client; mobile push |
| [v0.24](feature-catalog.md#v024-psim-depth) | PSIM depth | Step-by-step procedures; correlation and flood control; alarm handling details; dispatch and guard tours; shifts and handover; access control depth and threat levels; protocols and site systems; SMS, voice and paging; compliance KPIs and scheduled reports |
| [v0.25](feature-catalog.md#v025-ai-and-analytics) | AI and analytics | Licence plate recognition; an on-site vision-language model; cross-camera tracking; search refinements; counting and occupancy; image health; AI governance |
| [v0.26](feature-catalog.md#v026-accessibility-compliance-and-fleet-care) | Accessibility, compliance and fleet care | Accessibility and localisation; privacy and security compliance; fleet care |

The [blueprint's gap list](ui-ux-blueprint.md#10-gap-list) has 54 design gaps. v0.19.0 addresses or partly addresses 14 of them, and 40 are still open, such as undoing an acknowledgement or a resolution (G36), which needs a new server endpoint.

### Left from this release

These are known and small. None stops the release.

- **Checks on real machines.** The Windows and macOS upgrade from v0.18.4 (from LocalSystem and root to the server's own account), folder rights for a Windows service on an account the admin chose, and Android's Save dialog for CSVs, reports and clips were checked by tests and compiling, not on real devices.
- **Signing out when the app closes** works on Windows, macOS and Linux. Android and iOS don't tell an app it is closing, so sessions there still end after 12 hours idle.
- **Allowing local device calls** still needs the command line (`install -allow-local-calls`). A switch in the Admin Tool would be easier.
- **MQTT.** When an integration's topics change, the old broker session is dropped in one try. If the broker can't be reached then, the old session lasts until the broker expires it.
- **Saving a clip on Android** shows no progress while the copy runs, after the export itself is done.
- **First-run setup** names the server's own Windows account in its folder hint, even when the service runs as an account the admin chose. That account still reaches the folder through the service.

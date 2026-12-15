# Amax VMS audit and roadmap (v0.19.0)

This is the record of the v0.19.0 audit: what was found, what was fixed, what is left, and where the rest of the work is planned. Section 9 adds the QA and security check of the released v0.19.0, and the fixes that make v0.19.1. It goes with two other documents:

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
9. [QA and security check of v0.19.0](#9-qa-and-security-check-of-v0190)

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

## 9. QA and security check of v0.19.0

After v0.19.0 was released, six finders checked it again, each from one side: access and sign-in, secrets, untrusted input, code quality, live QA of a running server, and the app. A second agent then checked each finding, by reading the code and running the finder's test or its own, and set its severity. 31 findings were confirmed. Some were found by two finders, so there are 26 distinct ones: 4 high, 13 medium and 9 low. Where two finders found the same defect, its row takes the higher severity. All 26 are fixed, and each fix has a regression test that failed before it. The fixes went in two passes: the first fixed the findings, and the second closed the gaps the first left. After each pass, adversarial reviewers read the fixes for defects they added, and ran the finders' own tests again. Together the passes are 51 commits after v0.19.0 (cf184ae).

### High severity

| ID | What was wrong | What changed | Commit(s) |
| --- | --- | --- | --- |
| LIM-1, INT-1 | Five wrong passwords from one address blocked alarm, door and integration events from it for 15 minutes, even with valid tokens. Behind a reverse proxy on the server computer, anyone could silence every panel. | Intake checks its token first, so a valid token is never refused. Wrong intake tokens have their own limit, and are audited and raised as `security.login_failed` and `security.login_blocked`. | d875eeb |
| INPUT-1, SEC-1 | `amaxvms install` runs as root on every Linux and macOS upgrade, and trusted a file the service's own account can write. Code running as that account could have any folder handed to it, or add lines to the systemd unit, and so become root. | Install gives the chosen recordings folder only when root wrote the choice, and only a plain folder outside system and home folders. Control characters are escaped in the unit and refused at setup. | 3c04c9b |
| APP-1 | The app's live event stream had no watchdog. A connection that died silently still showed Live, and no new alarms arrived. | The app reconnects after 60 s with nothing from the server, which pings every 25 s. A stream given up while it is still opening is closed. | 5b02f0b, e5b896a |
| REST-1 | Restoring a settings backup put back the backup's whole database. Alarms, incidents, bookmarks and exports since the backup were lost, their ids were reused, and the retention sweep then deleted their event video. | A restore replaces only the settings, and keeps the server's history with its ids. If the merge fails, nothing is applied. The app says what a restore keeps. | a042f84, 9c8f922, 9143c92 |

### Medium severity

| ID | What was wrong | What changed | Commit(s) |
| --- | --- | --- | --- |
| AUTH-1 (found twice) | Any admin session, however old, could get round the backup's password check by adding an admin or setting a password, then signing in afresh. Restore and shortening a camera's video retention asked for no password at all. | Changing users, ending their sessions, restoring, and changes that keep less video ask for the password again (and the code), unless the admin signed in within 10 minutes. The app asks for it in **Confirm it's you**. | cdc54ac, 9881df2, 8152a8f, 6eedf87, ec74cce |
| MEDIA-1 (found twice) | Ending a user's sessions, disabling them or taking cameras from them did not stop video they already had open. The media server was told to allow it for up to 30 days. | The server notes which session opened each stream and closes it within seconds once that access ends, with a 30-second sweep for the rest. Video access lasts at most 12 hours past the session's last use, and the app reconnects quietly. | 7d627c9, 3b3ead8 |
| INC-1 | Any operator could reopen a closed incident and take out clips and alarms other people added. Taking out a clip deleted the bookmark keeping its video. | Only the owner or an admin can reopen an incident, and only whoever added an item or an admin can take it out. The app offers these only to them. | 8279e43, ec74cce |
| LIM-2 | Sign-in limits counted each exact address, with no limit per account. One IPv6 /64 gave unlimited password and code guesses, and a flood held up real sign-ins. | IPv6 is also counted per /64, and each account backs off after 5 failures. Places the user signed in from in the last 30 days are exempt, and are read back from the audit log after a restart. | 80b6a29, 51b90ba, ce5a49e |
| QUAL-1, INPUT-5 | The sweep for unreadable recordings deleted any file it could not open or read at that moment, such as during a NAS dropout, including video an incident held. | Only a fault in the file itself counts. A file that can't be read now is kept and shown in System health, and an unplayable file a bookmark holds is moved aside, not deleted. | 6ed5ffa |
| QUAL-4 | When a timed output switch-on ended and the camera didn't answer, the output stayed on, with nothing logged. | The switch-off is kept, also across a restart, and tried again until it works. System health shows a critical problem until the output is off. | 0cacc55 |
| INPUT-2 | A crafted DXF floor plan kept the CPU busy for many minutes. | DXF files are read as a stream, with limits on text and label work. One plan is drawn at a time, with a one-minute limit. When two more are already waiting, another DXF upload is refused before its body is read. | 018852e, ad76035 |
| INPUT-3 | A camera scan of 0.0.0.0 to 255.255.255.255 overflowed the size check, and the server ran out of memory. | Ranges are counted in 64 bits, so any scan over 1,024 addresses gets 400. | e41ee63 |
| APP-2 | One answer that stalled part way blocked every later refresh and reconnect, so live events never came back. | An answer has 45 s to start, then fails only after 45 s with nothing new. A stalled catch-up no longer keeps live events away. | da55692, c90180e |
| APP-3 | Signing out of a server other than the home one, in a fleet of three or more, removed its cameras from saved views for good. | Views keep those tiles, which show "Not signed in to" and the server's name. Only removing the server from the list takes its cameras out. | ba9f00e |
| SEC-3 | For a two-factor user, a stolen session and the password, with no code, could change the password and set up a new authenticator app. | Both need the current code. The app shows a code field for them. | 4e3f6f3, 51da1ba, 8a14482 |
| SEC-4 | The saved email password, MQTT broker password and relay join key went to whatever new server an admin typed, without being entered again. | A saved secret goes only to the server it was typed for. A new server needs it again, or the save gets 400 and is audited. The app asks for it before saving. | 77a8681, eb20997, cd58331 |
| REST-2 | A restore brought back sessions that had been signed out, ended by a password change, or belonged to users disabled since. | A restore ends every session, so everyone signs in again. | a042f84, 9143c92 |

### Low severity

| ID | What was wrong | What changed | Commit(s) |
| --- | --- | --- | --- |
| QUAL-2 | A slow live client that dropped events in a burst was told to reload only when a later event came, so after a burst and then quiet it stayed out of date. | The server tries the reload message again every 500 ms until the client has room. | 0ea301d |
| QUAL-3 | After the clock was set back, a webhook's queue stalled for the size of the error. After a jump ahead, deliveries were given up after one try. | Each wait is capped at that try's own backoff. Clock jumps are left out of a delivery's age, and it is given up for age only once its receiver has failed for a day. | e69dd6d, b14cc04 |
| QUAL-5 | MQTT QoS 1 messages were acknowledged before they were saved, so a failed save or a crash lost the point change or alarm. | A QoS 1 message is acknowledged only once it is saved, so the broker sends it again. System health says when an integration's points can't be saved. | 21025a7, cbcb54c, ba3536b, f9093f3 |
| QUAL-6 | A webhook's worker stopped on a passing error, such as a busy database, and its backlog waited for the next matching event. | It tries again after a growing wait, and stops only when the webhook is removed or turned off. | e69dd6d |
| INPUT-4 | The camera (ONVIF) client followed redirects to any host, past the outbound checks. Email, MQTT and serial connections had no checks. | Camera calls follow redirects only on the camera itself. Email, MQTT and serial refuse cloud metadata addresses. | 1129077 |
| APP-4 | A late answer to your own action replaced newer state, so an alarm someone else had acknowledged came back as waiting. | A late answer is merged with what arrived meanwhile, without undoing it. | 78a196b |
| APP-5 | Viewers were never told the media server had stopped, so their tiles showed cameras online and recording. | The server sends viewers `media.down` and `media.up`, without the media server's address, and their tiles say the video server has stopped. | 4d67448, 3c7761e |
| APP-6 | **Load older** started under one filter added its results after the filter changed, and later pages skipped alarms. | Results asked for under an earlier filter are dropped, and paging starts again. | 26313b8 |
| SEC-2 | The app's certificate pin was not checked when the certificate chained to a trusted authority. A TLS-inspection proxy, or any certificate issued for the server's name, got the session token. | Once a server is pinned, or reached through a relay, no certificate authority counts: every connection, live video and exports included, must show the pinned certificate. | 5b468c9 |

### What the reviews found in the fixes

Each review also traced suspected defects that the code did not bear out, and set them aside. These are the ones it confirmed, each fixed with a regression test that failed before.

| Fix | What was wrong | What changed | Commit |
| --- | --- | --- | --- |
| LIM-2 | The places a user signed in from were kept only in memory. After a restart, about one wrong guess a minute kept the user out from everywhere. | The first check after a start reads the last 30 days of sign-ins from the audit log. | 51b90ba |
| LIM-2 with AUTH-1 and SEC-3 | A signed-in user's own checks (confirming the password, changing it, two-factor) shared the sign-in back-off, so someone guessing at their username held them up. | Checks made with a session back off by that session. | ce5a49e |
| APP-2 | The board listened before it caught up, so a fleet server that had just come back was still treated as down, and its alarms came without sound until the next catch-up. | The fleet follows every server, and one that was down is followed loosely. | c3007b4 |
| APP-1 | Giving up on the event stream while it was still opening left the connection open, and a later failure was an unhandled error. | The stream keeps its request and closes it when it is given up. | e5b896a |
| APP-2 | A 45 s limit on the whole request failed large answers that kept arriving over a slow link. | The limit is 45 s to start, then 45 s with nothing new. | c90180e |
| G-S3 | A message that can never be saved, such as an MQTT topic over 100 characters, raised a critical health problem that could stay up for good. | Such messages are logged, and no longer count as failed saves. | ba3536b |
| G-S3 | The health problem said the broker sends messages again. That is true only for QoS 1; QoS 0 messages are lost. | It says QoS 1 messages come again and QoS 0 messages are lost, so check the points once saving works. | f9093f3 |
| G-S1 | The README told admins to sign in again before deleting an incident or taking video out of one, though the 0.19.1 app already asks. | The README says so. Removing someone else's bookmark in Playback now asks too. | 10b7a1b, 536ae82 |
| G-A7 | The email dialog asked for the password again for a new server even with no user name, so email couldn't move to a relay that needs no sign-in. | It asks only when there is a user name, as the saved password is dropped otherwise. | cd58331 |
| G-A2 | The restore dialog said servers up to 0.19.0 keep everyone signed in. They put back the backup's history and sessions instead. | The dialog and the Restore card say what each server version does. | 9143c92 |
| QUAL-5 | If reading a point back after its save failed, the error was joined with "not found". MQTT took that for a message that can never be saved and acknowledged it, though its alarms were never raised, and the state had already changed, so a resend would have found nothing new. | The point is read back inside the save, so a failed read undoes the change and the broker sends the message again. No test can make that read fail, so this one has none; the existing point and MQTT tests pass. | 1a9e46d |
| G-S1 | The 0.19.1 app didn't answer the password request when an admin removed someone else's bookmark in Playback. | Playback asks for the password through **Confirm it's you**, as the other guarded changes do. | 536ae82 |

### Gap-closing pass

The first pass and its reviews left a few things for later. This pass took 14 of them, five on the server (G-S) and nine in the app (G-A). All 14 are fixed. At the end, every server gate (gofmt, go vet on Linux, Windows and macOS, go test) and every app gate (dart format, flutter analyze, flutter test with 735 passed and 1 skipped) passed.

| ID | What was left | Outcome | Commit(s) |
| --- | --- | --- | --- |
| G-S1 | Changes that keep less video asked for no password: camera retention and recording, schedules, recording defaults, removing a camera, someone else's bookmark, and incident video (the rest of AUTH-1). | Fixed. Each asks for the password again only when it really keeps less video. The README lists what asks and what doesn't. | 8152a8f, 10b7a1b |
| G-S2 | A DXF upload held its whole body, up to 15 MB, in memory while it waited to be drawn (INPUT-2). | Fixed. The server reads the first 2 KB. When three DXF uploads are already held (one being drawn, two waiting), it answers 503 with Retry-After before reading the rest. | ad76035 |
| G-S3 | Nothing in System health said when an integration's points couldn't be saved (QUAL-5). | Fixed. A critical problem names the integration and what is lost, and clears once a save works. | cbcb54c, ba3536b, f9093f3 |
| G-S4 | After a network change, the server moved a camera to any device that took its login, even one that gave no serial number. Video and snapshots could then send that device the password in plain text. | Fixed. A camera moves only on an exact serial number, or the same network card for a camera with none. Otherwise the move ends "unconfirmed", with an audit entry and a health warning asking an admin to check and use Replace. | 201f0c9 |
| G-S5 | A clock jump of less than a day, or one across a restart, could still give a webhook delivery up after one try (QUAL-3). | Fixed. Jumps are left out of a delivery's age, and it is given up for age only once its receiver has failed for a day. | b14cc04 |
| G-A1 | The app couldn't answer the new password request for camera, schedule and recording default changes. | Fixed. Camera settings, removing a camera, schedules and **Record on motion** go through **Confirm it's you**. | 6eedf87 |
| G-A2 | The restore dialog said "Recordings stay", and a restore that needed the password sent the backup twice. | Fixed. The dialog says what a restore replaces and keeps, and what older servers do. The app asks for the password first and sends the file once. | 9c8f922, 9143c92 |
| G-A3 | On a quiet server, the Live pill said Reconnecting until the first event. | Fixed. It shows Live as soon as the server answers. | c2dc6f1 |
| G-A4 | At start, the board read before it listened, so an event in between was lost. | Fixed. It listens first. | 8286441 |
| G-A5 | In a fleet with one server down, the healthy servers were followed live less than half the time. | Fixed. Healthy servers stay followed, a server that is down is tried again on its own, and the board reads it again when it answers. | 3e66d09 |
| G-A6 | The app offered Reopen and Remove to people the server now refuses (INC-1). | Fixed. For anyone else, Reopen is turned off, with a lock icon and a note that only the owner or an admin can reopen it. Remove shows only to whoever added the item, or an admin. Taking video out and deleting an incident go through **Confirm it's you**. | ec74cce |
| G-A7 | The app showed the server's 400 when the email, broker or relay server changed without the secret (SEC-4). | Fixed. The dialogs ask for the secret before saving, and say why. | eb20997, cd58331 |
| G-A8 | If two-factor sign-in was on but the dialog thought it was off, setting up a new app asked for a code the dialog had no field for (SEC-3). | Fixed. The dialog keeps the password and asks for the code from the app in use. | 8a14482 |
| G-A9 | Video closed by the MEDIA-1 changes showed "Reconnecting" or froze, and a tile kept trying after its sign-in had ended. | Fixed. A stream that played for 5 s reconnects once, at once, with no message. A tile whose sign-in has ended stops and says "Your sign-in has ended. Sign in again to watch." | 3b3ead8 |

### Older apps and servers

- **Apps 0.18.x and 0.19.0 with a 0.19.1 server** don't ask for the new password checks. They show the server's message: sign in again, then make the change within 10 minutes. Two-factor users can't change their own password from them, as the server now needs the code. They show the new System health problems, an "unconfirmed" camera move and a busy plan upload as plain messages. A restore signs everyone out, so they show sign-in.
- **The 0.19.1 app with servers 0.18.x and 0.19.0** works. Those servers ignore the password headers and the setup code. Operators no longer see Reopen or Remove for items they didn't add, though those servers allow it. Admins are asked for the email, broker or relay secret when its server changes, though those servers would keep it. A restore asks for the password first, and on those servers puts back the backup's history and sessions, as the dialog says. Viewers on those servers learn that the media server stopped only at their next full reload.
- **Webhooks, MQTT and other integrations** see no API change. A broker gets its acknowledgement after the save, and a reconnect after a failed save.

### Known limits

These were left on purpose, each for the reason given. Each was checked against the code as it stands after the gap-closing pass, and the ones a later commit closed were dropped.

- **Two changes sent at once.** The "keeps less video" check runs before the save, outside its transaction. Two requests sent together can each pass it against the same old settings, so a camera's recording times can be narrowed in two steps with no password. Done one after the other, the second asks. Retention, recording mode, streams and removal can't be split this way, and recorded video is kept. A fix means checking inside the save, which was too risky this close to release.
- **What asks for the password.** Only changes that keep less video. Motion and analytics settings, picture, stream and privacy settings, rules, Replace and network changes can change future recording without it, by design: they change what is recorded or when an event is raised, not what is kept.
- **Copying camera settings.** If only a copy keeps less video and you cancel the password, the camera itself and the copies before it stay saved, but the page still shows the changes as unsaved. Saving again or leaving does no harm; a fix needs the save to report what it saved. Copying to cameras on another fleet server where your password differs asks again until Cancel.
- **Sign-in guessing.** While someone keeps guessing at a username, its owner may not get in from a place they haven't signed in from in 30 days, as each wait lets one check through to whoever asks first. A fair queue per place would put a bound on this. The back-off itself is kept in memory and starts again after a restart. Password checks share one pool of workers, with no fair share per address range. There is no trusted-proxy setting, so behind a reverse proxy every client shares the proxy's address limits.
- **Wrong intake tokens.** A panel or access system refused for wrong tokens shows as `security.login_failed` and `security.login_blocked` events and in the audit log, not in System health.
- **Open video.** Recording downloads from the playback port are single requests and are not cut off. Which session opened which stream is kept in memory, so after a server restart, streams opened before it are covered only by the 12-hour limit until they reopen.
- **WebRTC streams the media server turns down.** The tile checks the sign-in with the API first, so on a slow link the switch to the small stream can take up to 45 s.
- **Live events on one server.** After a dropped stream, the wait before reconnecting goes back to the shortest only once an event arrives, so a stream that keeps opening and failing doesn't reconnect over and over. On a quiet server the wait stays long until something happens. The event connection has no TCP keepalive; the 60-second watchdog finds a dead link.
- **Fleet views.** A fleet server's cameras leave saved views only the next time the app opens its workspace after the server is removed from the list.
- **Camera address changes.** For 4 minutes after an admin switches a camera to DHCP, each device that answers discovery and isn't already a camera gets the camera's login, as an ONVIF digest only. With a weak password, that digest could be cracked offline. The serial number and network card are what the device says they are. The move is kept in memory, so after a restart an "unconfirmed" warning goes and the camera shows as offline. Replace made during those 4 minutes doesn't end the move, so a warning or a "lost" banner can still follow. A camera with neither a serial number nor a network card address must be entered again with Replace after an address change. The app shows "unconfirmed" in its usual error banner, with an icon and the server's message.
- **Saving points.** A serial panel can't send a line again, so a line that fails to save is lost; System health now says so.
- **Mail, MQTT and serial on the server's own computer** are still reached without `-allow-local-calls`, on purpose: a relay or broker on the same computer is a normal setup, and these protocols can't drive a local web service.
- **Webhooks after a restart.** Deliveries that are already a day old are no longer dropped at the first failure. They wait, up to 10,000 per webhook, until the receiver has failed for a day. In a restart loop with a receiver that stays down, they drain about one per day of tries.
- **DXF plans.** Three slow uploads, at the slowest rate the server allows (about an hour for 15 MB), can hold every place and hold up other DXF uploads. Only admins can upload plans.
- **Restoring a backup from another server.** A backup row at an id this server used and has since deleted is dropped. Kept rows keep this server's camera, rule and data source ids, so if the other server used those ids for other cameras, old events show under them. Old audit text that names a moved row's id isn't rewritten. On the same server, the usual undo, the merge is exact.
- **What a restore costs.** A restore copies the server's footage search pictures into the restored database, and the before-restore folder keeps the old one, so on a large site it takes more time and disk than before. A crash between the restore's commit and moving its files would repeat audit entries if it ran again; the window is small.
- **Two-factor codes across a restore.** The last code used is carried over only when the user's id and name match. Otherwise a code given in the last 30 to 90 seconds before the restore could work once more.
- **Windows install.** The recordings folder check and the grant read the folder at different times. The service is stopped while install runs, so this is theoretical.
- **Email turned off.** The app can't tell which server the saved mail password was typed for, so it relies on the server's 400 message.
- **Certificates.** At the first connection, before anything is pinned, a certificate the device already trusts (such as a TLS-inspection proxy's) is taken without asking. Pinning with no trusted authorities was tested on Linux only; macOS, iOS and Windows rely on Dart doing the same there.
- **Not run.** The media player (RTSPS) view's quiet reconnect and its stop once the sign-in has ended share their logic with the WebRTC view and are tested there, but the view itself needs libmpv and wasn't run. Worth a check on desktop: end a user's sessions while their tile plays over RTSPS.

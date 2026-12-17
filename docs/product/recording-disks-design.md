# Several recording disks: build-ready design

Status: final design, ready to build in the order of section 15.
Repository root: /home/user/Amax-VMS. `server/…` and `client/…` are folders under it.
Line numbers are from commit c8d8602. Other work moves them, so each reference also names the function.
MediaMTX references are to v1.22.1 (`github.com/bluenviron/mediamtx@v1.22.1`), written "MTX file:line".

This replaces the first design. A review found 16 problems. Section 2 says how each is now handled. Everything else in the first design that the review did not question is kept.

## 0. Short answer for the user

Yes. An admin opens **Server settings › Recording disks**, chooses **Add disk**, and picks a folder on another drive, local or network. From then on:

- New recordings are spread over all the disks. Each camera stream records onto one disk at a time.
- When a disk fills, is told to stop taking recordings, or drops out, the streams on it move to another disk.
- Playback, the timeline, export and search work the same, wherever the video is.
- When every disk is full, each camera keeps the same share of its retention on every disk, so the oldest video goes first across the disks.
- An existing install keeps working. Its current folder becomes Disk 1 by itself.

What works today with no code change: join disks into one bigger volume in the operating system (LVM, mdadm, ZFS or mergerfs on Linux; Storage Spaces or a spanned volume on Windows; a concatenated AppleRAID set on macOS). Then keep the same recordings folder on that volume.

## 1. Decisions

**D1. Each recorded stream has one home disk at a time.**
- Each recorded stream (`cam<ID>_hi`, `cam<ID>_lo`) has a home disk. MediaMTX gets a `recordPath` per path, the same way it already gets `record` and `recordSegmentDuration` per path (media.go `RenderConfig`, :231).
- MediaMTX applies a `recordPath` change while running. It closes that path's recorder and starts a new one (MTX core/path.go:465-494). Live video is not dropped, unless the old disk hangs (section 4.6).
- Rejected: round robin, because it ignores disk size and camera bitrate.
- Rejected: one stream on two disks, because MediaMTX cannot do it.

**D2. Amax VMS serves recorded video itself, from every disk.**
- MediaMTX's playback server finds a path's files only under that path's one `recordPath` (MTX recordstore/segment.go:126-211). Every `recordPath` must contain `%path` (MTX conf/path.go:574-575), so an alias path cannot point at the same folder. So MediaMTX cannot list or play a camera whose video spans disks.
- The server takes over the playback port (9996) with a Go port of MediaMTX v1.22.1's `internal/playback` and `internal/recordstore`: the new package `server/internal/recordings`. It is about 1,700 lines, MIT licence, notice kept.
- It answers the same `/list` and `/get` requests, with the same JSON, errors, port and certificate (section 8). The app, its playback proxy (client/lib/video/playback_proxy.dart), the relay and export need no change in how they ask for video.
- MediaMTX's own playback server is switched off (`playback: false`).
- Gains: recorded video plays while MediaMTX restarts or is missing; one unreadable segment no longer fails a whole list with 500.
- Rejected: one MediaMTX per disk behind a merging proxy (more processes, and export would still stop at a disk change); copying old video with a moving camera (copies terabytes onto the disk that is full); symbolic links per camera folder (MediaMTX's `WalkDir` and the server's scans skip them).

**D3. The disk list, stream homes and per-disk scan totals live in SQLite as machine state.** They describe this computer's disks, like `install.id`. Backups leave them out. A restore keeps the server's own rows (section 5.4).

**D4. Placement is planned from time, not bytes.** A disk is "full" when it has less than one hour of its own writing left. A stream may be moved onto a disk only if that disk keeps at least six hours of room after taking it. Streams move only for a reason (section 3). A stream remembers its preferred disk, so a disk that comes back late gets its streams back.

**D5. Deleting stays per disk, and early deletion is bounded.** Each disk keeps its own reserve with today's FreeUp order (storage.go `FreeUp`, :150). A full disk's streams move off before its guard runs, whenever another disk has six hours of room for them. So a disk deletes video early only when no other disk has six hours of room left: at most about six hours of the pool's writing is lost early compared with a perfect global order. Once every disk is full, a daily balance step gives each disk a share of the load in proportion to its size, so each camera keeps the same share of its retention on every disk.

**D6. A missing or failing disk stops only its own streams, for seconds.** Each disk is probed every 10 seconds by writing a small file. Its streams move to other disks. A health problem names it. Its video plays again when it is back. The server always starts, even with every disk missing. Today a missing folder stops the whole server (media.go `NewManager`, :587; main.go :368-370).

**D7. Existing installs need no step.** At first start the folder in use becomes Disk 1: the `-recordings` argument, else the `recordings-folder` file, else `<data>/recordings`. A reinstall that points at a folder this server or an earlier install recorded into takes the folder over (section 6.3).

**D8. The service keeps its least privilege.** The server never gives itself rights. If it cannot write to a new folder, the disk waits for access. The app shows advice that fits the disk's file system: a command, a mount line or share rights (section 14.2).

**D9. Disk 1 may be the data folder (`<data>/recordings`).** It is treated like any other disk.

**D10. One disk per space.** Two folders that share free space (one file system, one ZFS pool, one APFS container, one NAS volume) are one disk. Adding the second is refused. If it is found later, the two are planned and cleaned as one space (section 4.5).

**D11. Recorded video does not depend on MediaMTX.** The disks, the recorded-video server and export are built whether or not the MediaMTX binary is found (section 7.3).

**D12. Build in small steps.** Step 1 is the multi-folder reader as a standalone package with no wiring (section 9). Each later step leaves the server working (section 15).

## 2. Decisions on review problems

The review's problems are numbered P1 to P16 in the order they were raised. Each was checked against the code at c8d8602 and against MediaMTX v1.22.1. All 16 were found to be real.

**P1 (critical). Reinstalling onto the same folder left Disk 1 offline for good.**
Fixed by taking the folder over.
- When Disk 1 is created at upgrade, from `-recordings`, or by first-run setup, and the folder's marker already has a `disk:` line, the new row takes that uid. The `server:` line is rewritten to this server's id. The old server id is added to the setting `recording_adopted_servers`. This is logged and audited as `recording_disk.adopt` (section 6.3).
- These three origins already need operating-system rights or first-run setup, so no step-up is asked.
- In the app, "Add anyway" does the same for a folder from another server, with step-up.
- A disk whose marker no longer matches gets the action **Use this folder as it is** (section 10, `use_found`), which also works on a `-recordings` disk. So the admin is never stuck.
- Rejected: putting `install.id` in backups. It would make a restored copy share the MQTT client identity with the original (integrations/mqtt.go:242 relies on separate ids). Adoption covers the restore case: the restored server takes the folder over.
- Test: reinstall with the same `-recordings` folder; the disk comes up online with its old spans listed (section 16.6, `TestReinstallSameFolder`).

**P2 (high). The thresholds broke D5 and caused mass moves back and forth.**
The planner is rewritten (section 3).
- "Full" is time based: room of one hour or less of the disk's own load, or the disk's margin if larger.
- "Pool full" means every disk that takes recordings is full, so it no longer turns true with terabytes free.
- A full disk's streams move only to a disk that keeps six hours of room after taking each one. The rest stay, and the full disk deletes its oldest. The "largest Oldest" fallback is gone.
- Streams that must leave (offline, error, no access, drain, removed) go to the disk with the most time left, or, when the pool is full, to the disk with the lowest demand for its size.
- The plan runs before the guards each minute.
- D5 is restated with its real bound: about six hours of the pool's writing.

**P3 (high). The balance step was a delayed feedback loop.**
The balance now uses a quantity that does not lag (section 3.6).
- Demand W(d) is the bytes needed to hold the retention of the streams homed on d. Capacity Cap(d) is what d can hold. Both change the moment a stream moves.
- The step equalises W ÷ Cap, so no step can overshoot because of video still waiting to age out.
- It runs once a day, off-peak, only when some disk is full. It acts only when the worst disk is more than 20% above the pool's ratio. It moves at most 30 streams, and never a stream that moved in the last 24 hours.
- The `storage.short` text now comes from each camera's real coverage across disks, and names gaps (section 11).
- A 90-day simulation test bounds the moves and the spread (section 16.2).

**P4 (high). Drop-out detection missed the usual failures.**
Three detectors replace the marker stat (section 4).
- A write probe every 10 seconds: create, write 4 KiB, fsync and remove `.amaxvms-probe`, within 5 seconds. Read-only flags and errors map to states: EROFS → `error/read_only`, EIO → `error/io_error`, ENOSPC and EDQUOT → `full`, EACCES → `no_access`, timeout → `error/not_answering`.
- A watch on MediaMTX's log for `[path camN_x] [recorder]` errors, which triggers a probe at once and, if the disk passes but the path keeps failing, moves that stream.
- A freshness check every 30 seconds: a stream that should be recording but whose newest file has not grown for 60 seconds (120 on network disks) triggers a probe, and counts as "not recording" in health even when MediaMTX says it records.

**P5 (high). A hung network disk stalled MediaMTX and the server.**
- Each disk has its own goroutines for probing, guard, retention, unreadable checks and scans. A job still running is skipped, not queued.
- `/system`, `/health/overview` and the disks API read cached snapshots only. No handler touches a disk.
- Stream homes are committed to the database before the configuration is rendered, never while holding the media lock. `makeRecordingFolders` is removed: MediaMTX makes its own folders, and the reader treats a missing folder as empty.
- A watchdog restarts MediaMTX if a moved stream has not started on its new disk within 45 seconds while the old disk is failing (at most once per 10 minutes).
- The reader bounds the goroutines it can leave on a hung disk (8 per disk, plus one that waits to close files) and gives up on a disk after 5 seconds without progress.
- The README recommends `soft` mount options for NFS and CIFS.

**P6 (high). Late mounts at boot scrambled placement for good.**
- Each stream keeps a `preferred_disk_id` next to its home. Moves for a failing disk are temporary and keep the preference. When the preferred disk has been back and writable for 2 minutes, has room, and is not unstable, its streams move back (section 3.5).
- No grace period at start: a stream records on another disk at once, because losing recording is worse than one extra key-frame gap.
- A disk that drops out three times in an hour is "unstable" for an hour: it takes no streams, and a warning names it.
- The systemd unit gains `After=local-fs.target remote-fs.target`.
- The Add dialog warns about desktop-session mounts (`uhelper=udisks2`) and macOS's AutomountDisksWithoutUserLogin, with the fix.

**P7 (medium). The planner's inputs were missing or wrong.**
- Each disk is scanned every 5 minutes by its own worker, whatever the retention settings and clock pause, into `recording_disk_paths` (section 5.1).
- Rate is bytes recorded in the last 24 hours (fewer when the stream is younger) divided by the wall-clock time that covers, so a camera that records 2 hours a day is not counted twelve times over.
- A stream with less than one hour of history uses its known bitrate times the share of the next 24 hours it is scheduled to record. Without a known bitrate it uses 4 Mbit/s for `hi` and 0.5 Mbit/s for `lo`.
- Cameras with recording off, or nothing scheduled in the next 24 hours, have rate 0.

**P8 (medium). A move loses more than "1 to 2 seconds", on both streams at once.**
- A camera's `hi` and `lo` never move in the same pass unless the move is urgent. `lo` moves first and `hi` at the next pass, at least 2 minutes later.
- Non-urgent moves wait up to 10 minutes while the camera has an open alarm or an event in the last 2 minutes. Balancing skips such cameras.
- At most 20 non-urgent moves per pass. Balancing runs off-peak. A stream moved by balancing does not move again for 24 hours.
- The README now says a move loses up to one key-frame interval, longer with dynamic key-frame settings, and gives the server's 1000-frame limit as the worst case.
- Declined: showing every stream's key-frame interval in the Recording disks help. The server does not know it for every camera, moves are rare by design, and the camera settings page already shows it where known.

**P9 (medium). Disks that share free space were not detected.**
- At Add, the folder is refused with `same_disk` when it has the same volume id as a disk in the list. Volume ids: `st_dev` and `f_fsid` on Unix; the same mount source device on Linux; the same ZFS pool; the same APFS container on macOS; the volume GUID on Windows; and, for UNC paths, the server name plus the volume serial number of the share. The UNC case is now defined and cannot fail (section 4.5).
- When the free space of the new folder is within 1 GiB of a disk in the list, a write-and-delete test (512 MiB) decides.
- At run time, two disks whose free space stays within 64 MiB of each other over three scans while it moves are grouped. The planner and the guard then treat the group as one space (one Room, one FreeUp over both folders in global order), and a warning names them.

**P10 (medium). "Give access" could not work on the usual file systems.**
- The file system type is detected (Linux /proc/self/mounts, macOS `f_fstypename`, Windows drive type, UNC path and `GetVolumeInformationW`).
- The `grant` is now an object of kind `command`, `mount` or `share` (section 14.2): a command for POSIX file systems and local NTFS or ReFS; mount options for exFAT, FAT, NTFS-3G and CIFS; NAS-side advice for NFS; and share rights for the account the service really uses on the network (the computer account `DOMAIN\HOST$` for virtual or system accounts, else the account read from the running service).
- `add-disk` and **Give access** refuse to chown or icacls a network folder or a file system without owners, and print the advice instead.

**P11 (medium). Playback did not work without MediaMTX.**
- `media.Disks` and `recordings.Server` are built outside the `FindBinary` branch of main.go.
- `GET /api/v1/media` always returns `streams` and `playback_port`, and adds `recordings_available` and `live_available`. `available` keeps meaning "live video" for older apps.
- The relay maps `playback` whether or not MediaMTX runs.
- Export no longer goes through MediaMTX.
- A test runs playback and export with the MediaMTX binary missing.

**P12 (medium). Sub-second start times would be lost.**
- `recordings.SegmentStart` parses `%f` as six digits and the zone exactly as `recordstore.Path.Decode` does (MTX recordstore/path.go:114-245, `timeLocationDecode` :48-66). Legacy names without a zone are read as local time and listed, on purpose (MediaMTX v1.22.1 would not list them).
- Duplicates are removed only when the same file name is in two folders (the larger file is kept). Starts are never rounded.
- A test compares `/list` output with MediaMTX's on names with microseconds.

**P13 (medium). Export joined across long gaps and /list hid missing disks.**
- Export joins only gaps of at most 10 seconds between segments with identical tracks. A longer gap ends the clip.
- Export first lists the range. If part of it is on a disk that is not connected, it answers 409 `disk_unavailable` unless the app asks for the rest (`partial=1`).
- The clip's real start, end and gaps go into new trailers (`Amax-Clip-Start`, `Amax-Clip-End`, `Amax-Gaps`), the audit text and new `exports` columns.
- `/list` adds `Amax-Unavailable` (disk ids and their known time spans) and `Amax-Skipped` headers. The JSON stays MediaMTX's. The app shades that time as "Disk not connected" and shows a banner.

**P14 (medium). Renaming health keys at upgrade fired false "resolved".**
- In the same transaction that creates Disk 1, the saved raised problems in `health_raised` are renamed from `storage.offline`, `storage.full` and `storage.unreadable` to the same key with `:1`, keeping `since`. Nothing is published.
- This runs before the API's health loop starts, so the renamed key is simply still raised.
- Test: upgrade during a full-disk problem publishes no `health.resolved`.

**P15 (low). The new folder rules refused folders the design promised could be added again.**
- `CheckRecordingFolder` has two modes. **New** applies every rule. **Known** applies to `<data>/recordings`, to folders whose marker carries this server's id or an adopted id, and to legacy markers at upgrade, `-recordings` or setup.
- Known folders skip the system-folder, mount-point, hidden and not-empty rules. (Step 8 review: a third mode, **Give**, for the administrator's tools, which give the folder away as root: New's rules on the path, without `not_empty` and `foreign`; see section 14.1.)
- Upgrade and `-recordings` only read the marker. They never apply the rules for new folders.

**P16 (low). Smaller gaps.**
1. `add-disk` opens the database with `openExisting` and then `own()`s `amaxvms.db`, `-wal` and `-shm`, as `reset` does (cmd/amaxvms/reset.go).
2. `recordings.MediaMTXVersion = "v1.22.1"` is the one version in Go. A test checks every `MEDIAMTX_VERSION:` pin in .github/workflows equals it. From step 3a it also fails if a workflow can resolve `latest` (any line, other than a comment, of a workflow or of packaging/*.sh that names MediaMTX and `latest`), and release.yml:49-50 loses that branch. The reader skips segments whose `mtxi` box version is not 0.
3. Checked in a scratch module with Go 1.26.12: mediacommon v2.10.1 (`go 1.26.0`) and go-mp4 v1.7.4 (`go 1.14`) build and vet on Linux, Windows and macOS. Only MediaMTX itself needs Go 1.27, and we do not import it.
4. Pool totals shown to older apps (`disk.total`, `disk.free`, `min_free`) count only disks that take recordings. `recordings_bytes` counts every connected disk.

## 3. Placement and deletion rules (exact)

The rules are a pure function, `media.Plan`, in server/internal/media/plan.go. It reads a snapshot and returns moves. It does no input or output.

### 3.1 When the plan runs

One coordinator goroutine in `media.Disks` runs the plan:
- every minute, before the per-disk guards (section 3.7);
- 2 seconds after any disk changes state (debounced);
- after an admin change to the disk list;
- after `Manager.Sync` (camera added, changed or removed, schedule, Record now);
- when the log watch or freshness check asks for a move (section 4.3, 4.4);
- once a day for balancing (section 3.6).

### 3.2 Definitions

Units: bytes and seconds. All numbers are constants in plan.go.

| Name | Meaning |
|---|---|
| Reserve(d) | The disk's own `reserve` if set, else `-min-free-gb` (main.go :125), else `MinFree` (5% of the disk, 1 to 50 GiB) |
| Margin(d) | `FreeMargin`: 1% of the disk, at most 10 GiB |
| Room(d) | Free − Reserve − Margin, signed. For a space group (section 4.5), computed once for the group |
| Rate(s) | Expected bytes per second of stream s (section 3.3) |
| Load(d) | Σ Rate(s) over the streams homed on d |
| Days(s) | The camera's retention days, or when it keeps video "until the disk needs the space", the longest retention of any camera and of the default (at least 1), exactly as FreeUp does (storage.go :166-176) |
| W(d) | Σ Rate(s) × 86 400 × Days(s) over the streams homed on d: the bytes d needs to keep their retention |
| Cap(d) | Free + RecBytes(d) − Protected(d) − Reserve − Margin: the bytes of our video d can hold. RecBytes and Protected come from the last scan |
| f(d) | W(d) ÷ Cap(d); f* = ΣW ÷ ΣCap over taking disks |
| Writable(d) | state is `ok`, `full` or `draining` (section 4.2) |
| Takes(d) | mode `record`, Writable, not unstable, not barred for write errors, and has passed the shared-space check |
| Full(d) | Room(d) ≤ max(Margin(d), 3 600 × Load(d)), or the probe hit ENOSPC or EDQUOT in the last minute |
| C | {d : Takes(d) and not Full(d)} |
| PoolFull | C is empty and some disk Takes |
| CanReceive(d, r) | d ∈ C and Room(d) ≥ max(4 × Margin(d), 21 600 × (Load(d) + r)): at least six hours of room after taking r |
| Score(d, r) | Room(d) ÷ (Load(d) + r): seconds until full after taking r (+∞ when both are 0) |
| Busy(cam) | the camera has an open alarm, or an event in the last 2 minutes (supplied by the API layer) |

### 3.3 Rate

Worked out by the coordinator from `recording_disk_paths` (section 5.1), summed over every disk:
- H(s) = min(24 h, now − max(oldest segment start of s, `first_homed` of s)).
- If H(s) ≥ 1 hour: Rate(s) = bytes of s's segments that started in the last H(s) ÷ H(s). Gaps from schedules and from event-only deletion are counted, because the divisor is wall-clock time.
- Else: Rate(s) = B × F. B is the stream's `bitrate_kbps` × 125 (store `SetStreamFormat`, store.go :909), else 500 000 for `hi` (4 Mbit/s) and 62 500 for `lo` (0.5 Mbit/s). F is the share of the 144 ten-minute marks in the next 24 hours at which `Camera.RecordingAt` is true. Record now counts as true for its window.
- Rate(s) = 0 when the camera's recording is off, or `RecordingAt` is false at every mark in the next 24 hours.

### 3.4 Plan(snapshot)

1. **Which streams have a home.** Every hi/lo path the camera records by its `record_streams` choice (`Recorded`, media.go :163) has a home, whatever its schedule. A Record-now camera has one through `withExtra`. A camera with recording off still has a home at rate 0, so Record now can start at once. Rows for paths that no longer exist are deleted.

2. **Classify** each stream s with home h and preferred p:
   - `must` (urgent): no home; h removed; h not Writable (`offline`, `no_access`, `error`); h barred for write errors; s marked by the log watch (section 4.3). Reasons `new`, `removed`, `offline`, `no_access`, `error`, `write_error`.
   - `drain` (urgent): h has mode `drain`.
   - `full`: h is Full, and s is not urgent.
   - `back`: p is set, p ≠ h, and the move-back rule (section 3.5) holds.
   - otherwise `stay`.

3. **Place urgent streams** (`must`, then `drain`), largest Rate first, ties by path name:
   - If p ∈ C and CanReceive(p, Rate): choose p.
   - Else if C is not empty: choose the d ∈ C with the largest Score(d, Rate). Ties within 10%: a disk not holding the camera's other stream, then the lower id.
   - Else, if some disk Takes (PoolFull): choose the taking disk with the smallest (W(d) + Rate × 86 400 × Days) ÷ Cap(d).
   - Else, if h is still Writable (a draining disk, or one barred for write errors): stay on h. For a draining disk, health raises `storage.drain_stuck:<id>`.
   - Else: no home. The path is rendered `record: false` and health raises `storage.no_disk`.
   - After each placement, Load, Room and W of the chosen disk are updated.
   - The pair rule does not apply to urgent moves.

4. **Evacuate full disks** (non-urgent), only when C is not empty:
   - Full disks in id order. On each, streams by Rate, largest first.
   - Target: the d ∈ C with CanReceive(d, Rate) and the largest Score(d, Rate). If none, the stream stays and its disk deletes its oldest as needed (section 3.7).
   - At most 20 non-urgent moves per pass in total, unless the full disk's Room is below 0: then all its streams that have a target may move in this pass.
   - Pair rule: if both of a camera's streams would move in this pass, only `lo` moves now. `hi` is considered again at the next pass, at least 2 minutes later.
   - Busy rule: a busy camera's streams wait, but for at most 10 minutes after they first qualified.

5. **Move back** (non-urgent), with the same 20-move cap, pair rule and busy rule (section 3.5).

6. **Balance**, only when the daily window is open (section 3.6).

7. **Apply**:
   - Save all moves in one transaction on `recording_streams` (`disk_id`, `since`, `reason`, and `preferred_disk_id` per section 3.5). This runs in the coordinator, without the media lock.
   - Then take the media lock, render the configuration from the committed homes, and write it if it changed (section 7).
   - Log one line per move, for example `cam5_hi moves from "Disk 1" to "Disk 2": "Disk 1" is full`.
   - Publish one `storage.disks` event with reason `moved`.
   - Start the post-move watchdog for each stream that left a failing disk (section 4.6).

The plan is deterministic: the same snapshot always gives the same moves. Ties end on path name and disk id.

### 3.5 Preferred disk and moving back

- `preferred_disk_id` is set to the new home on moves for `new`, `full`, `drain`, `removed`, balance and admin changes.
- It is not changed on moves for `offline`, `no_access`, `error` or `write_error`. Those moves are temporary.
- A `back` move from h to p happens when all of these hold:
  - p has been Writable for 2 minutes without a break;
  - p is not unstable;
  - CanReceive(p, Rate(s));
  - the stream's current home h is not p.
- If p has been Writable for 2 minutes but cannot receive, the preference is given up: `preferred_disk_id` becomes h. So streams return only in the minutes after a disk comes back, never days later.
- A removed disk's preference is cleared (`ON DELETE SET NULL`).

### 3.6 Daily balance

- Runs at the first plan pass after 02:00 local time, or at any pass when the last balance (`recording_balance_at` setting) was over 26 hours ago.
- Only when some taking disk is Full. While no disk is full, there is nothing to balance: each disk simply fills.
- Among taking disks with Cap > 0: A = the largest f(d) that has streams; B = the smallest f(d). If f(A) ≤ 1.2 × f(B), or A = B, do nothing. (As built in step 6: the first design compared f(A) with 1.2 × f*, which leaves a small disk far below f* beside a large one just above it.)
- Candidates: A's streams that did not move in the last 24 hours, whose camera is not busy, and whose camera's other stream is not moving in this pass. Order: Rate × Days, largest first.
- Move candidate s to B when f(B) after the move stays ≤ f*. Otherwise try the next, smaller one.
- Stop when f(A) ≤ 1.05 × f(B), or after max(10, 10% of A's streams) moves, capped at 30.
- One A→B pair per day. Save `recording_balance_at`.
- Why this converges: W and Cap change at once when a stream moves, so the next day's step sees the true state and cannot swing back. Video already on A still ages out by retention, which only makes A's Cap rise. In steady state each disk keeps the same share 1 ÷ max(f*, 1) of each camera's retention, which is FreeUp's "used" order across the pool.

### 3.7 Deleting

- **Guard** (each minute per space, in that space's own worker, after the plan pass):
  - If Free < Reserve, run `FreeUp(roots, Reserve + Margin, …)` over the folders of the space (usually one disk).
  - FreeUp's order is unchanged: furthest through its camera's retention first, then oldest, then path. Bookmarks and incidents stay protected.
  - FreeUp takes several folders and merges their segments, so a space group is cleaned in one global order.
  - The newest segment of a path is protected only on that path's home disk. On other disks, only segments changed in the last 2 minutes are protected (`segmentIdle`, unreadable.go :18).
  - `storage.pruned` is published per disk.
- **Retention sweep** (every 5 minutes per online disk, in that disk's worker): `ApplyRetention` runs on each disk's folder, unchanged (sweep.go :147). The clock-jump pause stays global.
- **Unreadable cleanup** runs per disk, each with its own `unplayable` folder and watermark. The retry filter compares with each disk's folder. `SetAsideRecordings` returns every disk's `unplayable` folder that holds files.
- **Scan** (every 5 minutes per readable disk, section 5.1) runs whatever the retention settings or clock pause.

### 3.8 Worked example (the user's case)

- Disk 1 (4 TB) is full and deletes every minute. 50 cameras write 2 TB a day. The admin adds Disk 2 (8 TB, empty).
- Disk 2 passes the checks and the shared-space test.
- At the next pass Disk 1 is Full and Disk 2 can receive (six hours of 2 TB a day is 0.5 TB). Disk 1's Room is below 0, so the cap does not apply: all 50 `lo` streams move at once and the 50 `hi` streams 2 minutes later. Busy cameras wait up to 10 minutes.
- Disk 1 stops growing and stops deleting early. Its video plays and expires by retention.
- Disk 2 fills in about 4 days. By then retention has freed about 0.5 TB on Disk 1, so some streams move there. Soon both disks are full.
- From then on, the daily balance moves streams until Disk 1 carries about a third of the load and Disk 2 two thirds. Both then hold about 6 days (12 TB ÷ 2 TB a day). Health says the 30-day retention is not met and suggests another disk.

### 3.9 Gap at a move

- MediaMTX starts the new file at the next key frame (each recorder instance has a new stream id; MTX recorder/recorder_instance.go:44). So a move loses up to one key-frame interval of that stream.
- With a fixed 1 to 2 second interval that is 1 to 2 seconds. With dynamic intervals (Axis Zipstream, idle-scene modes) it can be much longer. This server allows up to 1000 frames, 40 seconds at 25 frames per second (camera_settings.go :643).
- The other stream of the camera keeps recording during a non-urgent move (pair rule).
- On the timeline a move looks like a recorder restart: two spans. The player already moves on to the next span.

## 4. Disk checks and failures

### 4.1 Probe

Every 10 seconds each registered disk's prober runs, in its own goroutine:
1. Lstat the folder. Missing → `offline/missing_folder`. A symbolic link → `error/link`.
2. Read the marker (at most 4 KiB) and compare it with the row (section 6.1). Missing → `offline/missing_marker`. Different disk → `offline/wrong_disk`.
3. `statfs` (Windows `GetDiskFreeSpaceExW` and `GetVolumeInformationW`): total, free, and the read-only flag (`ST_RDONLY`, `MNT_RDONLY`, `FILE_READ_ONLY_VOLUME`).
4. Write probe, only when steps 1 and 2 pass: open `.amaxvms-probe` (create, truncate, 0600), write 4 096 random bytes, fsync, close, remove.

The whole probe has a 5-second deadline. A probe that has not returned marks the disk `error/not_answering`. No new probe starts until the stuck one returns. So at most one goroutine per disk can be stuck.

Errors map to states:

| Result | State / reason |
|---|---|
| ENOENT on the folder; Windows `ERROR_PATH_NOT_FOUND`, `ERROR_BAD_NETPATH`, `ERROR_NOT_READY` | `offline/missing_folder` |
| Marker missing | `offline/missing_marker` |
| Marker of another disk | `offline/wrong_disk` |
| EROFS, read-only flag, `ERROR_WRITE_PROTECT` | `error/read_only` |
| EIO, ENXIO, ENODEV, ESTALE, `ERROR_DEV_NOT_EXIST`, `ERROR_NETNAME_DELETED` | `error/io_error` |
| ENOSPC, `ERROR_DISK_FULL` | `full/no_space` (Full forced for 1 minute) |
| EDQUOT | `full/quota` (Full forced for 1 minute) |
| EACCES, EPERM, `ERROR_ACCESS_DENIED` | `no_access` |
| Deadline passed | `error/not_answering` |

- A disk becomes bad on the first failing probe. The first probe after the server starts, or after the disk's path changes, decides at once either way.
- It becomes good again after three passing probes in a row (30 seconds).
- Each change from good to `offline` or `error` counts as a drop-out. Three drop-outs within 60 minutes make the disk **unstable** until 60 minutes after the last one: it takes no streams and gets none back, and health warns (`storage.unstable:<id>`).

### 4.2 States

A disk has a `mode` (`record` or `drain`, set by the admin) and a `state` (worked out by the server). The state shown is the first that applies:

| State | Meaning | Reasons |
|---|---|---|
| `offline` | The folder or its marker is not there, or another disk is | `missing_folder`, `missing_marker`, `wrong_disk` |
| `error` | It is there but fails | `read_only`, `io_error`, `not_answering`, `write_errors`, `link` |
| `no_access` | The server cannot write to it | `no_access` |
| `draining` | mode is `drain` and it works | |
| `full` | Full(d) | `full`, `no_space`, `quota` |
| `ok` | It works | |

- Readable (the reader may read it): every state except `offline` and `error/not_answering`.
- Writable: `ok`, `full`, `draining`.
- `offline_since` is saved in `recording_disks`, so "since" survives a restart.
- As built in step 4, `error/link` applies only to disks added by the app or a tool, and `full` has no Load term until step 6 (section 15, step 4).

### 4.3 Log watch

`logLines` (media.go :839) already sees every MediaMTX line. A new callback parses, after stripping colour codes:

```
ERR [path cam12_hi] [recorder] <message>
```

- Any such line triggers a probe of that path's home disk at once (at most one extra probe per disk every 2 seconds). As built in step 6, only a failure on the recording's file or folder counts; the camera's and the codec's errors are ignored (section 15, step 6).
- If the probe passes but the same path logs 3 or more recorder errors within 60 seconds, the stream is marked `write_error` and moves (urgent). Its preference is kept.
- If 2 or more streams of one disk are marked `write_error` within 5 minutes, the disk is barred for 1 hour: state `error/write_errors`, and health raises `storage.write_errors:<id>`.
- A write refused for want of space or quota (ENOSPC, EDQUOT and Windows's disk-full errors, as MediaMTX logs them) says the disk is full, not that it fails: as built, it makes the disk `full` for a minute, as the probe's would, and counts towards neither the stream's errors nor the disk's marks.

### 4.4 Freshness

Every 30 seconds, for each stream that has a home, should be recording now (`RecordingAt` or Record now) and whose camera's source is ready (the Monitor, status.go):
- The coordinator keeps the newest segment file it knows of for each path. It stats that file. If its modification time is older than 60 seconds (120 seconds on a network disk, because of attribute caching), it reads the folder once to look for a newer segment.
- If there is none, the stream is stale:
  - its home disk is probed at once, and a failing probe moves it as in 4.1;
  - health counts the camera as not recording: `recording.stopped:<cam>` (health.go :676) is raised even though MediaMTX says it records, with the detail "MediaMTX says it records, but no new video has reached “Disk 2” for 2 minutes. Check the disk and the server's log."
- MediaMTX writes a part every second (`recordPartDuration: 1s`), so a working recording updates the file every second.

### 4.5 Shared space

**Volume id** (`media.VolumeID`, in disks_unix.go, disks_linux.go, disks_darwin.go and disks_windows.go). Two folders are the same space when any of these match:
- Unix: `st_dev` of the folder, or `statfs` `f_fsid`.
- Linux: the mount source device in /proc/self/mounts; for `zfs`, the pool name (the part of the source before the first `/`); for `fuse.mergerfs`, any shared branch.
- macOS: the APFS container (`f_mntfromname` `/dev/diskNsM` → `diskN`).
- Windows, local: the volume GUID from `GetVolumePathNameW` and `GetVolumeNameForVolumeMountPointW`.
- Windows, UNC `\\server\share\…`: `unc:<lower-case server>:<serial>` where serial is `GetVolumeInformationW` on `\\server\share\`. If that call fails, the id is `unc:<server>\<share>`, which never matches another share. It never fails the Add.

**Add-time test.** When no volume id matches but the new folder's free space is within 1 GiB of a listed disk's:
1. Pause that disk's guard and retention worker (they wait, at most 30 seconds).
2. Sample free space of both. Write 512 MiB of random data to `<new>/.amaxvms-space-test`, fsync.
3. Wait until the new folder's free space has dropped by 384 MiB (at most 10 seconds; ZFS and NAS volumes update late). Sample both.
4. Remove the file. Wait until the new folder's free space has risen by 384 MiB (at most 10 seconds). Sample both.
5. If the listed disk's free space rose by at least 256 MiB in step 4, they share space: refuse with `same_disk`.
6. Resume the workers. The new folder needs 2 GiB free for the test. The test uses the delete step because other writing can only lower free space, never raise it.

**At run time.** Each scan samples free space of all connected disks within one second. Two disks whose free space is within 64 MiB at three scans in a row, while it changed by more than 1 GiB between those scans, form a **space group** (`space_group` column = the lower id). The planner treats the group as one disk for Room, Full and Cap. New streams in a group go to its lowest-id member that takes recordings. The guard runs one FreeUp over all members' folders. Health warns `storage.shared_space:<id>`. An admin who removes one of the folders ends the group.

### 4.6 Hung disks

- **Per-disk workers.** Each disk has a prober and a maintainer goroutine. The maintainer runs guard, retention, unreadable checks and the scan in turn. A job that is still running when its next turn comes is skipped and logged once. A hung disk stops only its own jobs.
- **Snapshots.** Probers and scanners publish a `DiskSnapshot` (state, reason, total, free, read-only flag, per-path usage, scan time). `/system`, `/health/overview` and `/recording-disks` read only these. `usageCache` (system.go :31) and the inline `DiskSpace` calls in system.go :117 and health.go :776 are removed.
- **Lock order.** The coordinator commits homes to SQLite, then takes the media lock only to render and write the configuration. `syncLocked` (media.go :639) no longer creates folders: `makeRecordingFolders` (:732) is removed. MediaMTX creates each folder when it starts a segment.
- **Watchdog.** After a stream moves away from a disk in state `error` or `offline`, the coordinator waits 45 seconds. If the stream's source is ready but no segment on its new disk has been written since the move, it restarts MediaMTX: `Manager.Restart(reason)` cancels the current run's context, so `exec.CommandContext` kills the process. NFS waits have been killable since Linux 2.6.25. At most one such restart per 10 minutes; a second need inside that window raises `recording.stopped` instead.
- **Reader.** At most 8 file operations per disk folder at once, across all requests. A request that waits 5 seconds without progress on a folder gives up on it and reports that disk as unavailable (section 8.4).
- **README.** NFS recording mounts should use `soft,timeo=50,retrans=2,nofail,_netdev`. CIFS mounts are `soft` by default on current kernels; add `nofail,_netdev`.

## 5. Data model

### 5.1 Tables

New file server/internal/store/disks.go. Its schema is added to the schema list in store.go (:155), like the others.

```sql
CREATE TABLE IF NOT EXISTS recording_disks (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,  -- never reused: health keys and events name it
  uid           TEXT NOT NULL UNIQUE,                -- 16 lower-case hex; also the marker's disk: line
  path          TEXT NOT NULL UNIQUE,                -- absolute, cleaned; Go also checks case-insensitively on Windows and macOS
  label         TEXT NOT NULL DEFAULT '',
  mode          TEXT NOT NULL DEFAULT 'record' CHECK (mode IN ('record','drain')),
  reserve       INTEGER CHECK (reserve IS NULL OR reserve >= 0),  -- bytes; NULL = server default
  origin        TEXT NOT NULL CHECK (origin IN ('first','flag','setup','app','tool')),
  added_at      INTEGER NOT NULL,                    -- unix ms
  added_by      TEXT NOT NULL DEFAULT '',
  offline_since INTEGER,                             -- unix ms while not connected or failing
  fs_type       TEXT NOT NULL DEFAULT '',            -- ext4, ntfs, cifs, apfs, …
  network       INTEGER NOT NULL DEFAULT 0,
  space_checked INTEGER,                             -- unix ms it passed the shared-space check; NULL = not yet
  space_group   INTEGER                              -- lowest disk id it shares space with; NULL = alone
);

CREATE TABLE IF NOT EXISTS recording_streams (
  path              TEXT PRIMARY KEY,                -- cam<ID>_hi or cam<ID>_lo
  disk_id           INTEGER REFERENCES recording_disks(id) ON DELETE SET NULL,
  preferred_disk_id INTEGER REFERENCES recording_disks(id) ON DELETE SET NULL,
  since             INTEGER NOT NULL,                -- unix ms of the last move
  first_homed       INTEGER NOT NULL,                -- unix ms it first got a home
  reason            TEXT NOT NULL DEFAULT ''         -- new, full, drain, removed, offline, no_access, error, write_error, back, balance, admin; retired (as built in step 6)
);

CREATE TABLE IF NOT EXISTS recording_disk_paths (
  disk_id         INTEGER NOT NULL REFERENCES recording_disks(id) ON DELETE CASCADE,
  path            TEXT NOT NULL,
  files           INTEGER NOT NULL,
  bytes           INTEGER NOT NULL,
  protected_bytes INTEGER NOT NULL DEFAULT 0,        -- in bookmarks and incidents
  oldest_ms       INTEGER,                           -- start of the oldest segment
  newest_ms       INTEGER,                           -- start of the newest segment + 10 min, or its mtime if sooner
  day_bytes       INTEGER NOT NULL DEFAULT 0,        -- bytes of segments that started in the last 24 h
  scanned_at      INTEGER NOT NULL,
  PRIMARY KEY (disk_id, path)
);
```

- The store already opens SQLite with `foreign_keys(1)` (store.go :200), so `SET NULL` and `CASCADE` work.
- Settings keys (machine state): `recording_adopted_servers` (JSON array of server ids) and `recording_balance_at` (unix ms).
- `exports` gains three columns by `addColumn` (store.go :324): `asked_start_ms INTEGER`, `asked_end_ms INTEGER` and `gaps TEXT NOT NULL DEFAULT ''` (JSON array of `{"from","to"}` in RFC 3339). From now on `start_ms` and `end_ms` hold the range the file really covers. Old rows have NULL asked columns, which means the asked range equals the covered one.

### 5.2 Store API

- `RecordingDisks(ctx)`, `RecordingDisk(ctx, id)`, `AddRecordingDisk(ctx, *RecordingDisk)`, `UpdateRecordingDisk(ctx, id, DiskPatch)`, `RemoveRecordingDisk(ctx, id)`.
- `SetDiskOffline(ctx, id, *time.Time)`, `SetDiskSpaceGroup(ctx, id, *int64)`, `SwapDiskPaths(ctx, a, b)`.
- `StreamHomes(ctx)`, `SetStreamHomes(ctx, []StreamHome)` (one transaction).
- `DiskPaths(ctx)`, `SetDiskPaths(ctx, diskID, dir, []DiskPath, scannedAt)` (replaces the disk's rows; in the same transaction it saves nothing, `ErrDiskMoved`, when the disk is no longer at `dir`, the folder that was scanned, as after a swap or a move while the scan ran).
- `EnsureFirstDisk(ctx, FirstDisk)`: only when the table is empty. One transaction: insert Disk 1 with the given uid, add adopted server ids (with the `recording_disk.adopt` audit entry), home every recorded stream on it with `first_homed = now`, and rename the raised health keys (section 11.3). The store does not import media, so `FirstDisk.Streams` carries the recorded stream paths (`media.RecordedPaths`). The id comes from AUTOINCREMENT rather than being forced to 1: it is 1 on every upgrade and new server, and if every disk was once removed the next first disk still gets a new id, so an id is never used twice. The health rename uses the id the row got.
- `SetFirstDisk(ctx, FirstDisk)`: for first-run setup, only while setup is still needed (no user yet and at most one disk; `ErrSetupDone` otherwise). Same transaction. The one row made at start is updated in place, keeping its id, with the new path, uid and origin `setup`; its `recording_disk_paths` rows go, as they described the old folder.
- `AddFlagDisk(ctx, *RecordingDisk, adopted)`: adds a `-recordings` folder that is not listed (origin `flag`). One transaction: the disk, the adopted server id and the `recording_disk.adopt` audit entry, as `EnsureFirstDisk` does, so the disk is never saved without the server it came from.
- `RenameDiskProblems(ctx, id)`: the health rename of section 11.3 on its own. It changes nothing when no bare key is raised.
- `AdoptedServers(ctx)`, `AddAdoptedServer(ctx, id)`, `RecordingBalanceAt(ctx)`, `SetRecordingBalanceAt(ctx, t)`.
- `DiskProblemKey(key, id)` makes a per-disk health key (`storage.full:1`), shared by the rename and api/health.go.
- media/firstdisk.go wraps these for main.go: `StartRecordingDisks` (section 6.3, steps 1 to 7) and `SetupRecordingDisk` (first-run setup). They read and write the marker, which the store does not touch.

### 5.3 Migrations

- The three tables are created by the schema list. No data migration: Disk 1 is created by `EnsureFirstDisk` at first start (section 6.3).
- `exports` columns by `addColumn`.
- A downgrade to v0.19.x ignores the new tables. It records into the folder named by `recordings-folder` or `-recordings`, which the new version keeps up to date for Disk 1 (section 14.3). Video on other disks is not shown by the old version.

### 5.4 Backups and restores

- `trimSnapshot` (backup.go :199) adds `DELETE FROM recording_disks`, `recording_streams` and `recording_disk_paths`, and deletes the settings `recording_adopted_servers` and `recording_balance_at`.
- `trimSnapshot` deletes from a table only when the database has it, as `BackupFolder` can read a database the new version has not opened yet.
- `mergeRestore` always deletes the backup's rows of the three tables and its two settings, even from a backup made by hand that has them, before `keepState` runs. `keepState` (restore.go :290) then copies in the server's own from `old` (by `sharedColumns`, skipped when `old` has no such table).
- The `recording_disks` id sequence is machine state too. `trimSnapshot` deletes its `sqlite_sequence` row, and `mergeRestore` deletes the staged database's row with the backup's disk rows, so `keepState` takes only the server's own sequence from `old`. A restored server with no disk of its own (a restore into a data folder the server has not run in yet, or one staged by 0.19.x and applied after the upgrade) makes Disk 1; one with disks numbers the next after its own.
- Recordings stay out of backups.
- Restoring onto a new computer: the new server keeps its own disks. The old recording folder is added from the app; its marker is foreign, so "Add anyway" adopts it (section 6.3).

## 6. Markers, folder rules and adoption

### 6.1 Marker

The marker `.amaxvms-recordings` (recdir.go) keeps its first line. New markers add two lines:

```
Amax VMS records video into this folder. Keep this file: without it the server will not record here.
server: 3f9a1c0d5e7b2a41
disk: 6c1e0b9a2f4d8e73
```

- `server:` is `store.InstallID` (store.go :843). `disk:` is `recording_disks.uid`.
- New `ReadMarker(dir) (Marker, error)` and `WriteMarker(dir, Marker) error` in recdir.go. `WriteMarker` writes a temporary file and renames it.

Matching a marker found at a disk's path:
- `disk:` equals the row's uid: online. If `server:` is not this server's id, it is rewritten when writable and the old id is added to the adopted list.
- No `disk:` line (legacy) and origin `first`, `flag` or `setup`: online. Both lines are filled in when writable.
- `disk:` is another registered disk's uid, and that disk's path shows this disk's uid: the two paths are swapped in one transaction, audited as `recording_disk.swap` by `server`, event reason `swapped`. This covers two USB disks or drive letters that changed places.
- Any other `disk:` line: `offline/wrong_disk`, detail "A different disk is connected at this folder."

### 6.2 Folder checks

New `media.CheckRecordingFolder(dir string, env FolderEnv, mode CheckMode) error` in server/internal/media/folders.go, with folders_unix.go, folders_darwin.go and folders_windows.go. The server's Add, `add-disk`, the Admin Tool and recfolder_unix.go (:94-160) all use it, so there is one set of rules. `FolderEnv` holds the data folder, the program folder, this server's id, the adopted ids and the listed disks.

**Known mode** applies when one of these holds: the folder is `<data>/recordings`; its marker has this server's id or an adopted id; it has a legacy marker and the origin is `first`, `flag` or `setup`. Known folders must be:
- absolute, with no control characters;
- not inside another listed disk or holding one (`nested`);
- not already listed (`already_added`).

**New mode** applies to every other folder. It must also be:
- not reached through a symbolic link or junction;
- not hidden (no component starting with ".");
- not a system folder: on Unix, today's `systemDirs` plus /tmp and /var/tmp (because of `PrivateTmp`); on Windows, %SystemRoot%, %ProgramFiles%, %ProgramFiles(x86)%, and %ProgramData% except the data folder;
- not a person's home folder itself, or in its Library (`/home/<user>`, `/Users/<user>`, `%SystemDrive%\Users\<user>`; `why` `home`). A folder in a home may be. Root gives the folder to the service account, which must never own a home and its `.ssh` (pre-release review; Give mode applies it too);
- not a drive root or mount point itself ("pick a folder on it");
- not the data or program folder, and not holding them;
- not the same space as a listed disk (`same_disk`, section 4.5);
- empty, or holding only a marker and what a file system or desktop leaves in a folder (`lost+found`, `System Volume Information`, `$RECYCLE.BIN`, `desktop.ini`, `Thumbs.db`, `.DS_Store`, `.Trashes`, `.Spotlight-V100`, `.fseventsd`, `.Trash-<n>`, `._*` and the like); any other file, dot files such as `.bashrc` included, is `not_empty`;
- not marked by another server unless `adopt` is set (`foreign`).

As built (step 8): recfolder_unix.go's install check of the folder chosen at first-run setup uses `CheckRecordingFolder` in New mode with `adopt` (install only gives the folder; the server adopts at start), after its own checks that the folder is not reached through a link and is not in a home folder. A folder holding a marker may hold recordings (it is the server's or another's, which the server takes over at start). So `/mnt/<x>` is no longer refused by name, only when it is a mount point itself. `FolderEnv.SystemFolders` lets tests replace the system folder list.

A folder is created only when a disk is added (app, `add-disk`, Admin Tool, first-run setup). Startup never creates a registered disk's folder. Today `PrepareRecordingsDir` at startup can create it on the root file system when the real disk is not mounted (recdir.go :20-41, media.go :592-596). That stops.

### 6.3 First disk and adoption

At start, before the media manager and the API's health loop (main.go, where the recordings folder is chosen, :226-231):
1. If `recording_disks` is empty, `EnsureFirstDisk` runs for the folder in use: `-recordings`, else `recordings-folder`, else `<data>/recordings`. Origin `flag` when it came from `-recordings`, else `first`.
2. It reads the marker in Known mode. If the marker has a `disk:` line, that uid is used (adoption). Else a new random uid is made.
3. If the marker's `server:` line is another id, that id is added to `recording_adopted_servers`, and the audit gets `recording_disk.adopt` by `server` with "Disk 1 at <path>: recordings from server <id> taken over".
4. The marker is rewritten with this server's id and the uid when the folder is writable. If not, it is rewritten later by the prober. A folder of its own (`-recordings` or `recordings-folder`) with no marker is not marked at start: an empty mount point with the disk not connected must not become the recordings disk. `<data>/recordings` is made and marked, as today's `PrepareRecordingsDir` does. A marker that can't be read (no permission) gets a new uid, so the disk is still listed; a later step reaches the old uid by `use_found`. Each read and each write of a marker at start has the probe's 5-second deadline (section 4.1), so a hung network folder cannot stop the server starting, with or without MediaMTX (D6, D11). A folder that does not answer in time counts as a marker that can't be read: the disk is still listed or kept, and is not marked now. At most one goroutine per folder is left waiting on it.
5. If the table is not empty and `-recordings` names a folder that is not listed, it is added (origin `flag`, Known mode, same adoption rule) by `AddFlagDisk`, in one transaction with the adopted id and its audit entry. Only then is the marker rewritten, so the old server id is never lost from both. A `-recordings` disk is shown as `fixed`. This is built in step 2. Until step 4, a `-recordings` folder whose marker has the uid of a listed disk (a disk that moved) is only logged, and a `recordings-folder` that is not listed only gives a warning; the folder is still recorded into. From step 4 the first case moves the disk to the `-recordings` folder when the disk is not at its own folder (`recording_disk.relocate`); while it still is, the folder is only logged. The second case still only gives a warning.
6. At every start, the marker of the folder in use is brought up to date when it is a listed disk: a legacy marker is filled in, a marker with the disk's uid gets this server's id (the old id is adopted). A marker that names another disk is left alone and logged. The markers of the other listed disks are not read at start: from step 4 the prober brings them up to date.
7. At every start, when the folder in use is a listed disk, the health rename of section 11.3 runs for it (`RenameDiskProblems`), before the health monitor starts.

First-run setup (`ChooseRecordings`, main.go :783) calls `SetFirstDisk` with origin `setup` and the same adoption rule. It still writes `recordings-folder`. If `SetFirstDisk` fails, the earlier `recordings-folder` is put back, so the folder in use and Disk 1 stay the same.

Built in step 2: `media.StartRecordingDisks` returns the id of the disk the folder in use is (0 when it is not one), and main.go gives it to `api.Server.RecordingsDisk` for the health keys (section 11.3).

In the app, adding a folder whose marker belongs to another server answers 409 `foreign`. "Add anyway" sends `adopt: true` and needs step-up. A folder whose marker uid matches a listed disk that is offline moves that disk to the new path (`recording_disk.relocate`), for example after a drive letter changed.

## 7. MediaMTX configuration and process

### 7.1 RenderConfig (media.go :231)

`RenderConfig(set, cams, homes)` takes the committed homes (path → disk folder):

```yaml
# Amax VMS serves recorded video itself, from every recording disk.
playback: false
...
pathDefaults:
  rtspTransport: tcp
  recordPath: "/var/lib/amaxvms/recordings/%path/%Y-%m-%d_%H-%M-%S-%f%z"   # <data>/recordings; no recorded path uses it
  recordFormat: fmp4
  recordPartDuration: 1s
  recordSegmentDuration: 10m
  recordDeleteAfter: 0s
paths:
  cam1_hi:
    source: "rtsp://…"
    sourceOnDemand: false
    record: true
    recordPath: "/mnt/video2/amaxvms/%path/%Y-%m-%d_%H-%M-%S-%f%z"
  cam1_lo:
    source: "rtsp://…"
    sourceOnDemand: false
    record: true
    recordPath: "/mnt/video1/amaxvms/%path/%Y-%m-%d_%H-%M-%S-%f%z"
  cam7_hi:
    source: "rtsp://…"
    sourceOnDemand: false
    # no recording disk can take this stream
    record: false
```

- The `playbackAddress`, `playbackEncryption`, `playbackServerKey` and `playbackServerCert` lines (media.go :252-256) go.
- `record` becomes `Recorded(c, role) && c.RecordingAt(clock()) && home != ""`. The global `set.noRecording` goes: a stream with no writable home is `record: false` on its own.
- `recordSegmentDuration: 1m` for cameras that record on events stays.
- Paths use `filepath.ToSlash`. On Windows a UNC folder becomes `//nas/video/amaxvms/…`, which Go's file functions in MediaMTX accept. Checked in manual QA.

### 7.2 Process

- `Manager.Restart(reason string)`: cancels the current run's context (`runOnce`, media.go :816). The existing restart loop starts MediaMTX again. Used by the watchdog (section 4.6).
- The log watch hooks into `logLines` (section 4.3).
- `NewManager` no longer fails because of a folder. With no writable disk it starts MediaMTX with every path `record: false`, and health says why.

### 7.3 Without MediaMTX

main.go builds `media.Disks`, the coordinator's disk workers and `recordings.Server` before the `FindBinary` branch (:332). With no binary:
- recorded video plays, lists and exports;
- retention, guard and scans run (they belong to `Disks`, not to the Manager);
- live video is unavailable, as today.

As built in step 3c (before `media.Disks` exists): main.go builds the recorded-video service, its folder lookup and its listener before the `FindBinary` branch, so recorded video plays, lists and exports without MediaMTX, and remote access maps `playback` either way. Retention, the guard and scans still belong to the Manager until steps 4 and 5 move them into `Disks`, so without MediaMTX they do not run yet (the README says so). A recording the service can't read is noted in the Manager's `unchecked` list once there is a Manager (an `atomic.Pointer` set in the branch); without one it is only logged by the service.

## 8. Recorded-video server contract

### 8.1 Same as MediaMTX v1.22.1

Port and certificate:
- `https://:9996` (the media settings' `PlaybackPort`), with the server's certificate (`tlsutil.ServerConfig`), the same one the app already pins.
- HTTP/2 and HTTP/1.1. Read timeout 10 s. Each write must finish within 10 s. Idle timeout 30 s.

Handler chain, in order:
1. CORS: when the request has an `Origin` that `AllowOrigins` allows (default `["*"]`, MediaMTX's default), set `Access-Control-Allow-Origin: <origin>` and `Vary: Origin`. A cross-site `POST` (`Sec-Fetch-Site: same-site` or `cross-site`) from an origin not allowed gets 403.
2. `OPTIONS` with `Access-Control-Request-Method`: 204 with `Access-Control-Allow-Methods: OPTIONS, GET` and `Access-Control-Allow-Headers: Authorization`.
3. `GET /list` and `GET /get`. Any other path or method: 404, `Content-Type: text/plain`, body `404 page not found` (gin's answer; MediaMTX does not answer 405).

`GET /list?path=&start=&end=`, checked in this order:
1. Path name rules (MTX conf/path.go:30-55): not empty, no leading or trailing `/`, only `[0-9a-zA-Z_\-/\.]`, no `.` or `..` segment. Else 400 `invalid path name: <why> (<path>)`.
2. Authorisation (section 8.3). Else 401.
3. Folders lookup. Unknown path: 400 `path '<path>' is not configured`.
4. `start` and `end` are optional, RFC 3339. Else 400 `invalid start: <err>` or `invalid end: <err>`.
5. Find segments (section 8.2). None: 404 `no recording segments found`.
6. Read each segment's header and duration, at most 16 at once. Join consecutive segments into one span when `segmentFMP4CanBeConcatenated` holds: same `mtxi` stream id and the next segment number; or, without `mtxi`, equal tracks and a start within 1 s of the previous end (MTX playback/segment_fmp4.go:20).
7. Trim the first span to `start` and the last to `end`, and drop a first span that ends before `start`, exactly as MTX playback/on_list.go:224-249.
8. Answer 200 `application/json; charset=utf-8`: `[{"start":"<RFC 3339 nano, the file's zone>","duration":<seconds as float>,"url":"https://<Host>/get?duration=…&path=…&start=…"}]`. The URL query is `url.Values.Encode()` (keys sorted) and the JSON is `json.Marshal` with HTML escaping, so `&` is written `\u0026`, as MediaMTX does.

`GET /get?path=&start=&duration=&format=`, checked in this order:
1. Path name, as above.
2. Authorisation.
3. `start` RFC 3339, else 400 `invalid start: …`.
4. `duration`: seconds as a float, or a Go duration, else 400 `invalid duration: …`.
5. `format`: empty or `fmp4` gives fragmented MP4 with 1-second parts; `mp4` gives a plain MP4. Else 400 `invalid format: <format>`.
6. Folders lookup, else 400 not configured.
7. Find segments from `start` to `start + duration`. None: 404.
8. Write the init from the first segment, then parts. Go on to the next segment while it can be concatenated. Sample times come from `mtxi` DTS when present, else from file start times (MTX playback/on_get.go `seekAndMux`).
9. On the first write: `Accept-Ranges: none` and `Content-Type: video/mp4`.
10. If nothing could be written: 404 (no segments) or 400 (other error) as JSON.

Errors are `{"status":"error","error":"<text>"}` with `application/json; charset=utf-8`.

### 8.2 Finding segments

- For each root folder from the lookup: Lstat `<root>/<path>`. A missing folder holds nothing. A symbolic link is skipped. Then read that one folder (not recursive) and keep regular files whose names `SegmentStart` accepts.
- `SegmentStart(name)` accepts `^(\d{4})-(\d{2})-(\d{2})_(\d{2})-(\d{2})-(\d{2})-(\d{6})(Z|[+-]\d{4})?\.mp4$`. The zone is `time.UTC` for `Z`, `time.FixedZone("myzone", ±(hh×3600 + mm×60))` for `±hhmm`, and `time.Local` when there is no zone. This equals `recordstore.Path.Decode` for every name MediaMTX writes with Amax's `recordPath`.
- Merge all roots. The same file name in two roots counts once: the larger file is kept (ties: the earlier root). Sort stably by start, then file name, then root order.
- Selection is MediaMTX's (MTX recordstore/segment.go:162-211): keep segments that start at or before `end`; with `start`, drop segments before the one that may contain it; if `start` is after the last segment's start, keep only the last.

### 8.3 Authorisation

- Credentials are read as MediaMTX reads them (MTX auth/credentials.go:16-34): `Bearer user:pass` gives user and password; `Bearer <token>` gives a token; otherwise Basic.
- The `Authorizer` gets action `playback`, the path, the raw query, the connection's remote address and the credentials. Amax sets no trusted proxies, so `X-Forwarded-*` headers are ignored, as now.
- Refused with no user, password or token: 401 with `WWW-Authenticate: Basic realm="mediamtx"` and `{"status":"error","error":"authentication error"}`, at once.
- Refused with credentials: log, wait a random 0 to 4 seconds (crypto/rand, as `auth.LogAndDelayError`, MTX auth/log_and_delay_error.go:11-27), then the same 401 without the header.
- From step 3a, the server's Authorizer is `api.Server.AllowVideo` (section 10.6). The viewer clip limit (`MaxViewerClip`, 30 minutes), `mayWatchPath`, session expiry and the `video.playback` audit are unchanged.

### 8.4 Deliberate differences from MediaMTX

1. Several root folders per path.
2. A missing path folder means "no segments" (404). MediaMTX answers 400 because `WalkDir` fails on it; the server worked around this by creating empty folders, which is no longer needed.
3. A segment that cannot be opened or parsed is skipped, not answered with 500. The count is in `Amax-Skipped`. If every segment is skipped, the answer is 404.
4. A segment whose `mtxi` box has a version other than 0 is skipped in the same way (reason `version`).
5. Legacy names with no zone are listed (local time).
6. `/list` and `/get` add `Amax-Unavailable` when part of the range may be on a disk that cannot be read, and `Amax-Skipped` when segments were skipped. `Access-Control-Expose-Headers` lists them. `Amax-Unavailable` is a comma-separated list of `<disk id>` or `<disk id>;from=<RFC 3339>;to=<RFC 3339>`.
7. `/get`: unreadable segments at the start are skipped. A segment that fails part way ends the clip cleanly (the muxer flushes) instead of an abrupt end. With `format=mp4` the samples are read only after the file's header is sent. A sample past the end of the file is found before that, so it ends the clip cleanly too. A read error while the samples are sent still cuts the file short, as in MediaMTX. The segment is still reported.
8. A folder that makes no progress for 5 seconds is given up for that request and reported in `Amax-Unavailable`. No progress means one operation takes longer than that, or a request waits for a free slot while no operation on the folder finishes. A busy folder that answers is not given up.
9. `Server: amaxvms` instead of `Server: mediamtx`.
10. No trailing-slash redirect: `/list/` is 404.

## 9. Step 1: the reader package

Step 1 adds server/internal/recordings and its tests, and the two dependencies to server/go.mod and go.sum. Nothing else changes. No file outside the package imports it yet.

### 9.1 Files

| File | Ported from (MTX) | What |
|---|---|---|
| LICENSE.mediamtx | LICENSE | MediaMTX's MIT licence, full text |
| doc.go | | Package comment, notice, deliberate differences (section 8.4) |
| version.go | | `MediaMTXVersion` |
| naming.go | recordstore/path.go | `SegmentStart`, `IsSegmentName`, `IsStreamPath`, path name rules |
| find.go | recordstore/segment.go | Folder reading, merge, selection; per-root limits and stall |
| fmp4.go | recordstore/segment_fmp4.go | Header and duration reading |
| boxes.go | recordstore/mp4_boxes.go | `mtxi` box, unexported (`amp4.AddBoxDef(&mtxi{}, 0)`) |
| seek.go | playback/segment_fmp4.go | Part muxing, `canBeConcatenated`, joining |
| mux.go, mux_fmp4.go, mux_mp4.go | playback/muxer*.go | Writers |
| list.go | playback/on_list.go | `List` and the `/list` handler |
| clip.go | playback/on_get.go | `WriteClip` and the `/get` handler |
| server.go | playback/server.go, protocols/httpp | `New`, `Handler`, `Serve`, `ListenAndServe`, CORS, errors |
| auth.go | auth/credentials.go, auth/log_and_delay_error.go | Credentials, 401 answers, delay |
| fs.go | | The file-system seam that tests replace; per-folder slots, deadlines and closes; reads of an open segment |
| testdata/segment.mp4 | | Copied (not moved) from server/internal/media/testdata |
| testdata/mediamtx_golden.json | | MediaMTX v1.22.1's own answers to 61 `/list`, `/get`, CORS and routing requests, with the segments they read |
| testdata/mtxgolden/ | playback, recordstore | `make-golden.sh` and the small stubs that run MediaMTX's own code to write the golden file. Not built with the server |

Every ported file starts with: `// Adapted from MediaMTX v1.22.1 (MIT licence, Copyright (c) 2019 aler9). See LICENSE.mediamtx.`

The port uses `net/http` (no gin), `sync.WaitGroup` with context cancel (no errgroup), and the standard `testing` package (no testify), so no other dependency is added.

go.mod gains, as direct requirements:
```
github.com/abema/go-mp4 v1.7.4
github.com/bluenviron/mediacommon/v2 v2.10.1
```
Both are the versions MediaMTX v1.22.1 pins. `github.com/google/uuid` stays at v1.6.0 by minimum version selection.

### 9.2 Go API

```go
package recordings

// MediaMTXVersion is the MediaMTX release whose recording format and
// playback answers this package follows.
const MediaMTXVersion = "v1.22.1"

// Errors. Messages are MediaMTX's where it has one; returned errors wrap
// these, so use errors.Is.
var (
	ErrNotFound      = errors.New("no recording segments found")
	ErrBadPath       = errors.New("invalid path name")    // "invalid path name: <why> (<path>)"
	ErrNotConfigured = errors.New("path is not configured") // "path '<path>' is not configured"
	ErrBadFormat     = errors.New("invalid format")       // "invalid format: <format>"
)

// Root is one recording folder. Segments are <Dir>/<path>/<name>.mp4.
type Root struct {
	ID  int64  // recording_disks.id; 0 when there is no disk list yet
	Dir string // absolute folder
}

// Unavailable is a disk that may hold some of a path's video in the asked
// range but cannot be read now.
type Unavailable struct {
	DiskID   int64
	From, To time.Time // known span of the path's video there; zero when not known
}

// Lookup is where to look for one path in one time range.
type Lookup struct {
	Roots       []Root        // in order; earlier roots win exact ties
	Unavailable []Unavailable // reported, never read
}

// Folders says which folders may hold path's segments between from and to
// (zero means open). ok is false when the path is unknown. It is called
// once per request, after authorisation. It must not touch the disks, and
// must be safe for concurrent use.
type Folders func(ctx context.Context, path string, from, to time.Time) (l Lookup, ok bool)

// FixedRoots serves every path that IsStreamPath accepts from the same
// roots, with nothing unavailable. Used by tests and by build step 3a.
func FixedRoots(roots ...Root) Folders

// Credentials as MediaMTX reads them from the Authorization header.
type Credentials struct{ User, Pass, Token string }

// AuthRequest mirrors the request MediaMTX sends to an HTTP auth endpoint.
type AuthRequest struct {
	Action      string // always "playback"
	Path        string // already passed the path name rules
	Query       string // raw query string
	IP          net.IP // remote address of the connection
	Credentials Credentials
}

// Authorizer allows a request (nil) or refuses it (any error: 401).
type Authorizer func(ctx context.Context, req AuthRequest) error

// Skipped is a segment the reader left out.
type Skipped struct {
	RootID int64
	File   string // absolute path
	Reason string // "open", "header", "version" or "stalled"
	Err    error
}

type Config struct {
	Folders      Folders       // required
	Authorize    Authorizer    // required; used by the HTTP handler only
	Log          *slog.Logger  // nil: slog.Default()
	OnSkipped    func(Skipped) // optional; at most once per file and reason per 10 minutes
	AllowOrigins []string      // nil: []string{"*"}
	ReadTimeout  time.Duration // 0: 10 s
	WriteTimeout time.Duration // 0: 10 s, per write
	RootStall    time.Duration // 0: 5 s
	ReadsPerRoot int           // 0: 8, file operations at once per root folder, across requests
}

// Server is safe for concurrent use.
type Server struct{ /* unexported */ }

// New checks c and returns a Server. It fails when Folders or Authorize
// is nil, or a duration or count is negative.
func New(c Config) (*Server, error)

// Handler serves GET /list, GET /get and CORS preflight (section 8.1).
func (s *Server) Handler() http.Handler

// Serve serves on ln until ctx ends, then shuts down within 2 seconds
// and returns nil. With tlsConfig nil it serves plain HTTP (tests only);
// otherwise it uses a clone with NextProtos h2 and http/1.1.
func (s *Server) Serve(ctx context.Context, ln net.Listener, tlsConfig *tls.Config) error

// ListenAndServe listens on addr, retrying every 5 seconds while the port
// is taken (logged at most once a minute), then calls Serve.
func (s *Server) ListenAndServe(ctx context.Context, addr string, tlsConfig *tls.Config) error

// Listening is how the server's own listener is getting on. Added in step
// 3a, for System health and, from step 3c, recordings_available.
type Listening struct {
	Up    bool      // Serve is serving on a listener
	Addr  string    // the address ListenAndServe was last given
	Since time.Time // when Up last changed, or, while down, when it first failed
	Err   error     // while down: the last error listening or serving; nil before
	                // the first try and once ctx has ended
}

// Listening reports whether the server serves now, and if not, why not.
func (s *Server) Listening() Listening

// Span is one entry of /list.
type Span struct {
	Start    time.Time
	Duration time.Duration
}

type ListResult struct {
	Spans       []Span
	Unavailable []Unavailable
	Skipped     int
}

// List is /list without HTTP or authorisation. Errors: ErrBadPath,
// ErrNotConfigured, ErrNotFound (Unavailable and Skipped are still set),
// or the context's error.
func (s *Server) List(ctx context.Context, path string, start, end *time.Time) (ListResult, error)

type ClipOptions struct {
	Format     string        // "fmp4" (default) or "mp4"
	MaxJoinGap time.Duration // 0: stop at the first segment that can't be concatenated, as MediaMTX
}

type Gap struct{ From, To time.Time }

type ClipReport struct {
	From, To    time.Time     // wall-clock range of the samples written
	Bytes       int64         // bytes written to w
	Joined      []Gap         // gaps crossed (only with MaxJoinGap > 0)
	Stop        string        // why it ended before start+duration: "", "gap", "tracks", "unreadable", "end"
	StopAt      time.Time     // when Stop is not ""
	Unavailable []Unavailable
	Skipped     int
}

// WriteClip is /get without HTTP or authorisation. It writes nothing and
// returns ErrNotFound when nothing playable is in range. Other errors after
// Bytes > 0 mean the clip was cut short.
func (s *Server) WriteClip(ctx context.Context, w io.Writer, path string, start time.Time, duration time.Duration, opt ClipOptions) (ClipReport, error)

// Naming, shared with the media package from build step 5.
func SegmentStart(name string) (time.Time, bool)
func IsSegmentName(name string) bool
func IsStreamPath(name string) bool // ^cam[0-9]+_(hi|lo)$
```

### 9.3 Behaviour details

- **Per-root limits.** A semaphore of `ReadsPerRoot` slots per cleaned root folder is shared by all requests. Each file operation (Lstat, ReadDir, open and header read, each read while muxing, close) holds a slot. A request gives up on a root when it makes no progress there (section 8.4, 8): an operation takes longer than `RootStall`, or the request waits for a slot while no operation on that root has finished for `RootStall`. A request that waits behind a busy root that still answers keeps waiting, until its context ends. On giving up, the root is added to `Unavailable` (with `DiskID` = `Root.ID`) and its segments in this request are dropped or the clip stops (`Stop = "unreadable"`). The stuck operation keeps its slot until it returns. A file is closed in the background with a slot; when none is free, it waits for one closer goroutine per root. So at most `ReadsPerRoot` goroutines can be stuck in file operations per root, plus that closer, which waits for a slot.
- **Reads of an open segment** are each one call with the same slot and deadline, run in a goroutine, so the handler can stop waiting on a hung disk. A small block cache (4 KiB while reading headers, 128 KiB while muxing) keeps the number of calls low. When a block read fails with a disk error, the bytes asked for are read alone, so a bad sector next to them does not lose them. A late answer is read into its own buffer and a late open is closed.
- **Damaged segments.** Box sizes, sample sizes and sample positions (inside the file) are checked. The sample count of each `trun` box is checked before it is parsed: it must fit the box and be at most 19,200 (mediacommon's own limit; a part of Amax's recordings lasts 1 second). A damaged segment gives an error for that segment, never a panic, a huge allocation or a long parse.
- **A disk that hangs during `/get`** after the first bytes are sent cannot be reported in `Amax-Unavailable`, because the headers are already sent. The clip ends cleanly. `WriteClip` reports it in `ClipReport.Unavailable` with `Stop = "unreadable"`.
- **Skipped segments** call `OnSkipped` (rate limited) and are logged at warning level once per file per 10 minutes. `OnSkipped` can be called from several goroutines at once. A segment left out because its disk stopped answering has the reason `stalled`. It is not counted in `Amax-Skipped`, because the disk is in `Amax-Unavailable`.
- **A segment still being written** with no complete part yet is skipped like any unreadable segment, for the second or so before its first part is written.
- **Joining** (`MaxJoinGap > 0`, used by export): the next segment is joined when its tracks equal the current init's tracks (same IDs, time scales and codec parameters, compared with `reflect.DeepEqual`) and its start is at most `MaxJoinGap` after the current end. It gets a new DTS reference (its own `mtxi`, or its file start time when there is none). Samples whose DTS would not increase are dropped until the next sync sample. A longer gap stops the clip with `Stop = "gap"`; different tracks with `"tracks"`.
- **Clip report.** `From` is the first written sample's time; `To` is the last sample's time plus its duration. Both are on the clip's timeline, where samples of one recorder run are placed by their `mtxi` DTS. File names follow the server clock and DTS the camera's, so the two can drift apart. `Joined` lists each crossed gap as it is in the clip: from where the video before it ends to the joined segment's start. `Stop = "end"` means the video in the clip ends before `start+duration`.
- **Tests replace disk access** through the unexported `fsys` interface in fs.go (`Stat`, `Lstat`, `ReadDir`, `Open`). Tests are in package `recordings` and set `s.fs`.
- **Golden tests.** `TestMediaMTXGolden` serves every case in testdata/mediamtx_golden.json from one folder and compares status, headers (except `Date`, `Server` and `Access-Control-Expose-Headers`) and body byte for byte. After a MediaMTX upgrade, change the version in make-golden.sh and in `MediaMTXVersion`, then run `sh internal/recordings/testdata/mtxgolden/make-golden.sh` from server/. `TestMediaMTXVersionMatchesWorkflows` checks `MediaMTXVersion` against the workflows.

### 9.4 How later steps use it

- **Step 3a (listener):** main.go builds `recordings.New(Config{Folders: …, Authorize: apiServer.AllowVideo, Log: log, OnSkipped: …})`, where `OnSkipped` adds the file to the media manager's `unchecked` map (media.go :385), which feeds `storage.unchecked`, and runs `ListenAndServe(ctx, fmt.Sprintf(":%d", playbackPort), tlsutil.ServerConfig(cert))` in a goroutine, before MediaMTX starts. Until step 4, `Folders` is the single recordings folder, answering `ok` only for stream paths of existing cameras (MediaMTX answers "not configured" for others).
  - Built as `(*media.Manager).RecordingFolders(diskID)` (media/playback.go): one root, the recordings folder, with `ID` the disk id `StartRecordingDisks` returned (0 when the folder is not a disk). It knows the cameras of the last `Sync` from a copy kept outside the Manager's lock, because that lock is held while the recordings folder's marker is read, and a hung disk must not hold up a lookup. Only the name MediaMTX records under counts (`cam1_hi`, not `cam01_hi`). A camera's `lo` path is known even when the camera has only one stream now, so older recordings still play.
  - `OnSkipped` is `(*media.Manager).NoteSkipped`, run in a goroutine of its own because it takes the Manager's lock. It notes only files skipped with reason `open` (could not be opened or read), inside the recordings folder, and not gone (`ENOENT`): that is what `storage.unchecked` means ("can't be read"). A file skipped for `header` or `version` was read: the guard's own pass finds it once it has gone 2 minutes without a change. Noting it would make the guard check it at once, and the newest segment of a stream has no video in its first second, so the guard could delete the segment MediaMTX is writing. `stalled` is the folder's fault, not the file's.
    - "Inside the recordings folder" means the file's folder is a stream's folder right in it (`media.isStreamFolder`, the rule the guard's own retry uses). It joins the folder's name onto the recordings folder rather than comparing prefixes, so it also holds when the recordings folder is the root of a volume (`E:\`, `/`) or of a share (`\\nas\video`).
    - The guard's pass (`removeUnreadable`) replaces the `unchecked` map with what it could not read, but keeps the entries noted while it ran (those not in its retry list): the reader tells of a file at most once every 10 minutes, and the guard's later passes skip old idle files, so such a file would otherwise never reach System health.
  - Until step 3c the listener is built inside the `FindBinary` branch, as it needs the Manager. Export still reaches it over HTTPS on 127.0.0.1 with the user's session, as it reached MediaMTX.
  - Step 3c: `Manager.RecordingFolders` became `media.RecordingsFolder` (media/playback.go), which needs no Manager: `NewRecordingsFolder(dir, diskID)`, `SetCameras`, `Lookup` (the `Folders`) and `Follow`. main.go gives it the store's cameras at start, re-reads them every 20 seconds (`Follow`, as the recording schedule re-reads them for MediaMTX), and the API tells it of every change at once (`api.Server.CamerasChanged`, called by `syncMedia` with or without MediaMTX). The Manager no longer keeps a camera set of its own. `cmd/amaxvms/recorded.go` `newRecordedVideo` builds the service.
  - The listener must not give up. `ListenAndServe` waits by itself only while the port is in use; it returns on any other failure (on Windows, WSAEACCES for a port in an excluded range or held for exclusive use). Before step 3a such a failure stopped MediaMTX, which was restarted with backoff and raised `media.down`. So main.go runs it through `serveRecordedVideo` (cmd/amaxvms/recorded.go): any return before ctx ends is tried again after a wait that doubles from 5 seconds to a minute, logged at most once a minute. `api.Server.Recordings` is the `recordings.Server`; health reads `Listening()` and raises `playback.down` (critical, area `server`, "Recorded video can't be served on port 9996") while it is not up and has an error, with `since` from when it first failed.
- **Step 4 on:** `Folders` is `(*media.Disks).Lookup` (section 10.7).
- **Step 3b (export):** `exportClip` calls `List` and then `WriteClip` (section 10.8). Export has its own role and camera checks, so it does not call the Authorizer. Built so: it reads through `api.Server.Recordings`, the same `recordings.Server` the listener serves, so export works while the listener can't listen.

## 10. HTTP API

### 10.1 Endpoints

New file server/internal/api/disks.go. Routes go beside `GET /api/v1/system`. All are admin only. `api.Server` gains `Disks DiskControl` (an interface that `*media.Disks` implements) and `Recordings *recordings.Server`.

| Method and path | What | Step-up | Audit |
|---|---|---|---|
| `GET /api/v1/recording-disks` | `{"disks":[…],"pool":{…}}` | — | — |
| `GET /api/v1/recording-disks/{id}` | One disk, plus `bookmarks` and `incidents` with video on it | — | — |
| `GET /api/v1/recording-disks/volumes` | The server's volumes (`media.Volumes`), each with `disk_id` when in use (the disk's folder must share a volume id with it, not only lie under its path: pre-release review), `fs_type`, `network`, `mount_warning` | — | — |
| `POST /api/v1/recording-disks` `{"path","label"?,"reserve_gb"?,"adopt"?}` | Add a disk, or move a listed offline disk to a new path | as every step-up (none within 10 minutes of signing in) | `recording_disk.add`, `recording_disk.adopt` or `recording_disk.relocate` |
| `PATCH /api/v1/recording-disks/{id}` `{"label"?,"mode"?,"reserve_gb"?,"use_found"?}` | Rename; stop or resume new recordings; set the free space to keep; use the folder as it is | when `reserve_gb` rises, and for `use_found` | `recording_disk.update`, `recording_disk.use_found` |
| `DELETE /api/v1/recording-disks/{id}` | Remove from the list; files stay | when it holds recordings | `recording_disk.remove`, with bytes left and the date range |

- Step-up is the existing `confirmIdentity` with the `X-Confirm-Password` and `X-Confirm-Code` headers (auth.go :430). Without it: 403 with `password_required` and `two_factor_required`, as now.
- Adding needs step-up because it changes where video is written, as a restore does. It is the usual `confirmIdentity`, so within 10 minutes of signing in no password is asked (pre-release review: the docs said "always").
- As built in step 7: the endpoints are in api/recording_disks.go (api/disks.go holds the health checks). DELETE also needs step-up for a disk not scanned yet, and answers 200 with what was left in the folder. The volumes answer is `{"volumes":[…]}`. See section 15, step 7.

### 10.2 Disk object

Used in all answers and in the `disks` arrays of section 10.5.

```json
{"id":2,"label":"Disk 2","path":"/mnt/video2/amaxvms","mode":"record",
 "state":"ok","reason":"","state_since":"2026-12-15T09:12:00Z","detail":"",
 "takes_recordings":true,"first":false,"fixed":false,"network":false,"fs_type":"ext4",
 "total":8001563222016,"free":6500000000000,"reserve":53687091200,"reserve_set":false,
 "recordings_bytes":1400000000000,"streams":84,"cameras":42,
 "oldest":"2026-11-15T10:00:00Z","newest":"2026-12-15T09:10:00Z",
 "empty_by":null,"unstable":false,"barred_until":null,"shares_space_with":null,
 "checked_at":"2026-12-15T09:12:30Z","grant":null,
 "added_at":"2026-12-15T08:00:00Z","added_by":"admin"}
```

- `state`: `ok`, `full`, `draining`, `offline`, `no_access`, `error`. `reason` as in section 4.2.
- `fixed`: the service's `-recordings` argument names this disk.
- `total` and `free` are null while the disk is offline or not answering.
- `empty_by`: for draining disks, newest + the longest retention of cameras with video there; null when a camera keeps video "until the disk needs the space".
- `grant`: null, or `{"kind":"command"|"mount"|"share","text":"…","command":"…"}` (section 14.2). `command` is the line to copy; it may be empty for `share`.

### 10.3 Pool object

```json
{"total":…,"free":…,"reserve":…,"recordings_bytes":…,"per_day":…,
 "days_held_estimate":34,"retention_target_days":30,"retention_met":true,
 "taking":2,"not_recording":0,"full":false}
```

- `total`, `free` and `reserve` add up the disks that take recordings. A space group counts once.
- `recordings_bytes` adds up every readable disk.
- `per_day` is Σ Rate × 86 400. `days_held_estimate` is (Σ Cap over taking disks) ÷ `per_day`.
- `full` is PoolFull.
- As built in step 7: `per_day` is the cameras' estimates from what is kept (as `/system` gives them), and `days_held_estimate` is the members' recordings plus their free space above the reserve, over `per_day`. With no disk taking recordings that can be read, the pool is the readable disk in use (section 15, step 7).

### 10.4 Answers

- POST: 201 with the disk when it is ready; 202 with the disk when it is saved but in `no_access` (`grant` set); 200 with the disk for a relocation.
- 400 `{"error","code":"bad_path"}` with `why`: `relative`, `control`, `link`, `hidden`, `system`, `home`, `mount_root`, `data_folder`.
- 409 `{"error","code", …}` with code:
  - `nested` and `same_disk` (with `disk_id`);
  - `not_empty`;
  - `foreign` (with `server`);
  - `already_added` (with `disk_id`);
  - `belongs_to` (with `disk_id`, for `use_found` when the folder holds another listed disk);
  - `last_disk` (DELETE or drain of the only disk that takes recordings while cameras record);
  - `fixed` (DELETE of a `-recordings` disk).
- 422 `{"error","code":"not_connected"}`: the folder's parent is missing or the drive cannot be seen. On Windows a drive letter the service cannot see gets the hint to use the full network path. As built in step 7, a mapped drive letter has `why` `mapped_drive`, and a folder that does not answer within 5 seconds is 422 too.
- 404: unknown id.

### 10.5 Changed endpoints (backward compatible)

- **`GET /api/v1/system`** (system.go :101):
  - `disk` (`total`, `free`) and `min_free` become the pool sums over taking disks (P16.4). `recordings_bytes` covers every readable disk. Older apps' "Recordings disk" bar and days estimate then describe the pool.
  - New `disks` (disk objects without `grant`), `recordings_available`.
  - Each `cameras[]` entry gains `records_on: {"hi": 2, "lo": 1}`.
  - All values come from snapshots (section 4.6). They are returned whether or not MediaMTX runs.
- **`GET /api/v1/health/overview`** `storage`:
  - The same fields, as pool values.
  - `offline_since` is the earliest offline disk that holds video or had streams.
  - New `disks: [{id,label,state,reason,state_since,total,free,reserve,recordings_bytes}]` and `not_recording`. `path` is added only for admins.
- **`GET /api/v1/media`** (media.go :34): always returns `streams` and `playback_port`. New `recordings_available` (true when the recorded-video server is up: `recordings.Server.Listening().Up`) and `live_available` (MediaMTX running). `available` keeps its meaning (live) for older apps.
  - As built in step 3c: `streams`, `playback_port`, `recordings_available`, `live_available`, `login`, `object_detection`, `time_zone` and `posix_tz` are always there. `available` stays "MediaMTX is installed" (true whenever the Manager exists), as older apps read it; `live_available` is MediaMTX running: the monitor's view (`Monitor.State().Running`) when there is a monitor, else `Process().Running`. The live ports and `ice_servers` are given only with MediaMTX; without it `reason` is kept. `retention_days` was too until step 5, which applies it on the disks with or without MediaMTX and so gives it either way. `playback_port` comes from `api.Server.PlaybackPort` without MediaMTX (main.go sets it from `media.Settings.WithDefaults()`), else from the Manager's settings.
- **`POST /api/v1/setup`**: same body. `ChooseRecordings` also calls `SetFirstDisk`. It still writes `recordings-folder`.
- **`GET /api/v1/cameras/{id}/export`**: see section 10.8.

### 10.6 Authorisation of recorded video

- The body of the `read`/`playback` case of `MediaAuthHandler` (auth.go :753-833) becomes `(s *Server) AllowVideo(ctx context.Context, req recordings.AuthRequest) error`. `MediaAuthHandler` keeps calling it for live video, mapping MediaMTX's JSON to the same request.
  - As built (api/video_auth.go): live video needs what `recordings.AuthRequest` can't carry, namely MediaMTX's session id (`noteVideo`, for closing revoked video), the protocol (`admitLive`) and the session's end (`expireAt`). So the body became `allowVideo(ctx, videoRequest) (*time.Time, error)`, which `MediaAuthHandler` calls with every field. `AllowVideo` maps the reader's request onto it and refuses any action but `playback`, so live video can't pass by it without the viewer limits. The address is `net.IP.String()`, which writes an IPv4-mapped IPv6 address as plain IPv4 in the audit log.
- Token or password, the user must match, Viewer role or better, `mayWatchPath`, the viewer clip limit read from the query, `auditVideo`, `expireAt`: all unchanged.

### 10.7 Lookup for the reader

`(*media.Disks).Lookup(ctx, path, from, to)` reads only memory:
- `ok` is false unless `path` is a stream path of an existing camera.
- A disk is in `Roots` (ordered by id) when it is readable and one of these holds: it is the path's home; its scan row for the path has files and overlaps [from − 15 min, to]; its last scan finished before the path last moved.
- A disk is in `Unavailable` when it is not readable and its scan row for the path has files overlapping the range. `From` and `To` are the row's `oldest_ms` and `newest_ms`; when that scan finished before the path last moved, `To` is the move's time instead, if later, as the stream may have recorded there until it left (pre-release review: otherwise the video after the last scan was neither shaded nor bridged by a partial export). As built in step 4, a disk with no scan row, or whose last scan finished before the path last moved, also counts: searched when readable, reported unavailable with no span when not (section 15, step 4). As built in step 5, until the planner the disk in use counts as every path's home, and a disk that can't be read and has never been scanned is reported only when it is the disk in use (section 15, step 5). As built in step 7, such a disk is also reported when it is the stream's preferred disk that the stream left, up to the move; any other is left out, as it may be gone for good (section 15, step 7).

### 10.8 Export

`exportClip` (export.go :47) changes:
1. Checks as now (role, camera, range up to `MaxExport`, stream).
2. `s.Recordings.List(ctx, path, &start, &end)`:
   - `ErrNotFound` with nothing unavailable: 404 "nothing was recorded in that time".
   - `Unavailable` not empty and no `partial=1`: 409 `{"error":"Part of this time is on “Disk 2”, which is not connected.","code":"disk_unavailable","disks":[{"id":2,"label":"Disk 2","from":"…","to":"…"}]}`.
3. `s.Recordings.WriteClip(ctx, lazy, path, start, length, ClipOptions{Format: "fmp4", MaxJoinGap: 10 * time.Second})`. `lazy` sends the 200 headers on its first write, so `ErrNotFound` can still answer 404 as JSON.
4. Headers as now. `Trailer` adds `Amax-Clip-Start`, `Amax-Clip-End` and `Amax-Gaps`.
5. Trailers: `Amax-Sha256` and `Amax-Bytes` as now. `Amax-Clip-Start` and `Amax-Clip-End` are the report's `From` and `To` (RFC 3339 nano, UTC). `Amax-Gaps` is a comma-separated list of `<from>/<to>` intervals, including any range left out because a disk was unavailable; empty when none.
6. Audit target: `camera 5 <from> to <to> (hi), <n> bytes, sha256 <hex>`, then `; asked <start> to <end>` when different, `; gaps <list>` when any, `; left out: Disk 2 (not connected)` with `partial=1`.
7. The `exports` row: `start_ms`/`end_ms` are `From`/`To`; the asked columns and `gaps` as above.
8. Cut short after writing: audit `export.incomplete` and abort, as now.
- The `playback()` helper (export.go :222), `playbackClient` and `PlaybackURL`/`PlaybackClient` are removed once no test needs them.

As built in step 3b (api/export.go, store/exports.go):
- **Removed:** `playback()`, `playbackClient`, `certDER`, `api.Server.PlaybackURL`, `PlaybackClient` and the `play` field. Export no longer marks `videoAudited`, as it no longer passes the Authorizer. With `s.Recordings` nil (no MediaMTX, until step 3c; from step 3c only in tests) export answers 503 as before.
- **Unavailable is already possible in 3b.** The reader reports the one recordings folder as unavailable, by its disk id, when it is missing, can't be read or stops answering (step 3a). So the 409 can happen now: "Part of this time is on “Disk 1”, which is not connected." With one folder, `partial=1` then finds nothing to read and answers 404.
- **409 `disks`:** one entry per disk id, in id order. `from` and `to` are the disk's known span clipped to the asked range, and are left out when not known. `label` comes from `recording_disks`, else "Disk <id>". Id 0 (a folder that is not a disk) is "Recordings folder", with the text "Part of this time is in the recordings folder, which can't be read now." Several disks: "…on “Disk 2” and “Disk 3”, which are not connected."
- **404 texts:** "nothing was recorded in that time" (as now, also for a path the lookup does not know); "The recordings in that time can't be read." when segments were there but all were skipped; "Nothing recorded in that time can be read: it may be on “Disk 2”, which is not connected." when nothing readable was found and a disk was unavailable.
- **The report used after writing.** The 409 and 404 decisions use `List` (and `WriteClip`'s report when it wrote nothing). Once bytes are sent, the gaps and "left out" come from `WriteClip`'s own report, which holds the lookup's unavailable disks and any that stopped answering during the write. "; left out: …" is written whenever that list is not empty, not only with `partial=1`: a disk can stop answering between the list and the write.
- **`Amax-Gaps`:** the `Joined` gaps, plus, for each unavailable disk, its span (or the whole asked range when not known) clipped to the asked range, before the clip's first frame and after its last. A piece shorter than 1 second is dropped, as first and last frames rarely fall exactly on the asked times. Overlaps are merged; oldest first. Time after a clip that stopped at a longer break, a change of tracks or an unreadable segment is not a gap: `Amax-Clip-End` shows where the clip stops. Likewise, an asked range that starts in a break is exported from the first recording after it (the start of the list's first span), as `/get` needs a segment that covers the clip's start; the stretch before it is not a gap, and `Amax-Clip-Start` shows where the clip starts.
- **At most 40 gaps in `Amax-Gaps`** (about 2.5 KB). Go's HTTP/1.1 client refuses trailers longer than its 4 KB read buffer ("suspiciously long trailer after chunked body"), and the app reads lines of up to 16 KiB; a camera that keeps reconnecting can give hundreds of joined gaps in 2 hours. A clip with more is followed by `Amax-Gaps-More: <n>`, sent undeclared (`http.TrailerPrefix`), so the declared trailers stay as designed. The `exports` row keeps every gap.
- **Audit text:** times in UTC to the millisecond, trailing zeros dropped (`2026-12-10T09:00:10.8Z`). "; asked" appears when either end differs at that precision. At most 10 gaps, then "and <n> more". Gaps read `<from> to <to>`.
- **A segment that can't be read part way** ends the clip cleanly (`Stop = "unreadable"`) and the export is recorded for the shorter range it covers; it is not `export.incomplete`. With fragmented MP4, `WriteClip` returns an error after bytes only when the client goes away, stops reading (below) or the request ends, so only that is `export.incomplete`.
- **A client that stops reading** but keeps the connection open (a phone app suspended part way, a laptop gone to sleep) would hold the export, and every segment of the clip `WriteClip` has opened, for ever: the API's `http.Server` has no `WriteTimeout`, as exports and event streams run for hours. On Windows those segments then can't be deleted by retention or `FreeUp`; elsewhere their space isn't freed. So `clipWriter` sets a write deadline of `exportWriteTimeout` (30 s) before each write, as the recorded-video service's `writeTimeoutWriter` does (10 s), and once more after the export is recorded, for the last bytes and the trailers that net/http sends after the handler returns (net/http clears the deadline once the answer is finished). A write that times out fails, `WriteClip` returns and closes its files, and the export is `export.incomplete` and broken off. Test: `TestExportStalledClientTimesOut`. `TestExportDiskUnavailable` also covers a disk that stops answering between `List` and `WriteClip`.
- **`partial`** accepts `1`, `true`, `0`, `false` or nothing; anything else is 400.
- **`store.Export`** gains `AskedStart`, `AskedEnd` (`asked_start`, `asked_end`) and `Gaps []ExportGap` (`gaps`, always a list). NULL asked columns read as `Start` and `End`; a zero asked time on `AddExport` is stored as `Start` or `End`. `gaps` is `''` when there are none.
- **`playback.down`** no longer says export stops: export reads the recordings in the server, not over the port. The detail is "Recordings can't be played, because … Live video, recording and export carry on." (section 11.1); from step 3c, without MediaMTX, it ends "Export still works." instead.
- **For step 7:** with `partial=1`, an unavailable disk whose span lies between two readable parts makes a hole longer than 10 seconds, which ends the clip there; the readable part after it is not exported. Step 7 should let `WriteClip` join across the spans of unavailable disks (for example `ClipOptions` gaining the holes it may cross, reported in `Joined`), or have the app export the rest separately.
  - As built in step 7: `ClipOptions.Holes` are the unavailable disks' spans (clipped to the asked range; all of it when not known; `To` + 10 minutes), and `WriteClip` joins two segments when the time between them outside the holes is at most `MaxJoinGap`. The joined time is reported in `Joined` and, being an unavailable disk's, also among the gaps, so the trailers and the audit read as before. Without `partial=1` the 409 stands. Test: `TestExportJoinsAcrossUnavailableDisks`.

### 10.9 Events

- `storage.pruned` gains `disk_id` and `disk` (label). `files`, `bytes`, `free` and `total` are for that disk.
- New admin event `storage.disks`: `{"disk_id","label","state","reason","mode","change"}` where `change` is `added`, `removed`, `updated`, `offline`, `online`, `access`, `full`, `moved`, `swapped`, `adopted`, `relocated` or `unstable`. At most one per disk per 10 seconds; `moved` at most one per plan pass.
- As built in step 7: `moved` has `moves` (how many streams moved) and `disk_id` 0; `swapped` is sent for each of the two disks. A change held back by the 10 seconds is sent with the disk's newest state at the next probe round (section 15, step 7).

### 10.10 Audit actions

`recording_disk.add`, `.adopt`, `.relocate`, `.update`, `.use_found`, `.remove`, and by `server`: `.adopt` (at start), `.swap`. Stream moves are not audited: they are logged and published.

## 11. Health problems

### 11.1 Keys and copy

The area is `storage` unless stated. Problems are per disk, keyed `…:<disk id>`. Step 4 builds `offline`, `unreadable`, `no_access`, `full` and `unstable`, with the severities and copy adapted to a server with no planner yet (section 15, step 4); the others come with the steps that make them possible.

| Key | Severity | Title / detail |
|---|---|---|
| `storage.offline:<id>` | critical if a camera is not recording because of it, else warning (from step 7, also for a disk no camera records onto, with "If it is gone for good, remove it in Server settings › Recording disks; its files are left as they are.") | "Recording disk “Disk 2” is not connected". Detail by reason: missing folder or marker: "The folder /mnt/video2/amaxvms can't be found, or has lost its .amaxvms-recordings file." Wrong disk: "A different disk is connected at /mnt/video2/amaxvms." Then: "Its 42 cameras now record on other disks." (with one camera, "Its camera now records on another disk.") "Their video on it, from 15 Nov to 15 Dec, can't be played until it is back. Connect the disk again: its video plays again by itself." When no disk can take them: "…so 42 cameras are not recording." |
| `storage.unreadable:<id>` | critical | read_only: "“Disk 2” has become read-only". io_error: "“Disk 2” has read or write errors". not_answering: "“Disk 2” isn't answering". Detail: "Its cameras moved to other disks. Check that the disk is connected and working; it is used again by itself once it works." |
| `storage.write_errors:<id>` | warning | "Recording onto “Disk 2” keeps failing". "MediaMTX could not write recordings to it, though the server's own test passes. Its cameras moved to other disks. It takes new recordings again at 15:10." |
| `storage.no_access:<id>` | warning | "The server can't write to “Disk 3”". "It waits for access to <path>." then the grant text. "The disk is used as soon as the server can write to it." |
| `storage.full:<id>` | critical | "Recording disk “Disk 1” is full". "Only 3 GB is free, and deleting the oldest recordings can't free more. Bookmarked recordings or other files may fill it: free some space, or add a disk." |
| `storage.no_disk` | critical | "No disk can take recordings". "Every recording disk is full, stopped or not connected, so 12 cameras are not recording. Add a disk, or let a stopped disk take recordings again." |
| `storage.drain_stuck:<id>` | warning | "“Disk 1” can't stop taking recordings". "No other disk has room for its cameras, so they keep recording on it. Add a disk, or free space on another." |
| `storage.unstable:<id>` | warning | "“Disk 2” keeps dropping out". "It has dropped out 3 times in the last hour, so it takes no new recordings until it has stayed connected for an hour. Check its cable, power or network." |
| `storage.shared_space:<id>` | warning | "“Disk 1” and “Disk 3” share their space". "They are folders on one disk, so the server treats them as one. Remove one of them." |
| `storage.retention` | warning | "The disks can't keep 30 days of recordings". "At today's rate they hold about 18 days, so the oldest recordings go before their time. Add a disk or keep recordings for less time." |
| `storage.short:<cam>` | as now | From real coverage across disks: "Recordings of Camera 5 from before 12 Dec were deleted early. Its oldest recording is from 12 Dec, so it holds about 3 days of its 30." With a hole: "Camera 5's recordings from 20 Nov to 24 Nov were deleted early to make room." With an offline disk holding some: "Some of its recordings are on “Disk 2”, which is not connected." The action text "Add disk space" becomes "Add a disk". |
| `storage.clock`, `storage.unchecked`, `storage.set_aside` | as now | `set_aside` lists every disk's folder |
| `playback.down` (area `server`, from step 3a) | critical | "Recorded video can't be served on port 9996". "Recordings can't be played, because the server can't listen on port 9996 (<error>). Another program may be using the port, or the system may keep it for itself. The server keeps trying, and playback works again by itself once it can listen. Live video, recording and export carry on." Without MediaMTX (from step 3c the service runs without it too, and `media.missing` says live video and recording are off) the last sentence is "Export still works." instead. (From step 3b export does not use the port.) |
| `recording.stopped:<cam>` (area `recording`) | as now | Also raised when the freshness check finds no new video (section 4.4) |

### 11.2 Severity and timing

Debounce stays 60 seconds (health.go :56). Rules match on area, so existing `storage` rules still fire for the per-disk keys.

### 11.3 Upgrade rename

`EnsureFirstDisk` renames, in its transaction, the entries of `health_raised` with key `storage.offline`, `storage.full` or `storage.unreadable` to `…:1`, keeping `severity`, `area`, `title` and `since`. It publishes nothing. main.go runs it before `api.Server` restores raised problems (`restoreRaised`, health.go :465), so the renamed keys are simply still raised and nothing is resolved.

The rename alone is not enough: if health.go still raised the bare key, the monitor would resolve `storage.full:1` and raise `storage.full` a minute after the upgrade. So from step 2 health.go keys these three problems by the disk of the folder in use (`api.Server.RecordingsDisk`, set from `media.StartRecordingDisks`), and uses the bare key only when the folder is not a recording disk. Step 4 replaces this with one problem per disk.

A downgrade to 0.19.x long enough for it to raise the bare key again, then an upgrade again, finds the table not empty, so `EnsureFirstDisk` does nothing. So `media.StartRecordingDisks` also runs the rename (`store.RenameDiskProblems`) at every start for the disk the folder in use is, before the health monitor starts (section 6.3, step 7). It changes nothing when no bare key is raised. If both `storage.full` and `storage.full:1` are raised (a short downgrade), the rename keeps the existing `:1` entry and drops the bare one. Test: upgrade, raise the bare key, start again, and no `health.problem` or `health.resolved` is published.

## 12. App

### 12.1 New tab: Server settings › Recording disks

- New file client/lib/screens/recording_disks.dart: `RecordingDisksTab`, `_PoolCard`, `_DiskCard`, `AddDiskDialog`, `_GrantView`, `_RemoveDiskDialog`, `_ReserveDialog`, `_RenameDialog`, `_UseFoundDialog`.
- Added in settings.dart beside System: `add(Icons.storage, 'Recording disks', …)`. `SettingsTab.storage` is added to the enum and to the initial-index switch.
- Hub tile in the "Site" group: "Recording disks" / "Where video is kept; add a disk when it fills up". "Storage" comes out of the "Server health" subtitle.
- Shown to admins only. Hidden when the server answers 404 (older server).

### 12.2 Help text

A short card at the top. "More" opens the second paragraph.

> Recordings are spread over these disks. Each camera stream records onto one disk at a time. The server picks the disk with the most room for it, and moves it when that disk fills up, stops taking recordings or drops out. Video plays, exports and shows in search the same wherever it was recorded. When every disk is full, each camera keeps the same share of its retention on every disk, so the oldest recordings go first.

> Adding a disk here doesn't change the disk itself. To make a disk bigger, or to join several disks into one (RAID, Storage Spaces, LVM), do it in the operating system, then keep using the same folder here. Amax VMS doesn't copy video between disks: video stays where it was recorded until its retention ends. A camera that moves to another disk loses up to one key-frame interval of video.

### 12.3 Pool card

- The existing bar for the sum.
- "9.2 TB free of 16 TB on 2 disks. Recordings use 6.1 TB."
- "At the current rate the disks hold about 34 days."
- Retention not met: "…so the oldest are deleted before 30 days."
- Pool full: "All disks are full: the oldest recordings are deleted to make room."

### 12.4 Disk card

- Label, state chip, path (selectable), a bar with the reserve marked.
- "8 TB · 6.5 TB free · recordings use 1.4 TB · 42 cameras record here · oldest video 15 Nov".
- Menu: "Stop new recordings" / "Take new recordings", "Rename", "Free space to keep…", "Remove…", and "Use this folder as it is…" when offline with reason `missing_marker` or `wrong_disk`.

| State | Chip | Line |
|---|---|---|
| ok, with streams | "Recording" | |
| ok, no streams | "Ready" | |
| full | "Full" | "New recordings go to other disks. Its video is kept until it passes retention." When the pool is full: "Every disk is full: the oldest recordings on it are deleted to make room." |
| draining | "Not taking new recordings" | "Its video plays and is deleted as it passes retention: empty by about 27 Dec. Bookmarked video stays until the bookmark is removed." When empty: "Empty. You can remove it." |
| offline, missing | "Not connected" | "Not connected since 14:02. Its cameras moved to other disks. The video recorded on it plays again when it is back." |
| offline, missing_marker | "Not connected" | "The folder has lost its .amaxvms-recordings file. If the right disk is connected, choose Use this folder as it is." |
| offline, wrong_disk | "Different disk" | "A different disk is connected at this folder." |
| error, read_only | "Read-only" | "The disk has become read-only, often after a disk error. Its cameras moved to other disks." |
| error, io_error | "Disk errors" | "The disk reports read or write errors. Its cameras moved to other disks." |
| error, not_answering | "Not answering" | "The disk stopped answering. Its cameras moved to other disks." |
| error, write_errors | "Recording failed" | "Recording on it kept failing, so its cameras moved to other disks. It takes new recordings again at 15:10." |
| no_access | "Waiting for access" | The grant view (section 12.6). |
| any, unstable | adds "Unstable" | "It has dropped out 3 times in the last hour, so it takes no new recordings until it has stayed connected for an hour." |

The camera sentence in the offline and error lines follows the disk's `away` and `stopped` counts, as System health does (section 11.1), not its `streams`, which counts only streams recording onto it now: "No other disk can take its cameras, so 3 cameras are not recording." when `stopped` is above 0; "Its cameras moved to other disks." when only `away` is; "No other disk can take its cameras, so they keep recording on it." for an error disk (barred for write errors, or slow to answer) that still has streams and no stopped camera; "No camera is recording." for the recordings folder in use when it is no recording disk (id 0, labelled "Recordings folder"), where every camera records; and nothing when no camera would record onto it. `write_errors` gives when it takes new recordings again only when its cameras are not kept on it. The id 0 card has no menu (every change to id 0 is refused with 400); it says instead "This folder is not a recording disk yet, so it can’t be changed here. Add it with Add disk to make it one.".

### 12.5 Add disk dialog

- Title "Add a recording disk". Text: "Pick a disk on the server. Recordings go in a folder of their own on it."
- A radio list in the first-run volume style: "<label> — 7.9 TB free of 8 TB", with "Recordings go in <folder>" editable.
  - Disks in use: "In use as Disk 1", not selectable.
  - The system disk: "The system disk: use it only if there is no other."
- "Another folder", hint "E:\Amax VMS Recordings, /mnt/video2/amaxvms or \\nas\video\amaxvms".
- Footnote: "Use an empty folder on a disk that stays connected. For a network folder give its full network path: the server can't see drive letters mapped by a person."
- Warnings under the chosen volume, from `mount_warning`:
  - `desktop`: "This disk is mounted only while someone is signed in to the desktop. After a restart its cameras record on other disks until someone signs in. Add it to /etc/fstab with the nofail option so it mounts at start-up."
  - `macos_login`: "macOS mounts external disks only after someone signs in. To mount them at start-up, run this once in Terminal:" then `sudo defaults write /Library/Preferences/SystemConfiguration/autodiskmount AutomountDisksWithoutUserLogin -bool true` with a Copy button.
  - `network`: "This is a network folder. If the network or the storage stops, its cameras move to other disks. The README lists mount settings that let the server notice quickly."
- Button "Add disk", run through `withIdentity`.
- While the shared-space test runs: "Checking the disk…".
- On 202: the grant view.
- On 200 (relocation): "“Disk 2” is now at <path>."
- On `foreign`: "This folder holds recordings from another Amax VMS server. Add it only if they are this server's, for example after reinstalling it: its cameras' video will play as this server's cameras with the same numbers." [Cancel] [Add anyway].
- Errors:
  - `same_disk`: "That folder shares its space with “Disk 1”. Use one folder per disk."
  - `nested`: "That folder is inside “Disk 1”, or holds it. Pick a folder on another disk."
  - `not_empty`: "The folder already holds other files. Pick an empty folder."
  - `already_added`: "That folder is already “Disk 2”."
  - `not_connected`: "The server can't see <path>. Check that its disk is connected."
  - `bad_path`: `system` "That is a system folder. Pick a folder on another disk."; `mount_root` "Pick a folder on that disk, not the disk itself."; `link` "Pick the real folder, not a link to it."; `hidden` "Pick a folder that isn't hidden."; `home` "That is a person's home folder. Pick a folder in it."; `data_folder` "That is the server's own folder. Pick another."

### 12.6 Grant view

- Title "Give the server access".
- `command`: "The server can't write to this folder yet. On the server, run this as an administrator:" then the command with a Copy button. "Or open the Amax Server Admin Tool and choose Give access. The disk is used by itself within a minute."
- `mount`: the text, then the mount line with a Copy button. "Then remount the disk. The disk is used by itself within a minute."
- `share`: the text only.

### 12.7 Remove dialog

- Title "Remove “Disk 2”?"
- With video: "Its 1.4 TB of recordings, from 15 Nov to 15 Dec, will no longer play, and the server won't delete them: they stay in <path> until you delete them yourself. 3 bookmarks and 1 incident have video on it. To keep the video, choose Stop new recordings instead, and remove the disk once it is empty. You can add the folder again later to play its video." [Cancel] [Remove disk] (destructive, `withIdentity`).
- Empty: "It held no recordings when last counted. The server counts it again before it is removed." With cameras recording on it, it adds "The cameras recording on it move to another disk first. If no other disk can take them, it is not removed." (Pre-release review: it used to say "It holds no recordings" from a count up to 5 minutes old, or none, and that cameras move even when no disk could take them.) Video all from one day reads "from 16 Dec", not "from 16 Dec to 16 Dec", here, in the health problem and in the audit entry.
- `last_disk`: "Add another disk first: no other disk can take its recordings."
- `fixed`: "The server's -recordings setting names this folder. Take it out of the service's settings in the Amax Server Admin Tool first."

### 12.8 Other dialogs

- **Free space to keep.** Field in GB. Helper: "When a disk has less than this free, new recordings go to another disk, or, when every disk is full, the oldest recordings are deleted. Default: 5% of the disk, between 1 and 50 GB." Raising it asks for identity: "Keeping more free space deletes recordings now."
- **Use this folder as it is.** "Use <path> as “Disk 2” again? Do this only if the right disk is connected there. Recordings already in the folder will play as this server's." [Cancel] [Use folder] (`withIdentity`).

### 12.9 Playback, timeline and export

- `client.recordings()` (client.dart :3616) reads `Amax-Unavailable` and `Amax-Skipped` and returns them with the spans. A 404 is still "nothing recorded", but with `Amax-Unavailable` the app shows the banner instead.
- Timeline: time inside an unavailable disk's span with no recorded span is shaded with the label "Disk not connected".
- Banner above the timeline: "Some recordings of this camera are on “Disk 2”, which is not connected." For viewers, who cannot see disk names: "Some recordings of this camera are on a disk that is not connected."
- Export, on 409 `disk_unavailable`: title "Part of this time can't be exported", text "Part of this time is on “Disk 2”, which is not connected. Export what can be read?" [Cancel] [Export the rest] (sends `partial=1`).
- After an export whose `Amax-Gaps` trailer is not empty: "The clip has gaps: 10:20:58 to 10:21:03. The export record lists them." `Amax-Gaps` lists at most 40; `Amax-Gaps-More` says how many more (section 10.8). `Amax-Clip-Start` and `Amax-Clip-End` say when the clip covers less than was asked, for example when it stops at a recording that can't be read.

### 12.10 System tab, health and models

- System tab: "Recordings disk" becomes "Recording disks": the pool bar and summary, and one line per disk that is not ok (for example "Disk 2 is not connected"). `OtherTabLine`: "Add a disk, or stop one taking recordings, in Recording disks." Each "Recordings by camera" tile gains "· records on Disk 2".
- System health: "Open recording disks" on every `storage` problem except where the accept-clock button applies. The Storage card lists one item per disk ("Disk 1 — 52 GB free of 4 TB · Full") and gets the action "Open recording disks". The command palette gets "Open recording disks" with keywords "disk storage drive volume full add".
- Models: `RecordingDisk`, `DiskState` and `DiskReason` (unknown values map to `unknown`), `DiskGrant`, `RecordingPool`, `RecordingDisks`, `Volume.diskId`, `Volume.mountWarning`, `SystemInfo.disks` (optional), `CameraStorage.recordsOn`, `MediaInfo.recordingsAvailable` and `liveAvailable` (fall back to `available`), `RecordingList.unavailable`. The `storage.pruned` label becomes "A disk fills up".
- `AdminSource` gains `recordingDisks()`, `recordingDisk(id)`, `recordingDiskVolumes()`, `addRecordingDisk(path, {label, reserveGb, adopt})`, `updateRecordingDisk(id, {label, mode, reserveGb, useFound})` and `removeRecordingDisk(id)`. A 404 goes through `olderServer()`.
- board.dart: `storage.disks` and `storage.pruned` raise a new `storageVersion`.
- First run: add "You can add more disks later, in Server settings › Recording disks."
- Playback without live video: the app uses `recordings_available` to offer playback when `live_available` is false.

## 13. Behaviour, case by case

**Upgrade.** The first start adds Disk 1 with the folder in use, adopts any ids in its marker, homes every recorded stream on it, renames the raised storage keys and writes the marker lines. MediaMTX's playback is switched off and the server serves the same port. Nothing else changes for the user.

**Add a disk.** The admin picks a volume or types a folder. The server checks it (Known or New mode), runs the shared-space test if needed, creates and marks the folder. Without rights the disk waits in `no_access` with a grant, and is probed every 10 seconds. Once it works, new, moving and returning streams can go there. A full disk's streams move to it at the next pass.

**Spread while there is room.** New and moving streams go to the disk with the most time left after taking them (Score). Every disk fills at about the same time.

**A disk fills.** It is full at one hour of its own writing left (or its margin). If another disk has six hours of room for them, its streams move there at the next pass, `lo` before `hi`, 20 at a time, sooner if it is already below its reserve. Otherwise they stay and the disk deletes its oldest.

**Every disk is full.** Each disk deletes its own oldest, in FreeUp order. Once a day, off-peak, the balance step moves a few streams so each disk's demand matches its size. Each camera then keeps the same share of its retention on every disk.

**Stop new recordings (drain).** Its streams move at once (urgent, by Score). Its video still plays; retention and the guard still run. "Empty by about <date>". If no other disk can take a stream, it stays and health says so.

**Remove.** The disk leaves the list. Its streams move first. Its files stay; the server no longer plays, counts or deletes them. Step-up when it holds video. Adding the folder again brings the video back, by the marker's uid.

**Disk drops out: pulled, unmounted, wrong disk.** The next probe (within 10 seconds) finds the folder or marker missing. The disk goes `offline` and its streams move. Recording resumes on the new disk within about 10 seconds plus the next key frame. Its video leaves the timeline, which shades it "Disk not connected".

**Read-only after an error.** The write probe fails with EROFS or the read-only flag is set: `error/read_only`, streams move. Its video still plays.

**Input/output errors.** EIO: `error/io_error`, streams move. Reading is still tried, and unreadable segments are skipped.

**Quota or no space.** ENOSPC or EDQUOT: the disk counts as full for a minute, so its streams move if another disk has room.

**MediaMTX cannot write, but the probe passes** (for example a permission change on a sub-folder). The log watch sees the recorder errors, moves the stream, and bars the disk for an hour when two streams fail.

**Hung network mount.** The probe does not return within 5 seconds: `error/not_answering`. Streams move to another disk that takes recordings; with none, they stay, as MediaMTX may still be writing (section 15, step 6). If MediaMTX's path is stuck closing its old recorder, the watchdog restarts MediaMTX after 45 seconds. The disk's own maintenance stops; other disks carry on. Playback skips the disk after 5 seconds and reports it unavailable.

**Disk comes back.** Three good probes in a row (30 seconds) and the disk is online again. Its video plays again; retention and the guard catch up. After 2 more minutes of staying up, streams whose preferred disk it is move back, if it has six hours of room for them.

**Late mounts at boot.** The server starts and plans at once. Streams of a disk that is not mounted yet record on other disks. When it mounts, it counts as back after three good probes (20 to 30 seconds), and 2 minutes later, at the next pass (once a minute), the second streams move back: about 2½ to 3½ minutes after it appears. Main streams follow at the next pass at least 2 minutes later (the pair rule, section 3.4 step 5), so about 4½ to 5½ minutes after it appears, or later for a busy camera (10 minutes at most after it first qualified). A disk that keeps dropping out is marked unstable instead.

**Reinstall with the same folder.** The new install's first start (or setup) finds the marker, takes over its disk id, rewrites the server line and audits it. The old video plays as this server's.

**Restart.** Disks, homes and scan totals are read from the database. Each disk is probed, the plan runs, the configuration is written, and then MediaMTX starts. With no disk writable the server still runs, with recording off and a critical problem.

## 14. Command line, Admin Tool and services

### 14.1 `amaxvms add-disk`

`amaxvms add-disk [-data dir] [-label name] [-adopt] <folder>` (new file cmd/amaxvms/adddisk.go, dispatched with the other subcommands in main.go).
- Needs root or Administrator.
- Runs `CheckRecordingFolder` (New, or Give when the folder is listed or its marker qualifies: New's rules on the path, without those on what the folder holds), creates the folder and marks it.
- On a file system with owners, gives the folder to the service account with the existing code: `giveTree` (chown_unix.go) on Linux, `systemService.Own` on macOS, `giveFolders` (icacls) on Windows.
- On a network folder or a file system without owners it does not try. It prints the grant text instead and exits with status 2.
- Opens the database with `openExisting` and then `own()`s `amaxvms.db`, `-wal` and `-shm`, as `reset` does.
- Registers the folder (origin `tool`), or only grants access if the row exists.
- The running server reads the disk list every 10 seconds, so no restart is needed. It prints: "Added. The server records onto it within a minute."
- Root never acts on a path only because the database lists it. A path is acted on only when typed or clicked, and always after `CheckRecordingFolder`.

`amaxvms disks [-data dir] [-json]`: lists the disks and their last known state, for support. Read-only.

As built (step 8; cmd/amaxvms/adddisk.go, section 15, step 8):
- Without `-data` both commands use the installed service's data folder (from its definition), else the default one.
- The order: the path's text (`bad_path`); on Windows a mapped drive letter (`not_connected`, `why` `mapped_drive`); a look at the folder (a file is `bad_path`); a folder whose marker names another listed disk is refused with `already_added` and pointed to the app, which can tell whether that disk is still connected at its own folder (the tools do not relocate); `CheckRecordingFolder` (Give, for a listed folder whose marker names that disk, or a folder whose marker names this server or one it took over, or another server with `-adopt`; New otherwise, a listed folder with no marker included: the app may have added it while the server could not read it, so root checks what it holds before giving it, pre-release review). Give, added after review, keeps New's rules on the path (system folders but `<data>/recordings` and the data folder, links, hidden folders, a disk's root or mount point, the data and program folders) and leaves out only those on what the folder holds (`not_empty`, `foreign`): the tools run as an administrator and give the folder away, and the database, which the service account can write, may name any folder, so a listed disk's origin never exempts its folder; a missing parent is `not_connected`; another server's marker without `-adopt` is `foreign`; a volume id shared with a listed disk is `same_disk`. Each look waits at most 10 seconds, so a hung network folder gives `not_connected`.
- The tools do not run the write-and-delete test of section 4.5: it needs the other disks' upkeep held, which only the server can do. A disk added with a tool is saved with origin `tool`, `await_access` set and `space_checked` null, and the server checks it itself once its probe finds the folder connected and writable: volume ids, then the write-and-delete test against the disks whose free space is within 1 GiB (`checkToolSpace` in media/diskadmin.go, once the planner runs). Until then it takes no recordings ("the server checks it before it records there" in `amaxvms disks`). A disk found to share its space with a listed one is not removed (the administrator asked for it): both join one space group, planned and cleaned as one, with the `storage.shared_space` warning, as at run time. A check that fails (the folder can't be read) is tried again after 10 minutes.
- A folder that is a listed disk already (one waiting for access, the grant advice's command) is only made, marked and given; `-label` is used only for a new disk. A folder whose top is the service account's already is left as it is but for the marker (Linux `chownTree`, and on macOS `GiveFolder` too), so giving it again does not repair rights lost further down; the tool does not claim it does. A listed folder whose marker names another disk is refused (`wrong_disk`, pointed to the app) and its marker is left as it is; another server's marker there is taken over only with `-adopt`, with the `recording_disk.adopt` audit entry in the same transaction (`store.AdoptForDisk`).
- While the database lists no disk (one from before recording disks, or a server that has not started since the upgrade) the tools add none: the server lists the folder in use as Disk 1 only while it lists none, so a tool's disk would take its place (409 in the Admin Tool). A new disk also waits for first-run setup (an account exists), which may still replace Disk 1 only while it is the only disk; the listed disk's own folder may be given before.
- On a network folder or a file system without owners it prints the grant text and exits with status 2, unless the grant is of kind `mount` (a file system whose mount sets every file's owner: vfat, exfat, ntfs, ntfs3, fuseblk, cifs or smb3 on Linux; exfat or msdos on macOS) and the folder, or the folder above it, is the service account's already (mounted with `uid=` the account), when it adds the disk and gives nothing; it then checks the folder it made is the account's. NFS and the other `share` kinds always get the advice: they keep real owners, so a folder and marker the tool made as root would be root's (or nobody's with root_squash).
- The database files are given to the service account after the add (all three, when they exist); `amaxvms disks` gives only the journal files it made. The marker is given too.
- The audit log says `recording_disk.add` (and `.adopt` with `-adopt`) by "server computer" from "local", as the Admin Tool's restore says.
- `amaxvms disks` prints each disk's id, label, folder, what is found there now (connected, waiting for access with the grant advice below the table, not connected with why, another disk connected there), in use, set by `-recordings`, free space and the server's last count of its recordings; `-json` gives the same as the Admin Tool's `GET /api/disks`. It reads the folders and the database only, not the running server's probe.

### 14.2 Grant advice

`media.GrantFor(dir, fsType, network, account)` returns the `grant` object:

| Where | Kind | Text and command |
|---|---|---|
| Linux, ext4/xfs/btrfs/zfs/f2fs | command | `sudo /usr/bin/amaxvms add-disk '/mnt/video2/amaxvms'` (the server's own `os.Executable`) |
| Linux, vfat/exfat/ntfs/ntfs3/fuseblk | mount | "This disk's file system (exFAT) has no owners, so the folder can't be given to the server. Mount it with the server's account as owner, for example in /etc/fstab:" `UUID=<uuid> /mnt/video2 exfat uid=amaxvms,gid=amaxvms,umask=077,nofail 0 0` |
| Linux, cifs | mount | "Mount the share with the server's account as owner, for example:" `//nas/video /mnt/video2 cifs credentials=/etc/amaxvms-nas,uid=amaxvms,gid=amaxvms,file_mode=0600,dir_mode=0700,soft,nofail,_netdev 0 0` |
| Linux, nfs/nfs4 | share | "On the NAS, let user id <uid> write to this folder (the amaxvms account on this server), or export it with all_squash,anonuid=<uid>,anongid=<gid>. Mount it with soft,timeo=50,retrans=2,nofail,_netdev." |
| macOS, apfs/hfs | command | `sudo '/Library/Application Support/Amax VMS/amaxvms' add-disk '/Volumes/Video2/Amax VMS Recordings'` |
| macOS, exfat/msdos | mount | "Disks formatted as exFAT or FAT can't give a folder to the server. In Finder, choose Get Info on the disk and tick Ignore ownership, or format the disk as APFS." |
| macOS, smbfs/nfs | share | "The server can write only to network folders mounted for the whole computer. Mount it with /etc/auto_master, as the README shows." |
| Windows, local NTFS/ReFS | command | `"C:\Program Files\Amax VMS\amaxvms.exe" add-disk "E:\Amax VMS Recordings"` in an administrator Command Prompt |
| Windows, UNC or network drive | share | Service on a virtual, system or network-service account: "On the NAS, give the computer account CORP\VMS01$ Change rights on the share and Modify rights on the folder." Workgroup computer: "This computer isn't in a domain, so the NAS can't know it. Set the Amax VMS service to log on as an account the NAS knows (in Services), then give that account Change rights." Named account: "Give CORP\svc-vms Change rights on the share and Modify rights on the folder." |

- The account comes from the running server (`os/user.Current()`), and the domain from `NetGetJoinInformation`. The `serviceAccount` constant is not used for this.
- As built (step 7): until step 8 added `add-disk`, the three `command` rows gave `sudo mkdir -p '<folder>' && sudo chown -R '<account>' '<folder>'` (Linux, macOS) and `mkdir "<folder>" 2>nul & icacls "<folder>" /grant "<account>:(OI)(CI)M"` (Windows) instead.
- As built (step 8): the `command` rows give the `add-disk` line above, with the text "The server can't write to this folder yet. On the server, run this as an administrator, or open the Amax Server Admin Tool and choose Give access. The disk is then used by itself within a minute:" (Windows: "run this in a Command Prompt opened as administrator"). The program and folder are quoted only when they need it, and there is no `-data`: `add-disk` uses the installed service's data folder.
- The Admin Tool's **Give access** button is disabled for `share` and `mount` kinds and shows the text.

### 14.3 `-recordings` and `-min-free-gb`

- Both stay. `-recordings` means "this folder is a recording disk": it is added at start if missing, by the Known rules, and marked `fixed`.
- `recordings-folder` keeps naming Disk 1's folder, so a downgrade finds it. It is rewritten if Disk 1 is relocated.
- `-min-free-gb` is the default reserve for every disk.

### 14.4 Admin Tool (admin.go, admin.html)

- The "Recordings folder" field and its confirmation give way to a "Recording disks" table: label, folder, state, free.
- **Give access** for `no_access` disks of kind `command`; **Add disk** folder box (check, create, grant, register).
- The single "Video" box becomes one box per disk.
- New handlers `GET /api/disks`, `POST /api/disks` and `POST /api/disks/{id}/grant`. They open the store as the account tools do, with `own()` afterwards.
- Save and restart: when the service args have `-recordings`, the tool makes sure that folder is in the list, then drops the argument, so the disk is no longer `fixed`.
- Note: "Add, stop and remove disks in the app too: Server settings › Recording disks."
- As built (step 8): the table shows each disk's label, folder, what is found there now, free space and recordings, with **Give access** for a disk waiting for access whose grant is a command, and **How to give access** (the advice) for the others. **Add disk** takes a folder and a label; a folder with another server's recordings asks first, then adds with `adopt`. The handlers run the same code as `add-disk` (`diskTool` in adddisk.go): `POST /api/disks` answers 200 with `id`, `label`, `path`, `given`, `adopted` and `message`; a refusal is 400 (`bad_path`), 409 (`nested`, `same_disk`, `not_empty`, `foreign`, `already_added`, `wrong_disk`, or the server has not started in the data folder yet, has listed no disk yet, or, for a new disk, first-run setup is not done) or 422 (`not_connected`, or `grant` with the advice for a folder the tool can't give), with `error`, `code`, `why`, `disk_id` and `server`. `POST /api/disks/{id}/grant`, with `path`, adds the disk's own folder again, which only makes, marks and gives it (404 for an unknown disk). The page asks first, naming the folder, and sends the folder it showed: a `path` that is missing or is not the disk's folder now is 409, so root gives only a folder the administrator saw and agreed to, never one only because the database lists it. `GET /api/disks` gives `disks` (as `amaxvms disks -json`), `in_use` and `fixed`; with no database yet, an empty list.
- As built (step 8): the settings no longer take `recordings_dir` (it is ignored). On Save, a `-recordings` folder that is a listed disk is dropped from the arguments and named in the `recordings-folder` file instead (the file is removed when the folder is `<data>/recordings`), given to the service account, so the server records there after the restart as before and the disk is no longer fixed. A folder the server has not listed yet keeps the argument until a later Save. The file is written as a new file of a random name (`os.CreateTemp`, `O_EXCL`), then renamed: the data folder is the service account's, so a file of a fixed name there could be a link it planted, which a write as root would follow. The free-space setting reads "Free space to keep on each recording disk". The status's `video_disk` is gone; the page shows one box per disk from `GET /api/disks`.

### 14.5 Linux (systemd, service_linux.go)

- `After=network-online.target time-sync.target local-fs.target remote-fs.target`. `Wants=` unchanged. `RequiresMountsFor=` is not used: it would stop the service starting while a disk is missing.
- Recordings entries in `ReadWritePaths` get the `-` prefix (`ReadWritePaths=-/mnt/video2/amaxvms`), so a missing disk does not stop the unit.
- New disks need no unit change: `ProtectSystem=full` leaves /mnt, /media, /srv and /data writable, and system folders are refused anyway.
- README: mount with `nofail` in /etc/fstab; optionally `sudo chattr +i /mnt/video2` while unmounted, so nothing can be written into an empty mount point; NFS and CIFS options as in section 4.6.
- The volume list marks `/media/<user>/…`, `/run/media/<user>/…` and `uhelper=udisks2` mounts with `mount_warning: "desktop"`. As built (step 7): `uhelper` is a libmount option that /proc/self/mounts does not show, so it is read from /run/mount/utab (`OPTS=uhelper=udisks2` with the mount's `TARGET`).

### 14.6 Windows

- Local NTFS or ReFS folders are usually creatable by `NT SERVICE\amaxvms`. Otherwise Give access or `add-disk`.
- Network folders: UNC paths only. Mapped drive letters are refused with the hint. The service is `DelayedAutoStart`; late network folders are handled by section 3.5.

### 14.7 macOS

- /Volumes disks are listed and marked `mount_warning: "macos_login"` unless AutomountDisksWithoutUserLogin is set (read from /Library/Preferences/SystemConfiguration/autodiskmount.plist). As built (step 7): read with `/usr/bin/defaults read /Library/Preferences/SystemConfiguration/autodiskmount AutomountDisksWithoutUserLogin`, which reads binary and XML plists alike; not set, or unreadable, counts as not set.
- README: the AutomountDisksWithoutUserLogin command; `sudo mdutil -i off /Volumes/Video2` to stop Spotlight indexing video; autofs for network folders. As built (step 10): the README gives an autofs example (a `/-  auto_amaxvms` direct map in /etc/auto_master, an smbfs line in /etc/auto_amaxvms mounting under /Volumes, which is not a system folder, and `sudo automount -cv`), which the share advice for smbfs and nfs points to. On Windows it says that `NT SERVICE\amaxvms` reaches a share as the computer account, as the share advice does.

## 15. Build order

One pull request per step. Each step passes the full server gates (gofmt, go vet on Linux, Windows and macOS, go test ./..., go build ./...) and, from step 9, the app gates. Each leaves the server working.

1. **Reader package, standalone** (section 9). New files under server/internal/recordings only, plus go.mod and go.sum. No wiring. Ported MediaMTX tests and new tests (section 16.1). The version test checks every `MEDIAMTX_VERSION:` pin equals `MediaMTXVersion`.
2. **Store.** The three tables, settings keys, `exports` columns, store API, `EnsureFirstDisk` (with adoption and the health rename) called at start for the current folder, `SetFirstDisk` in setup, backup trim and restore keep. Media still uses its one folder. Also in this step, as the rename needs them: `ReadMarker` and `WriteMarker` (section 6.1), media/firstdisk.go (section 6.3), and the three storage health keys by the disk in use (section 11.3). The `exports` columns are added but not yet written; the `Export` struct gains them in step 3b.
3. **Serve recorded video from the server.**
   - 3a. `playback: false` in RenderConfig. `AllowVideo` extracted from `MediaAuthHandler`. `recordings.Server` on the playback port with `FixedRoots`-like folders for the one folder. release.yml loses the `latest` branch and the version test refuses it. Built as section 9.4 and 10.6 describe: `media.Manager.RecordingFolders` and `NoteSkipped`, `api.Server.AllowVideo` over a shared `allowVideo`, and the listener in main.go's `FindBinary` branch until 3c, kept trying by `serveRecordedVideo`, with `playback.down` in health while it can't listen. Tests: `TestRenderConfig` (`playback: false`, no playback listener lines), `TestRecordingFolders`, `TestNoteSkipped` (with a file noted while a guard pass runs) and `TestIsStreamFolder` (with a volume's root as the recordings folder) (media), `TestAllowVideo`, `TestRecordedVideoServer` (api: the player's list and clip, 401 without credentials, "not configured" and 404, and export through the new listener) and `TestHealthWhenRecordedVideoCantListen` (api), `TestServeRecordedVideoTriesAgain` (cmd/amaxvms), and `TestReadMediaMTXPinsFindsLatest` and the `Listening` checks in `TestListenAndServeWaitsForThePort` (recordings).
   - 3b. Export in-process with gaps, trailers, audit and `exports` columns. `partial` is accepted. As built (section 10.8): the one recordings folder can already be unavailable (missing, unreadable or not answering), so the 409 can happen with one disk; `Amax-Gaps` lists at most 40 gaps and `Amax-Gaps-More` the rest; the `playbackClient` path is removed; `playback.down` no longer says export stops. Tests: `TestExportClip` (covered range, joined gap, trailers, audit text, export record through verify, "nothing recorded" and "can't be read", 503 without the service), `TestExportDiskUnavailable` (409 with labels and spans, `partial=1` with the left-out time among the gaps and in the audit, unknown spans, several disks, nothing readable, the one folder not connected, a folder without a disk number, a disk that stops answering between the list and the clip), `TestExportUnreadableEndsClipCleanly`, `TestExportStalledClientTimesOut` (a client that stops reading: the handler returns, `export.incomplete`, no segment left open), `TestExportCutOffIsAudited` and `TestClipGapsAndAuditText` (api/export_clip_test.go), `TestRecordedVideoServer` exporting through the service, and `TestExportAskedRangeAndGaps` (store).
   - 3c. Disks-independent start: reader and export without MediaMTX; `GET /api/v1/media` always returns streams with `recordings_available` and `live_available`; the relay maps `playback` always. As built (sections 7.3, 9.4 and 10.5): `media.RecordingsFolder` replaces `Manager.RecordingFolders`; main.go builds and starts the service before the `FindBinary` branch (`newRecordedVideo`) and maps the relay with `relayPorts`; `media.Settings.WithDefaults` gives the port and folder without a Manager; `api.Server` gains `PlaybackPort` and `CamerasChanged`; the `media.missing` detail adds "Recordings already made still play and export."; `playback.down` without MediaMTX ends "Export still works." in place of "Live video, recording and export carry on." Retention, the guard and scans without MediaMTX wait for steps 4 and 5. Tests: `TestRecordingFolders` (media: no Manager, `SetCameras`, `Follow`), `TestMediaWithoutMediaMTX`, `TestMediaUnavailable` and `TestMediaFollowsCameras` (api: the fields with and without MediaMTX, a camera added through the API known to recorded video at once), the `media.missing` detail in `TestHealthWhenMediaMTXIsDown`'s no-media case, the no-MediaMTX case of `TestHealthWhenRecordedVideoCantListen`, `TestServeWithoutMediaMTX` (cmd/amaxvms: `serve` with no MediaMTX binary lists, plays and exports a fixture segment, and `/api/v1/media` says so) and `TestRelayPorts`.
4. **Disk registry and probes.** `media.Disks` with one or more rows, markers with ids, probes and states, swap, `use_found`, per-disk health keys, `Lookup` for the reader, `NewManager` no longer failing on a folder, `Manager.Restart`, systemd `-` prefix and mount ordering. With one disk this behaves as today, plus better failure detection.
   - As built: server/internal/media/disks.go (`Disks`, `NewDisks`, `Start`, `DiskStatuses`, `Lookup`, `UseFound`, `OnRecordingsDown`), diskfs.go with diskerr_unix.go, diskerr_windows.go and diskspace_*.go (the probe's file system and the error mapping of section 4.1), and api/disks.go (`DiskControl`, the per-disk health problems). main.go builds the disks before the recorded-video service, runs the first probe round before anything reads them, gives them to `api.Server.Disks`, uses `Disks.Lookup` for the reader (the `RecordingsFolder` of step 3c stays, for tests) and tells the media manager through `OnRecordingsDown(Manager.SetRecordingsDown)`. Since there is no planner yet, every camera records into the folder in use: while that disk can't take recordings (offline, error or no_access) the manager renders every path `record: false`, and the guard, retention and unreadable sweep skip it, as the old marker check did. `Manager.Restart` is built; the watchdog that calls it comes with the planner (step 6). Differences from the sections above, all because step 4 has no planner, scans or disk endpoints yet:
     - `error/link` applies only to disks added by the app or a tool. The folder in use and the `first`, `flag` and `setup` disks may be reached through a link, as they always could (section 6.2: only New-mode folders are refused for links).
     - A marker the service may not read (EACCES) on a `first`, `flag` or `setup` disk counts as present, as the old check (which only looked for the file) did; the probe then goes on to the write test.
     - A marker with a `server:` or `disk:` line the server did not write (written or changed by hand; `ErrBadMarker`) is left as it is. Its good lines still count (`ReadMarker` returns them with the error): a good `disk:` line of this disk is this disk, and one of another disk is `wrong_disk`. With no good `disk:` line, it counts as present for disk 0 and for a `first`, `flag` or `setup` disk, as the old check did, and is `wrong_disk` for a disk added by the app or a tool.
     - `full` is Room ≤ Margin and the forced minute after ENOSPC or EDQUOT: there is no Load before step 6. The health problem `storage.full:<id>` is raised as before (free space under half the reserve, where the guard can't keep up) or when a write was refused for want of space, not for every disk in state `full`: a single disk that is always full, with the guard deleting the oldest, is not a problem. It is raised only for the disk in use while MediaMTX runs: nothing writes to the other disks, and the reserve (`-min-free-gb`) was chosen for the disk in use.
     - Severities and copy (section 11.1) are adapted: a problem of the disk in use stops recording, so `offline`, `unreadable` and `no_access` of the disk in use are critical and say "No camera is recording."; `no_access` of the disk in use is critical, not a warning. Another disk's `offline` raises nothing until step 7 adds a way to remove a disk: in step 4 another disk can only be a folder recorded into before `-recordings` changed, which may have been retired for good, and its warning could never be cleared. (From step 7 it is a warning that says how to remove the disk.) Nothing says cameras moved, as nothing moves yet. The folder in use when it is no listed disk is disk 0 for the probes: its problems keep the bare keys and old titles, and it needs only a marker file (any marker).
     - Lookup (section 10.7) treats a disk with no scan row as never scanned: it is searched when readable. When it can't be read, it is reported in `Unavailable` (with no span) only when it is the disk in use. Until step 5 scans the disks, that is every disk, and until step 7 nobody can remove one: reporting an old disk that is gone for good would make every export answer 409 `disk_unavailable`, and the app does not send `partial=1` until step 9. Step 5 decides what an unreadable disk with no scan row means once scans exist.
     - A `-recordings` folder whose marker names a listed disk that is not at its own folder now moves that disk there at start (`RelocateRecordingDisk`, audit `recording_disk.relocate`), so a drive letter or mount point that changed needs no action. A `recordings-folder` or data folder that is not listed stays disk 0 and only logs a warning. The `recordings-folder` file is not rewritten.
     - `SwapDiskPaths` writes the audit entry `recording_disk.swap`; `use_found` writes `recording_disk.use_found` (`NoteUseFound`). Neither publishes `storage.disks` until step 7, which adds the event; they are logged.
     - `NewManager` no longer makes or checks the recordings folder; it makes `<data>/recordings` when it can, as the probe does. A missing `-recordings` folder is never made at start.
     - A disk's drop-outs in the last hour and the end of its being unstable are saved in `recording_disks` (`drop_outs`, JSON unix ms, and `unstable_until`; `SetDiskDropOuts`), next to `offline_since`, whenever a drop-out changes them, and read back at start: a restart, or a crash the flaky disk caused, neither forgets drop-outs nor clears `storage.unstable:<id>` (`TestDiskDropOutsKeptAcrossARestart`, media; `TestDiskDropOutsSaved`, store; found in the pre-release checks).
   - Tests: `TestDiskProbeStates` (with markers that have lines the server did not write), `TestDiskRecoversAfterThreeGoodProbes` (with unstable after three drop-outs and `offline_since` across a restart), `TestDiskUnstableUntilAnHourAfterTheLastDropOut` (drop-outs at 0, 50 and 55 minutes, and one more while unstable), `TestDiskNotAnswering`, `TestDiskFillsAndAdoptsMarkers`, `TestDiskSwap`, `TestDiskUseFound`, `TestDisksFromTheFirstDisk` (flag, file and data folder; a missing `-recordings` folder is not made), `TestDisksFolderInUseThatIsNoDisk`, `TestDisksLookup`, `TestDisksLookupLeavesOutAnOldDiskThatIsGone`, `TestDisksTellTheManagerToStopRecording`, `TestManagerRestart`, `TestStartRecordingDisksMovesADiskToTheRecordingsFlagFolder` (media); `TestRecordingDisks` (swap audit), `TestRelocateRecordingDisk`, `TestNoteUseFound` (store); `TestHealthProblemsPerDisk` (another disk not connected or low on space raises nothing), `TestExportWithAnOldDiskThatIsGone`, `TestHealthUpgradeWithDiskProbes` (api); `TestSystemdUnit` and `TestSystemdUnitRecordingsDisk` (cmd/amaxvms: the `After=` line and the `-` prefix).
5. **Per-disk workers.** Guard, retention, unreadable cleanup and scans per disk; `FreeUp` over several folders; `recording_disk_paths`; snapshots for `/system` and `/health`; the shared naming from `recordings` used by media. `storage.short` from coverage.
   - As built: server/internal/media/diskwork.go (the upkeep turns, `scanFolder`, `DiskPruned`, and `Disks.RetentionPaused`, `AcceptClock`, `DeletedEarly`, `UncheckedRecordings` and `NoteSkipped`) and upkeep.go (`upkeep`: the clock watch, what the guard deleted early and what the unreadable checks could not read, shared by `Disks` and the `Manager`, and `checkUnreadable`, one disk folder's unreadable pass). `DisksConfig` gains `Retention` (the policy; with it `Start` runs the upkeep) and `Pruned`. `DiskStatus` gains `Paths`, `ScannedAt`, `SetAside` and `RecordingsBytes()`. `FreeUp` takes `[]FreeRoot{Dir, Home}` and `Freed` gains `EarlyFrom`; `Early` (`From`, `To`, `At`) replaces the time `DeletedEarly` gave. Media reads segment names with `recordings.SegmentStart` (to the microsecond) and `recordings.IsStreamPath`; its own patterns are gone. main.go gives the disks the policy and `storage.pruned` (with `disk_id` and `disk`), takes the clock watch for event history, the audit log and webhooks from the disks, sends the recorded-video server's skipped files to `Disks.NoteSkipped`, and no longer runs `Manager.RunRetention` or `RunStorageGuard`. So retention, the guard, the unreadable check and the scans now run whether or not MediaMTX does, and `retention_days` is given by `/system` and `/media` without MediaMTX too (`api.Server.RetentionDays`). Differences from the sections above, because there is no planner before step 6:
     - One goroutine per disk turn, started every minute by one ticker, in place of a maintainer goroutine per disk: a turn still running when the next is due (a hung disk) is skipped, logged once until it ends, and holds up no other disk. Retention and the scan count as run when they start, so one that hangs is not started again at each turn. Their 5 minutes are counted on the clock that never jumps.
     - The guard runs only on the disk the cameras record into (the folder in use, or disk 0), with `FreeUp` over that one folder: no other disk takes recordings until step 6, so none needs room kept, and running the guard on an old disk with `-min-free-gb` meant for the disk in use could delete all of its video for nothing. Step 6 runs it per space over the homes' folders, as section 3.7 says.
     - The unreadable check and retention run on every disk that can be written to; the scan on every disk that can be read. The clock watch is one for every disk.
     - A disk's first scan (since the start, or since it moved to another folder) runs before its unreadable check and retention, right after the guard: the first unreadable pass opens every segment and can take minutes on a large disk, and until the disk in use is scanned nothing knows what it holds. Later scans come after retention, so they count what it kept. While the disk in use has never been scanned, `/health/overview` gives `storage.error` "the recordings on the disk are not counted yet" and leaves `storage.retention` as it was (raised stays raised, pending stays pending), so a problem raised before an upgrade or restart is neither resolved nor raised again. Such a raised problem is listed with its title from before the restart and a detail saying it is checked again in a few minutes. The same holds while the disk in use can't be counted for another reason (not known, not connected, not answering, or its space not read): a disk that drops out for less than the minute before `storage.offline` is raised, or is missing at a restart, leaves `storage.retention` as it was (`TestHealthRetentionStaysThroughADiskDropOut`, api; found in the pre-release checks).
     - A scan is saved only while its disk is still at the folder scanned, both in memory and in the store (`SetDiskPaths` checks the folder in its transaction), so a swap or move while it runs can't put another folder's figures under the disk.
     - A recording the recorded-video server could not open (`NoteSkipped`) is kept only on a disk whose unreadable check runs (one that can be written to, or not probed yet): on a disk that is not connected, read-only or waiting for access, nothing would try it again. When a disk moves to another folder or leaves the list, what was kept in a folder no disk is at now is dropped.
     - Until the planner, every stream records into the folder in use, so that disk counts as every stream's home: in `FreeUp` (the newest segment of a stream is kept only there) and in `Lookup`, where it is always searched while readable (the homes rows set at the upgrade may name an old disk, and a new camera has none). The disk in use that can't be read, listed or not (disk 0's scan is kept in memory), is always reported unavailable, from the oldest recording of the stream its last scan found (no end: it is still recording); when that scan found none of the stream's, from the scan less one segment's 10 minutes, and never scanned, with no span. It is left out when that start is after the time asked, so old recordings on another disk that can be read still export. Another disk that can't be read and has never been scanned is still left out, as in step 4: it may be an old folder retired for good. Once scanned, it is reported when its rows overlap the time asked, or when its scan is older than the stream's last move.
     - An empty disk has no `recording_disk_paths` rows, so the time of its scan in this run is kept in memory (`scanMem`) across reloads of the disk list.
     - `storage.short` keeps "Add disk space or keep recordings for less time." until users can add a disk (step 9). It is raised, with the space and retention figures, only while cameras record (MediaMTX runs), as before. `storage.clock`, `storage.unchecked` and `storage.set_aside` come from the disks, with or without MediaMTX; `set_aside` names every disk's folder that holds some.
     - `/system` and `/health/overview` read only the disks' snapshots when there are disks: `disk` and `min_free` are the disk in use's, the recordings are added up over every readable disk. `usageCache` and the inline `DiskSpace` calls stay only for a server with no disk list (api tests that give a Manager alone); main.go always gives one. The `Manager`'s one-folder guard, retention and unreadable check stay for the same tests.
   - Tests: `TestFreeUpOverTwoFolders` (storage_test.go: one order over both folders, the newest kept only at home, a segment just changed kept elsewhere), `TestDiskUpkeepRetentionAndScansOnEveryDisk` (retention on both disks and none on one not connected; the scan's figures, saved rows and an empty disk's scan time across a reload; usage adds up), `TestDiskUpkeepGuardOnlyOnTheDiskInUse` (two disks with fake space: only the disk in use is pruned, `DiskPruned` and `DeletedEarly`), `TestDiskUpkeepUnplayablePerDisk` (each disk's own `unplayable` folder, none on a disk not connected), `TestDisksNoteSkippedRecordings` (none kept on a disk not connected or read-only; dropped when the disk moves), `TestDiskUpkeepScansFirst` (the first scan while the first unreadable check is held up; the next after retention), `TestDiskScanOfAFolderTheDiskLeft` (moved in the store only, then in memory too), `TestDiskUpkeepOfADiskThatHangs` (skipped and logged once while the other disk carries on; `DiskStatuses` answers), `TestDiskUpkeepPausesRetentionWhileTheClockJumped`, `TestDisksLookupDiskInUseGoneAfterAScan` (a stream the scan found none of, from the scan; old recordings on another disk not held up; disk 0 the same) (media, diskwork_test.go); `SetDiskPaths` refusing another folder and a disk not listed in `TestStreamHomesAndScans` (store); `TestSystemInfoFromTheDisks` (every old field from the snapshots, the disks' folders not there; `retention_days` without MediaMTX on `/system` and `/media`), `TestHealthStorageFromTheDisks` (figures, `storage.short` before a time, with a hole and with a disk not connected, a scan older than the deletion; clock, unchecked and set aside without MediaMTX) and `TestAcceptClockOnTheDisks` and `TestHealthUpgradeKeepsRetentionUntilTheDiskIsCounted` (api: a raised `storage.retention` through a slow first turn, with no event, then decided once counted).
6. **Planner.** `media.Plan`, rates, homes, per-path `recordPath`, coordinator, freshness, log watch, watchdog, shared-space groups, daily balance. Tested with two disks in tests; still no way for a user to add one.
   - As built: server/internal/media/plan.go (`Plan`, `PlanInput`, `PlanDisk`, `PlanStream`, `PlanResult`, `Move` and the move reasons, `BalanceDue`, `StreamRate`, `RecordShare`), coord.go (the coordinator on `Disks`: `UseMedia`, `Replan`, `SetSourceReady`, `RecorderError`, `PlanStatus`, the plan pass, the freshness check and the watchdog), logwatch.go (`RecorderError`, the line parser), space.go (run-time space groups) and cmd/amaxvms/busy.go (`busyCameras`, Busy(cam) from the event bus). `DisksConfig` gains `Cameras` and `Busy`; `DiskStatus` gains `Takes`, `Load`, `Streams`, `Cameras`, `Away`, `Stopped`, `BarredUntil` and `Group`. `RenderConfig` takes the homes (nil: every stream into the folder in use, as before). `Manager` gains `SetHomes`, `OnSync` and `OnRecorderError`. `store.SaveStreamHomes` saves a pass's moves and drops the paths no camera records any more in one transaction. main.go starts the busy tracker, gives the disks the cameras, hands the Manager to `UseMedia` before MediaMTX starts (so its first configuration already has each stream's disk), calls `Replan` after each `Sync` and feeds the log watch and the Monitor's ready paths to the disks.
     - The planner runs only while the folder in use is a listed disk. While it is disk 0 (a `recordings-folder` file or data folder that is no disk), every stream records into it as before: the Manager is given no homes and `OnRecordingsDown` still stops recording when it fails.
     - Until step 7 no disk can be added, so a listed disk other than the folder in use with origin `first`, `flag` or `setup` is a folder recorded into before `-recordings` changed, perhaps on the system disk and retired for good. It is `Retired` in the plan: it takes no streams and none goes back to it; a stream homed on it moves at once (urgent, reason `retired`, which sets the preference to the new disk, and a preference for a retired disk is dropped on any move), and stays on it only while no other disk can take it; it is left out of the run-time space groups, and the guard runs on it only while it holds a stream's home. So on a real install exactly one disk, the folder in use, takes recordings until step 7, and every stream records into it, as in v0.20.0: the upgrade homed every stream on Disk 1 (`EnsureFirstDisk`), and when `-recordings` later names another folder, the streams leave Disk 1 for it at the next pass (`TestPlannerRecordingsFolderChangedAfterTheUpgrade`, `TestPlanRetiredDisk`). `first`, `flag` and `setup` disks need no shared-space check (they were never added beside another), so they count as checked. From step 7, `Retired` is a known disk that is not the folder in use and has never had its space checked (`space_checked` null): a disk added by the app is never retired, and an admin lets a retired one take recordings with PATCH `mode` `record` (section 15, step 7).
     - When no disk takes recordings (the only disk is unstable, or barred for write errors), the plan uses, as a last resort, a disk in mode `record` that can be written to: the stream's preferred one, else the lowest id. Losing recording is worse than a disk that may drop out again (P6). Without this a single-disk install whose disk dropped out three times in an hour would stop recording for an hour.
     - A stream with no home at all (its disk went offline and nothing could take it) that is placed again moves with reason `new`, keeping its preference.
     - The guard runs per space over the folders of its members, with the newest segment of a path kept only on that path's home, on every space that takes recordings or holds a stream's home (so an old disk with no home on it is never pruned with a reserve meant for another). Without the planner it runs as in step 5.
     - `Lookup` searches the path's home disk, as it did the folder in use in step 5, and still the folder in use.
     - The daily balance compares A with B, not with f*: it acts when f(A) > 1.2 × f(B) and stops at f(A) ≤ 1.05 × f(B) (or when B would pass f*, or at the move cap). The design's 1.2 f* and 1.1 f* left a small disk far below f* beside a large one at 1.1 f* (an 8 TB and a 4 TB disk settled at 1.07 f* and 0.87 f*), so their kept shares of retention differed by a fifth, against the simulation's 10% (section 3.6 is updated). `recording_balance_at` is saved whenever the balance's window was open, with or without moves.
     - Rate(s): when `first_homed` is after the oldest segment of the path (it recorded before it had a home, as every stream did at the upgrade), the day's bytes are scaled to the part of the day since then: `day_bytes × H ÷ min(now − oldest, 24 h)`, whatever the age of the oldest segment.
     - Busy(cam) is worked out in cmd/amaxvms from the event bus: an alarm started in the last 24 hours and not yet acknowledged, resolved or ended, or any other event of the camera in the last 2 minutes, except its own `camera.*`, `recording.*`, `media.*`, `health.*` and `storage.*` events. An alarm can close without such an event (`PruneAlarms` deletes unacknowledged alarms silently, and a slow subscriber misses events), so open alarms count for a day at most, and an `events.resync` forgets them all.
     - After the pre-release checks: a disk only slow to answer one probe (`error/not_answering`, an fsync over 5 seconds on a busy disk or a NAS) keeps its streams when no other disk can take them (`PlanDisk.Slow`), as a draining or barred disk does: MediaMTX may still be writing to it, and telling it not to record would only lose video until three good probes (`TestPlannerKeepsStreamsOnASlowDisk`). With another disk that takes recordings they still move. A recorder error refused for want of space or quota ("no space left on device", "disk quota exceeded", Windows's "not enough space on the disk") makes the disk `full` for a minute, as the probe's ENOSPC does, and neither marks the stream nor bars the disk (`TestPlannerRecorderErrorsForWantOfSpace`). The log lines for a marked stream and a barred disk say "no other disk can take it, so it keeps recording there" and "no other disk can take its recordings, so they stay on it" when no other disk takes recordings (`TestPlannerRecorderErrorsOnTheOnlyDisk`).
     - The log watch (section 4.3) counts only errors of a call on the recording's file or folder, which Go writes as `<op> <path>: <error>` (`open`, `mkdir`, `write`, `seek`, `close` and the like; `media.WriteFailure`). MediaMTX v1.22.1 logs every error of a recording at level ERR, including the camera's and the codec's ("unable to extract DTS: …", "MPEG-4 Video streams with B-frames are not supported (yet)", "invalid AC-3 frame: …", "reached maximum part size"), and restarts the recorder every 2 seconds after each: those are ignored, with no probe. A stream marked `write_error` that no other disk can take stays, and is no longer marked once the freshness check sees its newest file written after the mark. Marks and error counts of a path no camera records any more are dropped.
     - The watchdog restarts MediaMTX once for every stream stuck at one look; streams stuck again within 10 minutes are reported as `recording.stopped` (`PlanStatus.NotRecording`, with `Stuck`). A stream the freshness check finds stale stays reported until it writes again. Like the freshness check, the watchdog reads each disk's folders in a goroutine of its own; while one has not returned, that disk's streams wait for a later look, so a disk that hangs holds up neither the plan passes nor other disks (`TestWatchdogDiskThatHangs`).
     - `RenderConfig` with homes still asks `Recorded(c, role)`: the homes are the last pass's, so a stream the camera no longer records keeps its home until the next pass, but records nothing meanwhile.
     - Health (api/disks.go, with the planner only, through the optional `PlanStatus` of the disks): a disk's problem is critical when cameras that prefer it record nowhere ("No other disk can take its cameras, so 2 cameras are not recording."), and a warning saying "Its 2 cameras now record on other disks." when they moved. Another disk not connected raises a problem once a camera prefers it. `storage.write_errors:<id>`, `storage.no_disk`, `storage.drain_stuck:<id>` and `storage.shared_space:<id>` are raised as section 11.1 says, with copy adapted until users can add a disk (step 9): `no_disk` says "Connect the disk again or free space on it: recording starts again by itself." while the disks the stopped cameras prefer are not connected, and otherwise (read-only, waiting for access, failing) "No recording disk can be written to, so 2 cameras are not recording. Fix the disk problem shown with this one: recording starts again by itself.", and `drain_stuck` "Free space on another disk." A disk barred for write errors, or slow to answer, whose cameras no other disk can take says "No other disk can take its cameras, so they keep recording on it." in place of "Its cameras moved to other disks." (and `write_errors` then leaves out when it takes new recordings again) (`TestHealthWithThePlannerOnOneDisk`). `storage.full:<id>` is raised for each disk cameras record onto. `recording.stopped:<cam>` is raised from the freshness check and the watchdog with the section 4.4 copy. The storage figures and `storage.retention` stay those of the disk in use until step 7 gives the pool.
     - Moves are logged (one line each, as section 3.4 says); the `storage.disks` event comes with step 7, which adds it (`moved`, once per pass that moved streams).
     - The add-time shared-space test and `VolumeID` (section 4.5) come with step 7, where disks are added. Run-time grouping is built.
   - Tests: plan_test.go (`TestPlanNewStreamsSpreadByScore`, `TestPlanFullDiskMovesOnlyToDisksThatCanReceive`, `TestPlanFullAndPoolFullAtTheThresholds` with P2's example, `TestPlanUrgentMoves` for each reason and PoolFull placement, `TestPlanNoCandidate` (`drain_stuck`, no home, back, the unstable last resort), `TestPlanPairBusyAndCap`, `TestPlanMoveBack`, `TestStreamRate`, `TestPlanBalance`, `TestPlanBalanceDue`, `TestPlanSameInputSamePlan`); plan_sim_test.go (`TestPlanSimulation`: 8 TB and 4 TB, 100 streams, 90 days at 1-minute steps; no stream moves more than 4 times in 30 days after day 30; the disks' demand for their size within 10% after day 60; kept shares within 10% after day 80, once the recordings the outage on day 40 moved have aged out (60 days' retention times the 0.6 kept); no disk deletes early for more than 5 minutes while another can receive six hours); coord_test.go (`TestPlannerTwoDisks`, `TestPlannerOneDisk`, `TestPlannerOffWithoutADiskInUse`, `TestPlannerRecorderErrors`); logwatch_test.go, fresh_test.go, watchdog_test.go and space_test.go as section 16.2 lists (the volume ids and the write-and-delete test come with step 7); `TestRenderConfigHomes` (media_test.go); `TestDiskUpkeepGuardPerDiskWithHomes` (diskwork_test.go); `TestSaveStreamHomes` (store); `TestBusyCameras` and `TestBusyCamerasFollowTheBus` (cmd/amaxvms); `TestHealthProblemsWithThePlanner` (api). After review: `TestPlanRetiredDisk`, the upgrade case of `TestStreamRate` (plan_test.go); `TestPlannerRecordingsFolderChangedAfterTheUpgrade`, `TestPlannerRecorderErrorsOfTheCamera`, `TestPlannerWriteErrorClearsWhenItWritesAgain` (coord_test.go); `TestWriteFailure` (logwatch_test.go); `TestWatchdogDiskThatHangs` (watchdog_test.go); a stream no longer recorded in `TestRenderConfigHomes`; `TestBusyCamerasForgetAlarmsNotClosed` (cmd/amaxvms).
7. **API.** Disks endpoints, `CheckRecordingFolder` modes, the shared-space test, grant advice, events, audit, step-up, `Amax-Unavailable` from `Lookup`, export 409 and `partial`, `/system` and `/health` additions.
   - As built: server/internal/api/recording_disks.go (the six endpoints of section 10.1, `DiskJSON`, `PoolJSON`, `poolOf`, `diskError`, `StorageDisks` and `DiskChangeData`; api/disks.go already held `DiskControl` and the health checks), server/internal/media/diskadmin.go (`AddDisk`, `UpdateDisk`, `RemoveDisk`, `DiskVolumes`, `DiskStatus`, `GrantForDisk`, `RecordsOn`, `DiskChange` and the rate-limited `tell`), folders.go with folders_unix.go, folders_windows.go and folders_other.go (`CheckRecordingFolder`, `FolderEnv`, `FolderError` and its codes and `why` values), volid.go with volid_linux.go, volid_darwin.go, volid_windows.go and volid_other.go (`VolumeOf`, `VolumeInfo`, `SharesWith`; section 4.5 named them disks_*.go, which hold the probe), spacetest.go (the add-time test), grant.go with account_unix.go and account_windows.go (`GrantFor`, section 14.2, and `CurrentAccount`), store `AddAppDisk` (adds, audits `recording_disk.add` and `.adopt` in one transaction), `IncidentsOfBookmarks` and the `await_access` column. main.go gives the disks `Fixed` (the service's `-recordings`) and `Changed`, which publishes `storage.disks` on the bus.
     - **Adding** takes one admin lock, so two adds can't race. Each look at the folder (the marker, `CheckRecordingFolder`'s links, mount point and contents, the volume id, making the folder) runs in a goroutine bounded by the probe's 5 seconds; one that does not answer gives 422 `not_connected`, and the admin lock is let go. The order: the path's own text (400 `bad_path`); on Windows a mapped drive letter, which the service can't see, is 422 `not_connected` with `why` `mapped_drive` (the 10.4 hint as a code); a marker naming a listed disk at another folder relocates it (below); then `CheckRecordingFolder` in its mode; a missing parent is 422; a volume id shared with a listed disk is 409 `same_disk` with `disk_id`; the folder is made (EACCES: the disk is saved waiting for access, `await_access`, and the answer is 202 with `grant`); the add-time test of section 4.5 runs against each listed disk with no shared id whose free space is within 1 GiB, with that disk's guard and retention paused (`pauseUpkeep`); the test of one disk may take 90 seconds (`spaceTestBudget`: the 512 MiB write on a slow USB disk or NAS, and the two waits for the free space), after which it is 422 `not_connected` and the listed disk's upkeep runs again at once, even while the write is still stuck in the disk; a foreign marker needs `adopt`; the row is saved with `space_checked` set, `fs_type` and `network` from the volume, and the marker written (a marker that can't be written also sets `await_access`). A disk waiting for access starts by itself: while its parent folder is there, the probe tries to make the folder on each round (EACCES keeps it waiting), marks it, and clears `await_access`, so access given to the folder or to its parent is enough. `storage.disks` `added` is sent after the first probe, so it carries the disk's state.
     - **Relocation** (POST of a folder whose marker names a listed disk at another folder) is refused for a disk still connected at its own folder (409 `already_added`) and for the fixed disk in use (409 `fixed`). The folder is checked in Known mode, `RelocateRecordingDisk` moves it, and when it is the folder in use the `recordings-folder` file is rewritten. `relocated` is sent before the probe, so the rate limit can't hold it back behind the `online` that follows.
     - **`VolumeID`**: Linux compares `st_dev` and the mount source (a ZFS pool by its name, mergerfs by its branches) from /proc/self/mounts; macOS the APFS container; Windows the volume GUID, or `unc:<server>:<serial>` for a share. An id that can't be read is empty and matches nothing; the space test then decides.
     - **`CheckRecordingFolder`** is used by Add and relocation. recfolder_unix.go (first-run setup's install check) and the tools move to it with step 8, which adds `add-disk` and the Admin Tool's table. (Done in step 8.)
     - **Grant advice** (`grant`) is worked out from the stored `fs_type` and `network`, never by reading the disk, so a list with a hung disk is never held up. It is given only for a disk in state `no_access`. Until step 8 adds `amaxvms add-disk`, the `command` kind makes the folder and gives it to the server's account with the system's own commands: `sudo mkdir -p '<folder>' && sudo chown -R '<account>' '<folder>'` on Linux and macOS, and `mkdir "<folder>" 2>nul & icacls "<folder>" /grant "<account>:(OI)(CI)M"` in an administrator Command Prompt on Windows (the built-in service accounts by their SIDs); the probe then marks the folder. Step 8 changes it to the `add-disk` line of section 14.2. (Done in step 8.)
     - **PATCH**: `mode` is `record` or `drain` (400 otherwise). Draining the only disk that takes recordings while cameras record is 409 `last_disk`. Setting `record` on a retired disk (below) checks it as a disk added now: its volume id against the others (409 `same_disk`; 422 `not_connected` when its volume can't be read), then the write-and-delete test against the disks whose free space is within 1 GiB of its own (409 `same_disk`; 422 `not_connected` when the server can't write there or it does not answer). Only then is `space_checked` set, which ends its being retired. `reserve_gb` `null` is the server's reserve. Step-up when the reserve kept rises (the server's counts when the disk has none of its own) and for `use_found`. `recording_disk.update` is audited by the API with what changed ("renamed from …, takes no new recordings, keeps 50.0 GB free"); `use_found` keeps its own `recording_disk.use_found`.
     - **DELETE**: refused for the fixed disk in use (409 `fixed`) and for the only disk that takes recordings while cameras record (409 `last_disk`). The folder in use can be removed when another disk takes recordings: the server hands over to that disk and rewrites `recordings-folder` (removed when the new folder is `<data>/recordings`), so a restart and a downgrade record there too. The file is written before the row is deleted, so a crash between the two never leaves it naming a folder that is no longer listed (which would record there with the planner off); when it can't be written, the removal fails (500) and the disk stays listed and in use; with no other disk it is 409 `last_disk`. Before the row goes, the disk is marked as leaving and one plan pass runs at once, so its streams move with reason `removed` before their home disappears. Step-up when it holds recordings, or has not been scanned yet (it may hold some). Pre-release review: the disk is counted again first (`Disks.CountDisk`, at most 30 seconds; a readable disk only), as the last scan may be 5 minutes old, and step-up is also asked when a camera records onto it now (it holds video by the time its streams have moved) or the count fails. `RemoveDisk` counts it once more after the plan pass, so the answer and the audit entry say what was really left. It also refuses (409 `last_disk`) a draining or retired disk that cameras still record onto because no other disk can take them, before and after the plan pass. The answer is 200 with `id`, `label`, `path`, `recordings_bytes`, `oldest` and `newest` of what was left there (section 10.1 gave no body). `removed` is sent at once, as no probe follows.
     - **`GET /recording-disks/{id}`** lists the bookmarks of each camera with video on the disk, asked for that camera's time there only (from its oldest recording less a day, for a bookmark that starts before the video, to its newest plus 10 minutes) and page by page, so a disk of old video shows all its own bookmarks however many newer ones the site has.
     - **The disk object** adds `in_use` (the folder named by `-recordings` or `recordings-folder`), `retired`, `offline_since`, `away` and `stopped` to section 10.2. A retired disk shows `mode` `drain`. `first` is true for origin `first` or `setup`. `empty_by` is newest + 10 minutes + the longest retention of the cameras with video on it, for a disk that takes no new recordings.
     - **Retired disks.** With disks that can be added, a listed disk is retired when it is not the folder in use, has origin `first`, `flag` or `setup`, and has never had its space checked (`space_checked` is null): the folder recorded into before `-recordings` changed. A disk added by the app has `space_checked` once its test ran; one added while the server could not write there keeps it null, takes no recordings, and is checked by the server once it may write there, as a tool-added disk is (`checkToolSpace`, pre-release review); a `first`, `flag` or `setup` disk keeps it null, so it is retired as soon as it is no longer the folder in use, until an admin resumes it. An admin lets a retired disk take recordings with PATCH `mode` `record` (after the volume check above), or removes it.
     - **The pool** (section 10.3) adds up the disks that take recordings and can be read, one of each space group. When none can (the only disk is read-only, say), it falls back to the readable disk in use, as with one folder before. `per_day` is the sum of each camera's estimate from what is kept (bytes over the time they span, as `/system` gives per camera), not Σ Rate × 86 400: Rate is the planner's internal figure, and the two should agree, so `/system` and the pool show one number. `days_held_estimate` is the members' recordings plus their free space above the reserve, over `per_day`. `not_recording` counts the cameras with a stream in `NoHome` or `NotRecording`.
     - **`/system` and `/health/overview`** take `disk`, `min_free`, `total`, `free` and the retention figures from the pool when it has members; with none they keep step 5's figures and leave `storage.retention` as it was. `storage.retention` says "The disks can't keep…" with two or more members, else "The disk…" as before. `offline_since`, with the planner, is the earliest bad disk that holds video or had streams. `/health` disks give `path` to admins only.
     - **Health of a listed disk that is not connected**: from this step every listed disk not connected raises `storage.offline:<id>`, as an admin can now remove one that is gone for good. One no camera records onto is a warning that ends "If it is gone for good, remove it in Server settings › Recording disks; its files are left as they are." A retired disk that is read-only still raises nothing (it plays and takes nothing).
     - **Lookup of an unreadable disk with no scan row**: it is reported only when it is the stream's preferred disk and the stream left it (it recorded there and moved when the disk failed before its first scan), with `To` the time of the move. Otherwise it is left out: a disk that has never been readable since the scans began may be gone for good, and every export would be refused for it until an admin removed it (section 10.7).
     - **Export with `partial=1`** joins across the time unavailable disks may hold (section 10.8): `ClipOptions.Holes` lists each unavailable disk's span, clipped to the asked range (all of it when not known; `To` + 10 minutes for its newest segment), and two segments are joined when the time between them outside the holes is at most `MaxJoinGap`. The time stays among the gaps, so `Amax-Gaps` and the audit are unchanged.
     - **`storage.disks`** (section 10.9): `change` comes from the probe's state changes (`offline` for offline or error, `access` for no_access, `full`, `online` from a bad or full state to a good one, `unstable` when it starts; nothing on the first probe), from swap (`swapped`, one for each disk), adoption at start (`adopted`), relocation, add, update, remove, and each plan pass that moved streams (`moved`, with `moves`, the number of moves of streams that had a disk, and `disk_id` 0). A disk's events are sent at most once every 10 seconds; one held back is sent with its newest state at the next probe round. An `updated` that comes while a change of state is held back keeps that change's kind (pre-release review: the space check of a disk that has just come online could hide its `online`), and a probe round starts the space checks of section 14 only after it has sent its own changes. `moved` is never held.
   - Tests: diskadmin_test.go (`TestStateChange`, `TestDiskChangesTold`, `TestAddDisk` with every refusal, adoption and `not_empty`, `TestAddDiskRelocates` with `fixed`, `TestAddDiskWaitsForAccess`, `TestUpdateDisk`, `TestRemoveDisk`, `TestRemoveDiskInUse`, `TestLookupNeverScannedPreferredDisk`, `TestDiskVolumes`), folders_test.go (`TestCheckRecordingFolder`, both modes), grant_test.go (`TestGrantFor`), space_test.go (`TestSharesSpace`), volid_linux_test.go (`TestVolumeIDsLinux`), recordings clip_test.go (`TestWriteClipJoinsAcrossHoles`, `TestUncovered`), store disks_test.go (`TestAddAppDisk`, `TestIncidentsOfBookmarks`), and api recording_disks_test.go (`TestRecordingDisksList` with the pool over a space group, `TestRecordingDiskBookmarks`, `TestRecordingDiskVolumes`, `TestAddRecordingDisk` with 201, 202, 200 and each refusal, `TestPatchRecordingDisk`, `TestDeleteRecordingDisk`, `TestRecordingDisksNotChangeable`, `TestDiskChangeData`, `TestSystemWithRecordingDisks`, `TestHealthStorageDisks`, `TestRecordingDisksDoNotWaitForDisks`, `TestExportJoinsAcrossUnavailableDisks`); `TestHealthProblemsPerDisk` now expects the warning for another disk not connected. After review: `TestAddDiskWaitsForAccess` with access given to the parent folder (the probe makes the folder), `TestAddDiskThatHangs` (the folder rules and the shared-space test hang), `TestUpdateDisk` with an unreadable retired disk and the write-and-delete test, `TestRemoveDiskInUse` with a recordings-folder file that can't be written, `TestDiskVolumes` with the udisks2 and macOS hints, `TestGrantFor` with the interim commands, and `TestRecordingDiskBookmarks` with more than a page of bookmarks.
8. **Tools.** `add-disk`, `disks`, Admin Tool table and handlers.
   - As built: server/cmd/amaxvms/adddisk.go (`diskTool` with `add` and `list`, the `add-disk` and `disks` commands, `printDisks`), adddisk_unix.go and adddisk_other.go (`accountOwns`), admin.go and admin.html (the Recording disks table, `GET /api/disks`, `POST /api/disks`, `POST /api/disks/{id}/grant`, and Save dropping `-recordings`; section 14.4), and `GiveFolder` and `Account` on each system service (Linux `giveTree` and the `amaxvms` account's ids; macOS `Own` and the plist's `UserName`; Windows `giveFolders`, with the account from its service configuration, `ServiceStartName`). media gains `checkToolSpace` (diskadmin.go, run from the probe round, `toolSpaceAgain`), `FolderEnv.SystemFolders`, the exported `MappedDrive`, and the `add-disk` grant advice (grant.go, section 14.2). recfolder_unix.go uses `CheckRecordingFolder` (section 6.2). Departures from sections 14.1 and 14.4, all in their "As built" notes:
     - **The tools do not run the write-and-delete test.** It needs the other disks' upkeep held, which only the running server can do. A tool-added disk waits with `space_checked` null and takes no recordings until the server has checked its volume ids and space itself; one found sharing space is grouped with the other disk (planned and cleaned as one, `storage.shared_space`) rather than refused, as the administrator asked for it at the server computer. The tools refuse a shared volume id themselves (`same_disk`).
     - **The tools do not relocate.** A folder whose marker names another listed disk is refused (`already_added`), pointing to the app's Add, which relocates.
     - **A network or owner-less folder** already owned by the service's account (mounted with `uid=`) is added without giving.
     - **`amaxvms disks` and `GET /api/disks`** show what the tool finds at each folder now and the database's `await_access` and `offline_since`, not the running server's probe states.
     - **Save in the Admin Tool** drops `-recordings` only once its folder is a listed disk; the Recordings folder field is gone.
   - Tests: adddisk_test.go (`TestAddDisk`: origin `tool`, waiting for access, `space_checked` null, marker, given, the database and marker owned, the audit entry, adding again only gives, `foreign` then `-adopt`; `TestAddDiskRefusals`: `bad_path` for a relative path, a control character and a file, `not_empty`, `same_disk`, `already_added` for a listed disk's marker elsewhere, `nested`, `not_connected`, a listed disk's own folder given again, no database; `TestAddDiskGrantNeeded`: NFS and exFAT give the advice and change nothing, an exFAT mount owned by the account is added without giving; `TestListDisks`: ok, waiting with the advice, not connected, another disk connected, no marker, recordings and their dates, in use, fixed, the table and JSON), adddisk_unix_test.go (`TestAddDiskOwnsDatabase`, as root: the database files and marker are the service account's afterwards, and the list gives nothing away), admin_test.go (`TestAdminRecordingDisks`: the list, add, Give access, 404s, each refusal with its status and code, the grant advice, adopt, Save dropping or keeping `-recordings` and the `recordings-folder` file, no database; `TestAdminTool` without the recordings folder setting), diskadmin_test.go (`TestToolDiskSpaceChecked`: an unreadable tool disk is tried again only after 10 minutes, then checked and takes recordings; one on the same disk as another is grouped with it and warned about), grant_test.go (`TestGrantFor` with the `add-disk` lines).
9. **App.** Section 12.
   - As built: client/lib/api/disks.dart (the disk, pool, volume, refusal, `Amax-Unavailable` and clip-coverage types, and `RecordingDiskSource`), client/lib/api/client.dart (the six calls, `recordingList`, and `exportClip`'s `partial` and `onCoverage`), client/lib/screens/recording_disks.dart (the tab, `PoolCard`, `DiskCard`, `GrantView`, `AddDiskDialog`, `RemoveDiskDialog`, the rename and free-space dialogs, `diskStateText`, `diskRefusalText`, `diskProblemLines` and `RecordingDisksProbe`), and changes to settings.dart, health.dart (screen and API), shell.dart, first_run.dart, day_timeline.dart, playback.dart, models.dart and board.dart (`storageVersion`, bumped on `storage.disks`, `storage.pruned` and a resync). Where it differs from section 12:
     - **`RecordingDiskSource`, not `AdminSource`.** The six calls are a separate interface that `ApiClient` implements, as other optional features are, so the many test fakes of `AdminSource` need no change. Settings and the shell check `source is RecordingDiskSource`.
     - **`DiskVolume`** wraps `Volume` with `diskId`, `fsType`, `network` and `mountWarning`, rather than adding them to `Volume`, which first-run setup also reads.
     - **Hiding the tab for an older server.** `RecordingDisksProbe` asks `recordingDisks()` once per server when Server settings opens, and remembers the answer (an `Expando` keyed by the source). Until it is known the tab shows; a 404 that is not JSON (or a 405) hides it and the Site tile, and the tab itself says "This server keeps recordings in one folder. Update the server to add disks." if opened before the answer. The tab controller is rebuilt when the tab comes or goes. The shell's health action and palette command are offered unless the server is known to be older.
     - **`recordingList`** sits beside `recordings`, which now returns its spans, so callers that need only the spans are unchanged. The fleet workspace's strip still calls `recordings` and is not shaded.
     - **Adding asks for the password once.** "Add anyway" after a `foreign` refusal sends again the password and code just given, kept only while the dialog is open.
     - **Playback is not hidden without live video.** Nothing in the app hid playback when MediaMTX was missing, and `/media` gives the streams either way since step 3c, so `MediaInfo.recordingsAvailable` and `liveAvailable` are read (falling back to `available` for older servers) but nothing is gated on them.
     - **First-run setup** always shows "You can add more disks later, in Server settings › Recording disks.": a server being set up is new enough.
     - **Server copy.** "Add disk space" became "add a disk" in `storage.no_disk` (both variants), `storage.drain_stuck`, `storage.short` and `storage.retention`, as the app now has Add disk. The no-disk-list paths in health.go keep "Add disk space"; they apply only where there is no disk list.
     - **System health** lists each disk on the Storage card ("Disk 1 — 52 GB free of 4.0 TB" and its state word) with **Open recording disks**, which every `storage` problem but the clock's also offers, for admins.
     - After review: a disk card's camera sentence reads `away` and `stopped` (section 12.4), so a disk not connected or with an error whose cameras record nowhere (an upgraded single-disk install whose only disk is unplugged) says they are not recording rather than that they moved; the "Recordings folder" card (id 0) has no menu and says how to make it a disk; the palette's **Open recording disks** also checks `recordingDisksKnown`; and "Clip saved" gives the gaps and the time covered on the server's clock, as the timeline does (`exportClipToFile` and `clipCoverageText` take the playback page's `ClockZone`; the fleet workspace's export, which has none, keeps this device's).
   - Tests: recording_disks_test.dart (every state and reason chip and line, the pool lines, refusal copy, the remove copy, the System tab's problem lines; the tab's cards, grant view, drain and resume, rename, a raised reserve asking for identity and a lowered one not, `use_found`, remove with bookmarks and incidents through `withIdentity`, `last_disk`, an older server's text, a `storage.disks` event reading again; add with a volume and its folder, another folder with a refusal, `foreign` then Add anyway with `adopt` and no second password, a 202 grant, a 200 relocation; `GrantView` for `command`, `mount` and `share`; Settings showing the tab and tile, hiding them for a 404, and the System tab's summary and **Open recording disks**; `parseUnavailable`, `unavailableSpans`, `unavailableTip`, `unavailableBanner` with the viewer wording, `ClipCoverage.fromTrailers`, `DiskUnavailable`, `clipCoverageText` (on the server's clock), `askExportTheRest`; the camera sentence from `away` and `stopped` as the server sends them; the "Recordings folder" card without a menu; the palette command hidden for an older server; SystemInfo, MediaInfo and HealthStorage parsing; `storageVersion`; the health page's **Open recording disks**), recording_disks_api_test.dart (each call against a fake HTTPS server: statuses, bodies, the password header, refusals by code, a 404 as an older server, `Amax-Unavailable` and `Amax-Skipped` on 200 and 404, and an export refused with 409 `disk_unavailable` then sent with `partial=1` and its trailers read), day_timeline_test.dart (hovering shaded time), first_run_test.dart (the new line).
10. **Finish.** README and client/README, fixtures recorded from a real two-disk server, the end-to-end tests, manual QA.
   - As built: README.md's Recording disks section gains how streams move and the gap a move leaves, preferred disks and late mounts, every disk full and the daily balance, a disk that drops out, reinstalling over the same folder, network folders per OS with the macOS automount and Spotlight commands (the Linux `nofail`, `chattr +i`, NFS and CIFS lines were already under Install), and what Amax VMS does not do; the health table gains `storage.drain_stuck`; the recorded-video paragraph gives the `Amax-Unavailable` format and says the app reads it (its "until the app reads that header" was out of date since step 9); upgrading says it keeps the recording disks. client/README.md already covered the tab, the System summary, the health action, the timeline shading and the export dialog from step 9; it is unchanged.
   - End-to-end tests (section 16.6): server/internal/api/disks_e2e_test.go. The api package can't reach the disks' clock, free space or write probe, so server/internal/media/disks_fortests.go exports test hooks, as `SweepForTests` and `NoteUncheckedForTests` do: `DiskHooks` (`Now`, `Space`, `WriteProbe`), `SetHooksForTests`, `ProbeForTests`, `PlanForTests`, `UpkeepForTests`, `SetSystemFoldersForTests` and `ReadOnlyErrorForTests` (`errReadOnlyDisk`: `EROFS`, or `ERROR_WRITE_PROTECT` on Windows). Where the test differs from 16.6:
     - The MediaMTX v1.22.1 fixture segment is 3 seconds long, so the recordings are seconds apart (A at 10:00:00 and 10:00:05, B at 10:00:10 and 10:00:15) and one export of 10:00:00 to 10:00:20 covers both disks with its gaps in `Amax-Gaps`.
     - Step 3: `cam1_hi` moves at a pass 2 minutes after `cam1_lo` (the pair rule), not at the next pass.
     - Step 5: the write probe answers `EROFS`; the streams go back to A with reason `error` and keep B as their preferred disk, and `storage.unreadable:2` is critical, "“Disk 2” has become read-only".
     - Step 6: `Amax-Unavailable`'s `to` is the time the streams last moved (10:03:20), not the end of B's last segment: B's last count was before that move, so it may hold video up to then (section 10.7's stale rule). The export with `partial=1` lists B's time among the gaps and audits "left out: Disk 2 (not connected)".
     - Step 7: B works again after 3 good probes; `cam1_lo` moves back 2 minutes later and `cam1_hi` 2 minutes after that.
     - Step 10: A added again gets a new id (3) with the same uid, and its span lists again.
   - Fixtures: client/test/fixtures/api/disk_*.json and disks_*.json, with `.h` files holding the headers and trailers, recorded from this repository's server with MediaMTX v1.22.1 and `camsim` (two cameras, two streams each) on Linux: Disk 1 on an 8 GB tmpfs in use since setup, "Yard disk" on a 40 GB loop-mounted ext4 image added from the API. api_contract_test.dart's group "Recording disks (0.22, two disks)" replays them: the list after the moves and with Yard disk not connected, one disk with its bookmark and incident, the volumes, each add refusal and the add, free space to keep, drain and resume, remove with and without the password, add again, `/system`'s `records_on`, `/media`'s `recordings_available` and `live_available`, System health with `storage.offline:2`, `/list` across a move and with `Amax-Unavailable` (with and without a known span, and with nothing readable), and the export's 409 then `partial=1`. The replay sends the recorded `amax-…` headers; the export with trailers is answered by a raw TLS server with a stand-in body (the recorded MP4 is not kept), the recorded `Amax-Clip-Start`, `Amax-Clip-End` and `Amax-Gaps`, and `Amax-Sha256` and `Amax-Bytes` worked out for the stand-in. The older fixtures still parse, unchanged.
   - Manual QA (section 16.8), on Linux only, with the server above: see the results under 16.8.

## 16. Test plan

### 16.1 server/internal/recordings (step 1)

Ported from MediaMTX v1.22.1, with expected answers equal byte for byte except the headers of section 8.4:
- on_list_test.go: unfiltered, filtered, filtered with a gap, different init, start after duration, start before the first segment, invalid path, cached duration, X-Forwarded-Proto ignored without trusted proxies (a golden case), request cancelled while reading (a fake `fsys` that hangs each kind of call stands in for MediaMTX's FIFO files, on every OS), parallel reads (at most `maxParallelSegmentReads` at once).
- on_get_test.go: plain, different init, start inside the last sample, invalid path, start between segments, cancelled (before the call, while a read hangs, and while an mp4 file is being sent).
- segment_fmp4_test.go, recordstore path and segment tests.

New:
- naming: `SegmentStart` equals `recordstore.Path.Decode` on names with `Z`, `+0130`, `-0500`, and microseconds 000000, 000001 and 999999; legacy names without a zone read as local; malformed names refused.
- two roots merged in time order; the same name in two roots counts once (the larger kept); two different segments in the same second both kept.
- a missing root folder and a missing path folder give 404, not 400.
- an unreadable root is skipped; a corrupt segment is skipped with `Amax-Skipped: 1`, not 500; all corrupt gives 404.
- `mtxi` version 1 is skipped with reason `version`.
- a hung root (fake `fsys` that blocks) is given up after `RootStall`, reported in `Amax-Unavailable`, and leaves at most `ReadsPerRoot` goroutines blocked, plus the closer when files were open; a second request does not wait longer.
- a busy root that answers every call within `RootStall` is not given up, however long the queue for its slots.
- a `trun` box whose sample count does not fit its size (for example flags with no field per sample and a count of 10 million) fails at once, with little memory.
- with `format=mp4`, a sample past the end of the file ends the clip cleanly and is reported; a read error while the file is sent is reported and returned; a bad sector in a later part's header ends the clip cleanly after the earlier parts.
- `ClipReport` follows the clip's timeline when file names and `mtxi` DTS drift apart: `Stop` and `Joined`.
- `/get` across two roots stops at a recorder restart (MediaMTX behaviour); `WriteClip` with `MaxJoinGap` 10 s crosses a 5-second gap with increasing DTS and reports it in `Joined`; a 30-second gap stops with `Stop = "gap"`; different tracks stop with `"tracks"`.
- a segment unreadable in the middle ends a clip cleanly with `Stop = "unreadable"`; the output parses as MP4.
- `WriteClip` with nothing in range writes 0 bytes and returns `ErrNotFound`.
- auth: no credentials gives 401 with `WWW-Authenticate` and no delay; wrong credentials give 401 after a delay (injected clock); Bearer `user:pass`, Bearer token and Basic parse as MediaMTX.
- CORS preflight, wrong method (404 text), unknown path (404).
- `Serve` with TLS answers HTTP/2; `ListenAndServe` retries while the port is taken. `Listening` (step 3a): zero before the first try; the port-in-use error, with the time of the first failure, while it waits; up while serving; no error once ctx has ended, whether it was serving or waiting; the error of an address that can never work.
- version test: every `MEDIAMTX_VERSION:` in ../../../.github/workflows equals `MediaMTXVersion` (skipped if the folder is missing).
- Gates: `gofmt -l internal/recordings` prints nothing; `go vet ./internal/recordings/...` with GOOS linux, windows and darwin; `go test ./internal/recordings/...`; `go build ./...`.

### 16.2 server/internal/media

- plan_test.go, table tests:
  - new streams spread by Score; preferred disk wins when it can receive;
  - a full disk's streams move only to disks that can receive six hours; the rest stay;
  - Full and PoolFull at the thresholds, including a disk with terabytes free and a high load (P2's example: two 8 TB disks at 2 TB a day are not pool full at 75%);
  - urgent moves for offline, error, no_access, write_error, drain and removed; PoolFull placement by (W + r·Days) ÷ Cap;
  - no candidate: stays on a writable draining disk (`drain_stuck`) or no home (`no_disk`);
  - pair rule, busy rule (with the 10-minute limit), 20-move cap and its exception below the reserve;
  - move back after 2 minutes of being writable; preference given up when the disk cannot receive; unstable disks get nothing back;
  - Rate: 2 hours a day of recording is not scaled up; recording off is 0; new streams from bitrate and schedule;
  - balance: acts only above 1.2 f(B), stops at 1.05 f(B) or when B reaches f*, respects the 24-hour cooldown and the 30-move cap;
  - the same snapshot always gives the same plan.
- plan_sim_test.go: two disks (8 TB and 4 TB) and 100 streams with mixed rates and retentions, 90 simulated days at 1-minute steps, disks filled and freed by a model of FreeUp and retention, Disk 2 added on day 20 and taken offline for 2 hours on day 40. Checks: no stream moves more than 4 times in any 30 days after day 30; after day 60 the disks' demand for their size (f) is within 10%, and once the recordings the outage moved have aged out (after day 80) every camera's kept share of retention is within 10% across disks; no early deletion on a disk while another can receive six hours, beyond the few minutes the pair rule takes.
- disks_test.go: probe state mapping for each error (fake file system and fake `statfs`); three good probes to recover; unstable after three drop-outs; legacy marker accepted and filled; adoption at first disk; swap; wrong disk; `use_found`; startup never creates a missing folder; `EnsureFirstDisk` from the flag, the file and the data folder.
- logwatch_test.go: real MediaMTX v1.22.1 recorder error lines, with and without colour codes.
- fresh_test.go: a stream whose newest file stops growing is stale after 60 seconds (120 on network disks); a stale stream triggers a probe.
- watchdog_test.go: a move from a hung disk restarts MediaMTX once in 10 minutes (fake runner).
- space_test.go: volume ids per OS (build tags); the write-and-delete test with a fake `statfs` for shared and separate spaces, with background writing; run-time grouping after three matching scans.
- folders_test.go: each rule in Known, Give and New modes, per OS; `<data>/recordings` under /var and /Library is Known.
- grant_test.go: the grant for each file system and account case.
- media_test.go: golden `RenderConfig` with per-path `recordPath`, `record: false` with no home, `playback: false`, UNC paths with forward slashes.
- storage_test.go, sweep_test.go, unreadable_test.go: two disks with fake space; FreeUp over two folders in global order; newest protected only on the home disk; retention on both and none on an offline one; per-disk `unplayable`; usage adds up.

### 16.3 server/internal/store

- CRUD, unique path and uid, `SET NULL` and `CASCADE`, ids never reused.
- `EnsureFirstDisk` homes every stream, adopts a marker uid, and renames `health_raised` keys keeping `since`.
- A backup has no disk rows and no disk settings. A restore keeps the server's own rows and settings.
- `exports` columns added to an old database.

### 16.4 server/internal/api

- disks_test.go: list and pool JSON (pool sums only taking disks); volumes; POST 201, 202 (parent chmod 0o500, skipped on Windows), 200 relocation, 409 each code, 422, 400 each reason; adopt needs step-up; PATCH drain, record, reserve raise with step-up, `use_found`; DELETE with and without video, `fixed`, files left; audit rows and `storage.disks` events.
- system_test.go and health_test.go: every old field kept as pool values; `disks`; snapshot only (a hung fake disk does not block the handler).
- media_test.go: `streams` and `playback_port` with no MediaMTX. Built in step 3c as `TestMediaWithoutMediaMTX`, with `TestMediaUnavailable` and `TestMediaFollowsCameras`.
- export_test.go: covered range, gaps, trailers, audit text, `exports` row; 409 `disk_unavailable` and `partial=1`. Built in step 3b as export_clip_test.go (section 15, step 3b); step 7 adds the cases where `Lookup` reports a disk.
- health upgrade test: a full-disk problem raised before upgrade stays raised as `storage.full:1` and no `health.resolved` is published.
- readme_test.go: the endpoint list.

### 16.5 cmd/amaxvms

- adddisk_test.go: refuses network and no-owner file systems with the grant text; database files owned by the service account afterwards (Unix, as root only). Built in step 8 as `TestAddDisk`, `TestAddDiskRefusals`, `TestAddDiskGrantNeeded` (with an NFS share that is the account's), `TestListDisks`, `TestAddDiskListedSystemFolder` (a listed disk whose folder is a system folder is refused by `add-disk` and Give access), `TestAddDiskListedMarker` (`wrong_disk`, and adoption audited), `TestAddDiskBeforeServer` (no disk listed yet, setup not done) and, in adddisk_unix_test.go, `TestAddDiskOwnsDatabase` and `TestAdminSaveRecordingsFolderLink` (a planted link is not followed on Save).
- service_linux_test.go: `-` prefix and `After=` line.
- admin_test.go: disks table and handlers. Built in step 8 as `TestAdminRecordingDisks`.
- A test that starts the server with no MediaMTX binary and plays and exports a fixture segment. Built in step 3c as `TestServeWithoutMediaMTX` (nomediamtx_test.go): it runs `serve` itself on free ports (the playback port through the test-only `playbackPort` variable), with an admin session and a camera made in the store beforehand.

### 16.6 End to end (server/internal/api/disks_e2e_test.go)

`TestTwoRecordingDisks`: a real store in t.TempDir, a real `media.Manager` and `Disks` (MediaMTX not started; the test reads mediamtx.yml), a real `recordings.Server` and the API on httptest TLS servers, folders A and B, faked free space, the clock driven by test hooks.
1. Legacy start: `recordings-folder` names A, the table is empty. Disk 1 = A, the marker gains ids, cam1_hi is on A in the configuration.
2. Copy the v1.22.1 fixture segment into A as 10:00 and 10:10.
3. POST B with step-up: 201. Fake A full and B roomy; run a pass. cam1_lo moves to B, then cam1_hi at the next pass. Write segments into B at 10:21 and 10:31.
4. As a viewer, `/list?path=cam1_hi` returns A's span then B's. `/get` inside each returns fragmented MP4. Export 10:05 to 10:35 returns one clip that joins the gap under 10 seconds, with trailers and an audit row.
5. Make B's probe fail with EROFS: `storage.unreadable:2` raised, streams back on A, `/list` still shows B's span (read-only is readable).
6. Remove B's marker: `storage.offline:2`; `/list` shows only A's span with `Amax-Unavailable: 2;from=…;to=…`; export of the range answers 409, and with `partial=1` exports A's part with `Amax-Gaps`.
7. Put the marker back: the problem resolves after 30 seconds; after 2 more minutes cam1_hi moves back to B (its preferred disk).
8. Retention of 1 day, sweep at now + 2 days: old segments go on both disks.
9. Restart with a new Manager on the same store: homes unchanged, no moves.
10. Drain A, DELETE A with step-up: A's files stay; `/list` no longer shows them. POST A again: recognised by uid; spans show again.

`TestReinstallSameFolder` (P1): a server records into folder R; a second server with a new data folder starts with `-recordings R`. Disk 1 comes up online with the old uid, the marker's `server:` line is the new id, the old id is in `recording_adopted_servers`, `/list` shows the old spans, and the audit has `recording_disk.adopt`.

### 16.7 App

- recording_disks_test.dart: every state and reason chip and line; pool summary; add flow (volume, another folder, warnings, 202 grant views of each kind with Copy, 409 `foreign` → Add anyway through `withIdentity`, relocation); drain and resume; remove dialog copy and `withIdentity`; reserve raise asks for identity; `use_found`; 404 from an older server hides the tab and the tile.
- recording_disks_api_test.dart: each call against a fake HTTPS server, refusals by `code`, `Amax-Unavailable` and `Amax-Skipped`, and the export 409 then `partial=1` with its trailers.
- timeline and playback tests: `Amax-Unavailable` shading and banner; viewer wording.
- export test: 409 dialog and `partial=1`; gaps message.
- settings_test.dart, health_test.dart, board_test.dart, first_run_test.dart, api_contract_test.dart with new fixtures and old fixtures still parsing.

### 16.8 Manual QA (each release, on Linux, Windows and macOS)

- Two disks, about 100 simulated cameras.
- Unplug a USB disk while recording, then plug it back.
- Remount a disk read-only (`mount -o remount,ro`).
- Hard-mounted NFS share whose server is stopped: recording moves, MediaMTX restarts once, live view of other cameras keeps working.
- Reboot with one disk mounting late (a `x-systemd.automount` or slow USB disk): second streams come back within about 3½ minutes of the disk appearing, main streams 2 minutes after them (longer for a camera with an alarm open).
- On Windows, a UNC share with the computer account; on macOS, an external disk with no user signed in.
- Fill a small disk to see the moves and pool-full deletion.
- Export across a move and across a missing disk.
- Reinstall over the same folder. Upgrade a v0.19.1 install while its disk is full. Downgrade.

Remounting read-only with `mount -o remount,ro` is refused while MediaMTX has a file open for writing ("mount point is busy"), so a disk that turns read-only under the server is tried with ext4's own path instead: mount it with `errors=remount-ro`, then `echo x > /sys/fs/ext4/<loop device>/trigger_fs_error`.

Results for v0.22 (build step 10), on Linux only, with this repository's server, MediaMTX v1.22.1 and `camsim` (2 cameras, two streams each, motion and person alarms throughout): Disk 1 on an 8 GB tmpfs, in use since setup; "Yard disk" on a 40 GB loop-mounted ext4 image, added through the API. Evidence is kept with the recorded fixtures' run, not in the repository.
- Fill a small disk: with Disk 1's free space to keep raised to 7.9 GiB it was full at once and its guard deleted its oldest recordings each minute (`storage.short` and `storage.retention` warnings). Both second streams moved to Yard disk 10 minutes later and both main streams 13 minutes after them: the cameras were busy the whole time (camsim's alarms stay open), so each stream waited the 10-minute busy limit, and a main stream's wait starts only once the pair rule's 2 minutes after its second stream's move are over. A move left 0.2 seconds unrecorded on each stream (at 10 frames a second).
- Export across a move: one clip from both disks, with the 0.2-second gap in `Amax-Gaps` and in the audit row.
- Stop new recordings with the other disk full: all four streams moved at once to Disk 1 (every disk that takes recordings was full, so the one with the least demand); `storage.drain_stuck` is not raised, as Disk 1 takes recordings. Resumed.
- Unplug and plug back (`umount -l`, twice): not connected at the next check (within 10 seconds), `storage.offline` a warning, the empty mount point left empty; `/list` named the disk in `Amax-Unavailable` (without a span when its last count found none of that camera's recordings, as here, where Yard disk was counted before the streams moved onto it; with one once a count had found them, running up to the streams' last move when that count was older than the move, as in step 6 of section 16.6), the export answered 409 `disk_unavailable` and with `partial=1` saved the rest, audited "left out: Yard disk (not connected)". Working again within 30 seconds of the mount.
- Read-only after an error (as above): `error`/`read_only` at the next check, both second streams moved to Disk 1 within 2 seconds keeping Yard disk as their preferred disk, `storage.unreadable` critical ("“Yard disk” has become read-only", "Its 2 cameras now record on other disks.") about 90 seconds later, and `/list` still showed Yard disk's video. The last 30 seconds the kernel had not written when the file system went read-only were lost; `e2fsck` and a new mount brought it back.
- Remove and add again: 403 asking for the password, then 200 with what it holds; its files stayed and `/list` stopped showing them; added again it got a new number and the same disk id, and its video listed again.
- Restart: Disk 1 was still full and the second streams were waiting to go back to Yard disk because their cameras were busy. The server forgets which cameras are busy when it stops, so the first plan pass moved them at once, while MediaMTX started anyway; nothing else moved, and the configuration named each stream's disk before MediaMTX started.
- Reinstall over the same folder: a new data folder started with `-recordings` naming Yard disk's folder took it over as its Disk 1 with the same disk id, wrote its own id in the marker, audited `recording_disk.adopt`, recorded there and listed the old server's video once the camera was added again.
- Not tried here: Windows, macOS, a hard-mounted NFS share, a reboot with a late mount, 100 cameras, upgrading a v0.19.1 install while its disk is full, and downgrading.

## 17. README changes

**README.md**
- Upgrading keeps the recording disks.
- Install: `-recordings` names a recording disk; `amaxvms add-disk` and `amaxvms disks`.
- Admin Tool: "recording disks: add, give access".
- API table: the six recording-disks endpoints; `/system` `disks`, `records_on`, `recordings_available`; `/media` `recordings_available`, `live_available`; export `partial` and the new trailers; `/setup` "the first recording disk".
- Backup and restore: "Recording disks describe this computer: they are not in a backup, and a restore keeps the server's own."
- MediaMTX: video is recorded on the recording disks; port 9996 is served by Amax VMS itself, from every disk, and works without MediaMTX.
- New section **Recording disks**: spreading; moves and their gap (up to one key-frame interval, longer with dynamic settings, worst case 1000 frames); preferred disks and late mounts; pool-full order and the daily balance; drain; remove; drop-out and return; reinstalling over the same folder; network folders per OS with mount options; the Linux `nofail`/`chattr +i` tips; the macOS automount and Spotlight tips; what Amax VMS does not do (section 18).
- Health table: the per-disk rows and `storage.no_disk`, `no_access`, `drain_stuck`, `unstable`, `write_errors`, `shared_space`.
- Events: `storage.pruned` `disk_id`/`disk`, and `storage.disks`.

**client/README.md**: the Recording disks tab, the System tab summary, the health action, the timeline shading and the export dialog.

## 18. What we will not do

These are also in the app's help text and the README:
- No RAID, mirroring, LVM, Storage Spaces, ZFS, or extending or joining partitions. The operating system does that, and the same folder is kept.
- No copying or moving of recorded video between disks. Video stays where it was recorded until its retention ends. To empty a disk, stop new recordings on it and wait, or remove it (its files stay).
- No recording one stream on two disks at once (no redundancy).
- No pinning a camera to a chosen disk, and no archive tiers, in this version.
- No retention per disk: retention stays per camera.
- No formatting or mounting of disks, and no keeping of network-share passwords.
- No adding of disks by themselves, and no recording into an unmarked folder.
- No cloud storage.

## 19. Risks

- The ported playback code must follow MediaMTX upgrades. One version constant, the workflow pin test, the `mtxi` version check and the ported MediaMTX tests guard this. Upgrading MediaMTX means re-porting `internal/recordings` in the same pull request.
- A move loses up to one key-frame interval. Moves are rare, staggered and kept away from busy cameras.
- A restart of MediaMTX by the watchdog drops live viewers for a few seconds. It is limited to once per 10 minutes and only for a disk that is failing.
- The shared-space test needs 2 GiB free on the new disk and up to 30 seconds. A NAS that reports free space very late may pass the test wrongly; the run-time check catches it.
- macOS daemon access to external volumes, Windows UNC paths in MediaMTX's configuration, and killing MediaMTX on a hard NFS mount need the manual QA above.
- A drained or barred disk with nowhere to go keeps recording on purpose, and health says so.

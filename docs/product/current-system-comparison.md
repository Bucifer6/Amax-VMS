# Amax VMS compared with the site's current system

15 December 2026

## About this document

The site uses Avigilon Control Center (ACC) 7.14 with Avigilon and Axis cameras. It has two recording servers and an Avigilon Access Control Manager (ACM) appliance. The user sent a 13-minute screen recording of ACC, without commentary. It shows the features they rely on every day. They want Amax VMS to match or beat them.

They also said how closely it must match: "these can look differently, maybe in a more optimized manner but needs to work in a similar fashion". So this plan copies behaviour, not looks.

How the recording was studied:

1. The recording was watched frame by frame. Each feature was written up with the times it appears and how long the user spent on it. That gave a catalogue of 62 features in 9 areas.
2. For each feature, a reviewer read the Amax VMS code (the Go server in `server/` and the Flutter app in `client/`). They marked it exists, partial or missing, with file references.
3. A second reviewer checked each verdict against the code. Where the two disagreed, this document uses the corrected status.

After the recording, the user asked for more. These are binding and are in the plan:

- On the timeline, motion in red on the bar and the recording before and after each event in blue. In their words: "this allows for quicker identification of camera events."
- People, vehicles and other analytics events, each in its own colour, with a key. A colour always comes with an icon and a word.
- Focus of Attention brings up the picture and the newest events at the top. Alarms come first and stay at the top until acknowledged, and newer alarms come in at the top. Other events show as they arrive, under the waiting alarms.
- A setting to acknowledge alarms automatically. ACC's alarm setup has "Auto acknowledge alarm immediately after it activates".
- Every event picture opens a 30-second replay of the event when clicked.
- More recording disks, to extend storage. A separate design exists; this plan only places it.
- "Please check the other features and ensure we have the same on our VMS app."

### Summary

| | Features |
|---|---|
| In the recording | 62 |
| Already in Amax VMS | 8 |
| Partly in Amax VMS | 51 |
| Missing | 3 |
| Added by the user after the recording | 5 (analytics colours on the timeline, Focus order, auto-acknowledge, 30-second replay from a picture, several recording disks) |

Most features are partial. Amax VMS does the job, but in another place or with fewer options. The biggest gaps are:

- The timeline colours. The server has the data, but the app draws it almost the opposite way round.
- Recorded mode for a whole view, with one timeline row per camera.
- Thumbnail search with Step in and Step out, which was the longest workflow in the recording.
- Pictures in the live event list, and a replay from each picture.
- Moving, swapping and enlarging tiles in place, with animation.
- A stored, searchable log of server and device events, and a site health report.

### How to read the tables

- **Status** is exists, partial or missing, as corrected by the second check.
- **Value** is high, medium or low for this site.
- **Effort** is S (a few days), M (about a week), L (two to three weeks) or XL (more).
- File references are relative to the repository root, as the code stood on 15 December 2026. Line numbers move, so search for the named function if a line has moved.

Every area's reviewer also looked at the timeline colours. Their findings agree. They are merged into PB-02 and Batch 1.

Two pieces of work were in progress, and not yet committed, when this was written:

- The server's activity route, `GET /api/v1/cameras/{id}/activity`, in `server/internal/api/activity.go` and `server/internal/store/activity.go`, with tests and a README row.
- Timeline colour tokens in `client/lib/ui/theme.dart` (`recordedVideo`, `motionVideo`, `personVideo`, `vehicleVideo`, `analyticsVideo`), with a contrast test in `client/test/design_test.dart`.

Batch 1 builds on both.

## 1. Live view, tiles and layouts

| ID | Feature | What ACC does | Amax VMS today | Gap | Value | Effort |
|---|---|---|---|---|---|---|
| LV-01 | Live or Recorded for the whole view | A Live / Recorded switch for the view. Recorded plays every tile, puts the time on each tile, opens a timeline with a row per camera, adds a Search menu, and resumes where playback stopped. | Partial. Live / Recordings plays the selected tile's camera only, starting a minute ago (`client/lib/screens/live.dart` `_modeSwitch`, about 436-466; `client/lib/screens/shell.dart` `_review` holds one camera). | Not the whole view. No time on tiles. One timeline row. Always starts a minute ago. No Search menu. | High | XL |
| LV-02 | Layouts with merged tiles | Layouts such as one 2x2 tile with 12 small ones. When the layout changes, cameras keep their order, empty tiles are dropped, video keeps playing, and tiles glide to their new places. | Partial. Presets with merged tiles up to 8x8, and the new Edit layouts dialog (`client/lib/state/views.dart` `TileLayout`; `client/lib/screens/layout_editor.dart`). Tiles jump (plain `Positioned` in `LayoutGrid`, `live.dart` about 1351). A tile can restart its video when its size picks another stream. `setLayout` maps tile 1 to tile 1 and so on, then cuts the list, so cameras in later tiles are lost even when earlier tiles are empty (`views.dart` `setLayout`, `_fit`). | No animation. Video restarts. Cameras can be dropped. | High | S |
| LV-03 | Whole picture in tiles | Keeps the picture's shape, with black bars. | Partial. Grid tiles always crop to fill (`live.dart` passes `cover: true`; `_AdaptiveVideo` passes `full: false`). Only the camera page shows the whole picture. | The edges of the scene are hidden in wide or tall tiles. | High | S |
| LV-04 | Tile name, hover buttons, sound mark | Name on every tile. On hover: output trigger, snapshot, maximise and close. A mic mark on cameras with sound. | Partial. Name, a Rec mark, Record now and Trigger action on hover, and a menu (`client/lib/ui/widgets.dart` `VideoTile`; `client/lib/ui/tile_actions.dart`; `client/lib/ui/live_controls.dart`). No snapshot button. Maximise and close are in the menu. Sound shows only on hover. | One-click picture, maximise and close. A sound mark that always shows. | Medium | M |
| LV-05 | Recording dot: red, blue, white | A dot on each tile. Red while recording because of motion, blue while recording without motion, white on standby. | Partial. A red Rec mark from the media server's recording flag (`widgets.dart` `RecordingMark`). Cameras that record on motion record all the time and the sweep deletes later (`server/internal/media/media.go` about 326-345; `server/internal/media/sweep.go`), so the flag is always on. | Cannot tell motion from buffer or standby. | High | M |
| LV-06 | Offline tile | "Not Present" in the middle of the tile. | Exists. A centred offline icon, with "Offline" in the header (`widgets.dart` about 394-408). | The word is small on a video wall. | Low | S |
| LV-07 | Empty tile | A placeholder with the logo. | Exists. "Empty tile", with a hint and add buttons (`live.dart` `_EmptyCell`). | None. | Low | - |
| LV-08 | Maximise and restore a tile | The tile grows to fill the view, with animation. The others dim. Restore shrinks it back. A map keeps its zoom. | Partial. Double-click opens a separate camera page (`live.dart` `onDoubleTap`; `client/lib/screens/cameras.dart` `openCamera`). Maps and other panels cannot be enlarged. | No in-place maximise, dimming or restore. No maps. | High | M |
| LV-09 | Close what a tile shows | One click on X. The tile empties and the layout stays. | Exists. "Take off this view" in the tile menu (`live.dart` about 2246; `views.dart` `clear()`). | Two clicks. No Undo. No Delete key. | Medium | S |
| LV-10 | Drag tiles to move or swap | Drag a tile onto another. They swap and glide. | Missing. Only camera-list rows can be dragged, and `place()` overwrites (`live.dart` about 881-901; `views.dart` `place`). | Tiles cannot be moved or swapped. | High | M |
| LV-11 | Selected tile shown in the tree | The selected tile has a border. The tree highlights its camera or map. | Partial. A 3 px border, and "Tile 3 · Car park" in the bar (`widgets.dart`; `live.dart` `_selectionBar`). The camera list does not follow. | The tree does not follow the selection. | Medium | S |
| LV-12 | View toolbar | Full screen, cycle views, save view, send view. Zoom, pan and PTZ tools. | Partial. Full screen (F11), view tabs, edit, options and action buttons. Zoom and PTZ sit inside tiles (`live.dart` `_ViewBar`; `client/lib/ui/zoom.dart`). Views are kept on each device only (`views.dart` `ViewStore`). | No view cycling. Views cannot be shared or sent. | Medium | L |

## 2. Camera tree, saved views and maps

| ID | Feature | What ACC does | Amax VMS today | Gap | Value | Effort |
|---|---|---|---|---|---|---|
| TM-01 | Folding, resizable camera list | Folds to a grip at the edge. A splitter widens it. | Partial. A fixed 256 px list with a hide button (`live.dart` about 264-305). | No splitter. Nothing left at the edge when hidden. Width not kept. | Medium | S |
| TM-02 | One site tree for cameras, views, maps and web pages | A search box, nested folders, an icon per type, a red badge when offline, a hover preview, and ticks in search. | Partial. "Find a camera", grouping by server and path, and an Offline word (`live.dart` `CameraList`; `client/lib/state/groups.dart`). A path becomes one heading. Cameras only. No type icons or preview. | No nested folders. No views, maps or links in the tree. No PTZ icon. No preview. | High | L |
| TM-03 | Open from the tree; bold for what is on screen | A click opens the item in a tile. Items in the open view are bold. | Partial. Selecting a camera fills the selected tile, and dragging works (`live.dart` about 274-276, 855-873). Nothing marks cameras on screen. Maps are not in the list. | No "on screen" mark. Maps and views can't be opened from the tree. | Medium | S |
| TM-04 | Saved views for the whole site | Many named views in the tree, for every operator. | Partial. Named views as tabs, with new, rename, delete and Undo, saved on the device (`views.dart` `ViewStore`, key `views.<address>`). The server has no views. | Views can't be shared between desks or operators. | High | L |
| TM-05 | Web page in the tree | An "ACM" link in the tree. | Partial. A tile can show a web page (`views.dart` `PanelKind.web`; `client/lib/web/web_page.dart`), with the address typed into each tile. | No shared list of links. | Low | M |
| TM-06 | Aerial photo map | A photo map in a tile, with a compass and zoom buttons. It can be maximised. | Partial (corrected). Photo plans up to 15 MB work (`server/internal/api/maps.go`), with wheel and pinch zoom (`client/lib/screens/maps.dart`). A map tile can't be enlarged. No zoom buttons. No north mark. | Enlarge map tiles (LV-08), zoom buttons (TM-08), a north mark. | Medium | S |
| TM-07 | Site plan with cones and labels | Type icons, field-of-view cones, and names cut with "...". | Partial. Markers in their live state colour, with cones (`maps.dart` `_Marker`, `MapPainter`). Every cone is the same size. No type icon. Long names overlap. | Cones can't show real coverage. Labels pile up. | Medium | M |
| TM-08 | Map zoom with icons at a fixed size | The plan scales. Icons and labels stay the same size, so crowded labels pull apart. | Partial. Markers scale with the plan (`maps.dart` about 866-929). No zoom buttons. A tile does not keep its zoom. | Icons grow with the plan. No buttons or keys. | High | M |
| TM-09 | Live preview from the map | Pointing at a camera on the map shows live video. Dragging opens it in a tile. | Partial. A tap opens a sheet with live video (`maps.dart` `_preview`). No hover preview. Markers can't be dragged. | No hover preview. No drag to a tile. | Medium | M |

## 3. Playback, timeline and export

| ID | Feature | What ACC does | Amax VMS today | Gap | Value | Effort |
|---|---|---|---|---|---|---|
| PB-01 | Timeline panel and controls | Play and step buttons, a clock with milliseconds and the long date, a row per camera with previous and next buttons, a zoom slider, and a resize grip. | Partial. Previous and next day, a date button, back and forward 30 s, play, and an HH:MM:SS clock, on one row (`client/lib/screens/playback.dart` about 681-731; `client/lib/state/timeline.dart`). | No speed, frame step or next event. No milliseconds. One row. No resize. | High | L |
| PB-02 | Timeline colours (the user's request) | Red where motion was recorded. Light blue for recording with no motion, which is the time before and after each event. Near-white where nothing was recorded. Red wins when zoomed out. | Partial. Recorded time is in the primary colour (navy). Motion and detections share one thin blue lane under the bar. Alarms and the playhead are red (`playback.dart` `_TimelinePainter`, about 1081-1229; `client/lib/ui/theme.dart` motion `#135EB2`). The app reads at most 1,000 alarms, filtered on start time (`client/lib/workspace.dart` 236-237; `server/internal/store/alarms.go` about 584-637). The live strip uses the board's newest 200 alarms across all cameras (`client/lib/state/board.dart`). | Colours and layout are the wrong way round. Motion goes missing on busy days. The key doesn't explain the blue. No jump to the next motion. | High | M |
| PB-03 | Zoom from years to under a second | The ruler adapts to the zoom. The future and the time before the first recording are shaded. | Partial. Three fixed zooms within one day. Tap only (`timeline.dart` about 55-99). | No wheel, pinch or drag. No minutes or seconds. One day only. No shading. | Medium | M |
| PB-04 | Markers on the timeline | Bookmark flags, draggable range handles, and lettered pins for thumbnail results. | Partial. Bookmark flags, and a clip band set with buttons (`playback.dart` about 1154-1210). | No drag handles, no dimming outside the range, no highlighted bookmark, no pins. | Medium | M |
| PB-05 | Open a search result at its time | "Open In View" opens a single-tile view at the exact time. | Exists. Results and alarms open the camera's recordings at their time (`client/lib/screens/search.dart` `_play`; `workspace.dart`). | Opens a full page 10 s early, not a tile. Search and alarms behave differently on a desktop. | Medium | S |
| PB-06 | Export queue | An Export tab with Add, Remove, Clear finished and Export. | Partial. One clip at a time, with a SHA-256 check and the audit log (`playback.dart`; `server/internal/api/export.go`). | No queue, no bookmark export, no batch. Burning to disc is not needed. | Medium | M |

## 4. Search

| ID | Feature | What ACC does | Amax VMS today | Gap | Value | Effort |
|---|---|---|---|---|---|---|
| SR-01 | Search form | A camera tree with ticks. From and To to the millisecond, with a Duration. Filled in from playback. | Partial. Preset periods. One camera or all (`search.dart` about 33-41, 879-901). | No custom range. No several cameras. No fill from playback. | High | M |
| SR-02 | Bookmarks | Title, several cameras, lock, a preview pane, bulk actions, export. | Partial. One camera and a note. Search by note. Delete. Video is kept until the bookmark is removed (`server/internal/store/bookmarks.go`; `client/lib/ui/bookmarks.dart`). No edit. | No edit, title, several cameras, lock or unlock, preview, bulk actions or export. | High | L |
| SR-03 | Alarm search | Tick named alarms. A results table with notes. | Partial. Search > Events matches text in the app (`search.dart` about 65-80). The server's kind filter isn't used. | No list of named alarms. No table or CSV. | Medium | M |
| SR-04 | Motion search | Draw an area after the event. Classified or pixel motion, threshold and join. | Partial. Motion periods are found by typing "motion". People and vehicles search has no area (`server/internal/analytics/motion.go`; `server/internal/store/objects.go`). | No area after the fact, threshold, join, confidence or minimum time. | High | L |
| SR-05 | Thumbnail search with Step in and Step out | Evenly spaced pictures over recorded time. Drill down. Open in a view. | Missing. Nothing grabs frames from recordings. Planned for v0.22 (`docs/product/feature-catalog.md` about 224). | The whole feature. | High | L |
| SR-06 | Appearance search options | A dialog: person or vehicle, hair, gender, age, clothing. | Partial. Words for clothing colours, carried items and vehicles. Free text. Look-alikes (`server/internal/api/objects.go` about 52-80). No face, gender or age, on purpose. | No guided dialog. Hair only through free text. | Medium | M |

## 5. Live events and alarms

| ID | Feature | What ACC does | Amax VMS today | Gap | Value | Effort |
|---|---|---|---|---|---|---|
| EV-01 | Focus of Attention overview | Every camera on one canvas, grouped by folder. A camera lights up on an event, then fades. Hover shows live video with the event and time. Zoom, pan and fit. | Partial. The Focus page shows every camera as a status card, grouped, with counts and a hover preview (`client/lib/screens/focus.dart`). Cards are 210x76 px, so 100 cameras need scrolling. Motion clears the moment it ends. The preview has no event time. Motion is "Log only" by default, so nothing lights up for it (`client/lib/api/event_prefs.dart` about 192-194). | No compact view. No afterglow. No last event. No full path. Motion hidden by default. | High | M |
| EV-02 | Recent events with pictures | A live list, newest first. Each card has a picture, the event, the camera and the time with seconds. | Partial. The Event monitor is a live list (`client/lib/screens/event_dock.dart`). Rows have no picture: alarms store none (`server/internal/store/alarms.go` schema). Times have no seconds (`widgets.dart` `formatTimeOfDay`). | No pictures. No seconds. | High | L |
| EV-03 | Focus settings | Event types to show, cameras to include with a search, and an option to hide cameras that aren't ticked. | Partial. "Events I see" sets a level per kind and a camera scope, kept on the server per user (`client/lib/screens/event_prefs.dart`). No search in the camera scope. Focus always shows every camera. | No search. Can't hide unheard cameras. | Medium | S |
| EV-04 | Alarm filters | Active, Assigned to me, Assigned to others, Acknowledged. | Partial. A queue and a history with a state filter, and claim pills (`client/lib/screens/alarms.dart`). No filter by who has an alarm. | No "Mine" or "Others have". | Medium | S |
| EV-05 | Alarms on top until acknowledged (user) | Waiting alarms stay at the top, newest first. Other events come in below. | Partial. Focus lists waiting alarms first, then recent events, newest first (`focus.dart` `_AttentionList`). The Event monitor mixes alarms in with everything else by time (`event_dock.dart` about 41-60). | Alarms aren't kept on top in the Event monitor. No pictures. | High | S |
| EV-06 | Acknowledge automatically (user) | "Auto acknowledge alarm immediately after it activates". | Missing. Alarm handling has priorities, outcomes and escalation only (`server/internal/store/alarm_settings.go` `AlarmSettings`). | The whole feature. | Medium | S |
| EV-07 | Click a picture for a 30-second replay (user) | Clicking an event's picture plays the event. | Partial. Tapping an event opens the full player from 10 s before (`event_dock.dart` `_AlarmRow`; `playback.dart` about 197-203). Live tiles already have "Instant replay · 30 seconds" (`live_controls.dart` about 147). | No picture to click. No short replay in place. | High | M |

## 6. Devices and camera setup

| ID | Feature | What ACC does | Amax VMS today | Gap | Value | Effort |
|---|---|---|---|---|---|---|
| CS-01 | Connect and disconnect devices | Found and connected devices in sortable tables, by server, with status and security. Connect, Replace, Disconnect, Change password. Uninitialised devices. I/O modules and speakers. | Partial. Setup > Devices lists cameras with status, security and details, and finds cameras on the network (`client/lib/screens/setup.dart`). Found devices only offer Copy. No Remove there. One server only. Opening the tab makes one live camera call per camera (`server/internal/api/devices.go` about 120-140). No speakers. Moxa I/O only through integrations. | No table, Add or Remove. No all-servers view. No first password. | High | M |
| CS-02 | Setup tree | Site > servers > devices, with type icons and a "Not present" badge. | Partial. Setup is a grid of tiles, and Devices is a flat list (`setup.dart` `SetupHub`). A server > group > camera tree exists only on Live. | No setup tree. | Medium | M |
| CS-03 | Camera setup pages | Tiles for each settings page, with Apply to devices and Restore defaults. | Partial. Tabs for General, Network, Image and rotation, Streams, Recording, Motion and AI, Privacy, PTZ and Clock (`client/lib/screens/camera_settings.dart`). Copy to other cameras exists for streams and recording. | No Inputs and outputs, Audio, image copy, or Undo on Image. | Medium | M |
| CS-04 | Image and display | Exposure, gain, shutter, night threshold, backlight level, white balance gains, a histogram. | Partial. Brightness, contrast, colour, sharpness, day and night, WDR, backlight on or off, white balance, stabilisation, defog, tone, noise, rotation, zoom and focus (`client/lib/screens/camera_device.dart`; `server/internal/onvif/settings.go`). | No exposure controls, night threshold, levels, gains or histogram. | Medium | M |
| CS-05 | Compression and image rate | Format, rate, quality, bit rate, resolution, keyframes. SmartCodec. | Exists. All of these on the Streams tab, with copy to other cameras (`camera_device.dart`). SmartCodec is Avigilon's own and not in ONVIF. | Format is read-only. | Low | S |
| CS-06 | Privacy zones | Zones drawn on the camera. | Exists. Drawn zones become camera masks over ONVIF, and the app also covers them (`server/internal/api/privacy.go`; `client/lib/ui/privacy.dart`). | None. | Medium | - |
| CS-07 | Dewarping | Fisheye dewarping settings. | Missing. Planned for v0.23 (`feature-catalog.md` about 142). The site has no fisheye. | The whole feature, when needed. | Low | L |

## 7. Analytics setup

| ID | Feature | What ACC does | Amax VMS today | Gap | Value | Effort |
|---|---|---|---|---|---|---|
| AN-01 | Classified motion with time before and after | One dialog: area, object types, sensitivity, threshold time, record time before and after. | Partial. The pieces exist across two tabs: zones, people and vehicles, sensitivity, and record on motion or detections with keep before and after (`client/lib/screens/camera_fields.dart`; `server/internal/store/analytics.go`; `server/internal/store/record_mode.go`). Threshold time is fixed at 2 frames (`server/internal/analytics/motion.go`). The detector's confidence is fixed at 0.45 (`server/internal/detect/yolox.go`). | No threshold time or detection sensitivity. Not in one place. No zoom in the zone editor. | High | S |
| AN-02 | Pixel motion | A painted area, sensitivity, threshold, and a live motion level against the threshold. | Partial. Server pixel motion with polygon zones and one sensitivity (`motion.go`; `client/lib/ui/zones.dart`). | No live level, separate threshold, areas to ignore, or Restore defaults. | Medium | M |
| AN-03 | Analytics events for a camera | A list with Add, Edit, Delete, a summary and a preview. | Partial. A rule list with icons and a summary (`client/lib/screens/analytics_rules.dart`). | No on/off, schedule, preview picture or detail. | Medium | M |
| AN-04 | Edit an analytics rule | Name, enabled, activity, object types, sensitivity, number of objects, threshold time, timeout. | Partial. Name, area or line, objects, colour, wait for loitering, and crowd size (`analytics_rules.dart`). Crowd already counts objects and loitering already times them (`server/internal/analytics/rules.go`). | Objects-in-area can't combine a count and a time. No on/off, timeout, per-rule sensitivity or name suggestions. | High | M |
| AN-05 | Teach by example | Mark detections right or wrong, then apply. | Partial. Search classes learn from examples, and alarm outcomes record false alarms (`server/internal/store/classes.go`; `alarm_settings.go`). Nothing tunes a camera from its marks. | No per-camera teaching. The user's ACC showed no markers, so it is little used. | Medium | L |

## 8. Site administration

| ID | Feature | What ACC does | Amax VMS today | Gap | Value | Effort |
|---|---|---|---|---|---|---|
| AD-01 | Users and groups | Users with names; groups; an external directory. | Partial. Users with three roles and camera access (`client/lib/screens/settings.dart` `UsersTab`; `server/internal/store/users.go`). No names, groups or directory. | Rights are set on each user one by one. | High | L |
| AD-02 | Add or edit a user | Names, email, idle sign-out, password rules and expiry, strength. | Partial. Username, password and role (`settings.dart` `_UserDialog`). Sessions last 30 days and end after 12 h unused (`users.go`). | No names, idle sign-out, expiry or strength bar. | Medium | M |
| AD-03 | Site setup tiles | General, Backup, Notifications, Rules, Upgrade. | Exists. The Setup hub's groups cover these (`settings.dart`; `setup.dart`). | No site name. The app doesn't say when a newer version is out. | Low | S |
| AD-04 | Several servers as one site | A list of recording servers with version and status. | Partial. The app signs in to several servers and opens them together (`client/lib/screens/servers.dart`). No version or status. Health covers the home server only. No shared settings or failover. | No site server list. No shared site. | Medium | L |
| AD-05 | Site health report | Per server: CPU, memory, uptime, network, peak load. A device table with live compression and retention. PDF and CSV. | Partial. System health lists problems, cameras, storage, integrations and access systems (`client/lib/screens/health.dart`; `server/internal/api/health.go`). No CPU, memory or network figures. No device table. No export. | No resource figures, device table or export. | High | L |
| AD-06 | Site logs | Search server, device, user and access events by severity, source and time. | Partial. Separate audit, alarm, door and in-memory server logs (`client/lib/screens/audit_log.dart`; `client/lib/screens/server_log.dart`). Camera offline and similar events are never stored. | A camera that went offline last week can't be found. | High | M |
| AD-07 | User connections | Who is signed in, from where, for how long, with Log users out. | Partial. An admin can end all of one user's sessions without seeing them (`server/internal/api/auth.go` `endUserSessions`). | No list. Can't end one connection. | Medium | M |
| AD-08 | ACM access control | ACM in the tree, in health and in logs. | Partial. ACM connects, tests and lists doors. Events and unlock are "not yet" (`server/internal/accessctl/acm.go`; `README.md` about 809). | ACM door events don't reach Amax. | High | L |

## 9. Client shell, sign-in and settings

| ID | Feature | What ACC does | Amax VMS today | Gap | Value | Effort |
|---|---|---|---|---|---|---|
| CL-01 | Main menu | A slide-out menu: View, Search, Export, Manage, Help, About. | Partial. Page tabs, an account menu and a command palette (Ctrl+K) (`shell.dart`). No About or Help. | Functions are spread over three places. No About. | Medium | S |
| CL-02 | Tabs for each function | Each function opens as its own tab and keeps its state. | Partial. Views are tabs. Live is kept alive. Other pages lose their state when you switch, and System health, Reports and Server settings cover the window (`shell.dart` about 1180-1276). | Search results and filters are lost. Admin pages aren't tabs. | Medium | M |
| CL-03 | Site sign-in | A site list with a connected tick. Windows sign-in. A notice when new sites appear. | Partial. Sign-in, finding servers on the network, and a server list with ticks (`client/lib/screens/connect.dart`; `servers.dart`). | No Windows sign-in. No notice of new servers. | Low | S |
| CL-04 | App settings | Window layout, full screen, notifications, cycle time, language, bandwidth limit, duplex audio. | Partial. Theme, video engine, Save data and outlines in the account menu. Tour times per tile (`client/lib/state/views.dart`). The main window always opens at 1280x720. No desktop notifications. | No settings window. No desktop notifications, window memory or bandwidth cap. | Medium | M |
| CL-05 | Status badge and settings menu | A count badge and a settings menu at the top right. | Exists. A health pill, an alarms button with a count, and the account menu (`health.dart` `HealthIndicator`; `shell.dart`). | None. | Medium | - |

## 10. Storage (added by the user)

| ID | Feature | What the user wants | Amax VMS today | Gap | Value | Effort |
|---|---|---|---|---|---|---|
| ST-01 | Several recording disks | Add another disk to extend recording storage. | Missing. One recordings folder, chosen at first-run setup (`server/internal/media/recdir.go`; `server/internal/media/volumes.go`). Being designed and built separately. | Storage can't grow past one disk. | High | L |

## What we will build

### Rules for every batch

- Match how ACC works, not how it looks.
- Never use colour alone. Every colour comes with an icon and a word, a shape, a height or a position.
- Plain, short copy, in British English.
- When the app meets an older server that lacks a new route (404), it falls back to what works today, and says so if something is missing.
- A setting added to a stored object must survive a save from an older app. The server keeps the stored value when a field is absent from the request.
- Every batch ships with server tests, app tests, a README row for each new route, and an updated `client/README.md`.
- Respect reduced motion: animations become instant when `MediaQuery.disableAnimations` is on.

### Order

| Batch | Name | Covers | Why here |
|---|---|---|---|
| 1 | Timeline colours and key | PB-02 (and the timeline findings from every area) | The user asked for it first. |
| 2 | Live tiles that move, grow and show recording state | LV-02, LV-03, LV-04, LV-05, LV-06, LV-08, LV-09, LV-10, LV-11, TM-03 | High value, mostly small or medium. The first thing the user showed. |
| 3 | Focus of Attention and live events | EV-01 to EV-07 | The user's added requirements. |
| 4 | Several recording disks | ST-01 | The user's added requirement. Separate design. |
| 5 | Playback controls and zoom | PB-01 (controls), PB-03, PB-04, PB-05 | High value, medium effort, builds on Batch 1. |
| 6 | Analytics setup | AN-01, AN-02, AN-03, AN-04 | High value, small to medium. Sets up what the timeline shows. |
| 7 | Logs, devices and connections | AD-06, CS-01, AD-07, AD-04 (stage 1) | High-value admin work of medium size. |
| 8 | Main menu, tabs and app settings | CL-01, CL-02, CL-03, CL-04, TM-01 | Medium value, small to medium. |
| 9 | Recorded mode for the whole view | LV-01, PB-01 (rows per camera) | High value but XL. Needs Batches 1 and 5. |
| 10 | Search form, alarms, bookmarks and appearance | SR-01, SR-02, SR-03, SR-06 | High value, medium to large. |
| 11 | Thumbnail and motion search | SR-05, SR-04 | High value, large. Needs Batch 10's form. |
| 12 | Site explorer, shared views and maps | TM-02, TM-04, TM-05, TM-06, TM-07, TM-08, TM-09, LV-12 | Large, touches many screens. |
| 13 | Site health report | AD-05, AD-03 | High value, large. |
| 14 | Users, groups and sign-in rules | AD-01, AD-02 | Large. Ties in with directory sign-in (roadmap 20.1). |
| 15 | Camera setup pages | CS-02, CS-03, CS-04, CS-05 | Medium value. |
| 16 | Access control and later items | AD-08, PB-06, AN-05, AD-04 (stage 2), CS-07 | Need outside parts (ACM licence and appliance), or are rarely used. |

---

### Batch 1. Timeline colours and key

**Goal.** On every timeline (Playback, Recordings mode in Live, and the live recording strip), red on the bar means motion. Blue means recorded video with no motion. On a camera that records on motion, that blue is exactly the video kept before and after each event. People, vehicles and other analytics each have their own colour. A key under the bar names every colour with an icon and a word.

#### B1.1 Activity route on the server (finish and ship)

Server (written, not yet committed: `server/internal/api/activity.go`, `server/internal/store/activity.go`, the route in `server/internal/api/api.go`, the README row):

- `GET /api/v1/cameras/{id}/activity?from=&to=`, for viewers. Times are RFC 3339. Defaults to the last 24 hours. At most 7 days, else 400. `from` after `to` gives 400.
- Users limited to some cameras get 404 for the others (`cameraOr404`).
- Reads the `alarms` table on the `alarms_camera` index, from 6 hours before `from`.
- `activity`: periods per kind (`motion`, `person`, `vehicle`, `object`, `line_crossing`, `loitering`, `crowd`). Periods of one kind less than 2 s apart are joined. Motion from the camera and from the server's own detector merges, because it has one kind. Periods are cut to the window. One still going ends now, with `open: true`. `kept: false` marks plain motion on a camera that keeps only the video around detections.
- `alarms`: the kinds that need acknowledging, newest first, at most 1,000, with `id`, `kind`, `start`, `end` (null while going on) and `priority`.
- Also `record_mode`, `pre_event_seconds`, `post_event_seconds`, `motion_source` (`server`, `camera` or `none`), `history_from`, `history_days`, and `truncated` (over 20,000 periods or 1,000 alarms).

Add:

- Axis VMD4 motion. In `server/internal/onvif/events.go` `Classify`, read topics containing `tnsaxis:cameraapplicationplatform/vmd/` with an `active` item as motion, with the profile name as the source. Leave VMD3 ignored, as now, because it repeats `VideoSource/MotionAlarm`.
- A contract fixture in `client/test/fixtures/api` from a real answer.

Tests: the existing `TestActivitySpansMergeAndClip`, `TestActivitySpansBusyDay`, `TestActivitySpansCaps` and `TestCameraActivity`. Add any that are missing: a period across midnight, an open period, a limited user gets 404, a window over 7 days gets 400. Add `Classify` cases for VMD4 active and inactive.

#### B1.2 Activity in the app

App:

- `client/lib/api/models.dart`: `CameraActivity` with `spans` (`ActivitySpan`: kind, start, end, kept, open), `alarms` (`ActivityAlarm`: id, kind, start, end, priority), `recordMode`, `preEventSeconds`, `postEventSeconds`, `motionSource`, `historyFrom`, `historyDays` and `truncated`.
- `client/lib/api/client.dart`: `activity(cameraId, from, to)`. `client/lib/api/fleet.dart` sends it to the camera's own server, as `workspace.dart` does for alarms.
- Older servers (0.19.1 and before) answer 404. Then page `GET /api/v1/alarms?camera=&after=&before=` with `before_id`, up to 10 pages of 1,000, and build the same periods in the app with the same joining rule.
- `PlaybackPage._loadDay` (`playback.dart` about 162-215) loads activity alongside the recorded spans.
- `RecordingStrip` (`client/lib/screens/recording_strip.dart`) loads activity for its camera and day, instead of `board.alarms`.
- While today is shown: `alarm.started` and `alarm.ended` events for this camera, of an activity kind, extend or close the open period. Recorded spans reload every 60 s.

Tests: `api_contract_test.dart` parses the fixture. A fake 404 makes the fallback build the same periods. `recording_strip_test.dart` counts motion from activity, not from `board.alarms`.

#### B1.3 Bands: a pure function

App, in `client/lib/state/timeline.dart`:

- `List<TimelineBand> timelineBands(recorded, activity, from, to, msPerPixel)`.
- Band kinds: `notRecorded`, `recorded`, `motion`, `person`, `vehicle`, `analytics` (objects, line crossing, loitering, crowds). Activity bands carry `recorded: true` or `false`.
- Where several kinds overlap, the most specific wins: person, then vehicle, then other analytics, then motion.
- Each activity band is at least 2 px wide, so a 5-second event shows at 24-hour zoom. Bands of one kind less than 1 px apart merge.
- A blue band touching a red one is marked "before motion" or "after motion", for the tooltip.
- `previousActivity(bands, at, kinds)` and `nextActivity(bands, at, kinds)`.

Tests in `client/test/timeline_test.dart`: a motion camera keeping 10 s before and 30 s after; people over motion; motion with no recording under it; the 2 px minimum at 24 hours; merging under 1 px; a period across midnight; next and previous.

#### B1.4 Painter, colours and key

Colours: the `StateColors` tokens already in `client/lib/ui/theme.dart` (uncommitted).

| Token | Light | Dark | Control room |
|---|---|---|---|
| `recordedVideo` | `#3A6F9E` | `#6FA3D6` | `#7F95AC` |
| `motionVideo` | `#C0002F` | `#FF6B81` | `#FF7088` |
| `personVideo` | `#1B7A43` | `#5CCB8A` | `#6CC594` |
| `vehicleVideo` | `#7A3FB8` | `#C59BF2` | `#BFA0E8` |
| `analyticsVideo` | `#9A5800` | `#E8B04A` | `#E2B055` |

`client/test/design_test.dart` already checks that each one reads at 3:1 on the track and the page, and that each pair is at least 30 apart (CIE76). `StateColors.motion` stays blue for tile borders, Focus and maps, where red means an alarm.

Painter (`_TimelinePainter`, `playback.dart`):

- The track (`surfaceContainerHighest`) means not recorded. It has a faint diagonal hatch, so "nothing" is a pattern as well as a colour.
- Recorded video is blue, 10 px tall, centred in the 16 px bar.
- Motion is red, the full 16 px, over the blue. Height as well as colour tells them apart.
- People, vehicles and other analytics are drawn the full 16 px in their own colour, over motion where they overlap. When a band is at least 14 px wide, it shows its icon.
- Activity with no recording under it is a 2 px outline in its colour, not filled.
- Alarms that need acknowledging become markers under the bar, in their priority colour and shape (`client/lib/ui/priority.dart`), with a thin line for how long they lasted. A red fill on the bar then always means motion.
- Bookmarks keep their flags.
- The playhead becomes `onSurface`, 2 px, with a small triangle on the ruler. It is no longer red.
- Height grows from 54 to 64 px if the markers need it.

Key under the bar (replaces the key in `playback.dart`, about 750-777). The live strip gets the same key behind a "Key" button with an info icon. Each entry has its swatch, an icon and a word:

- Blue + videocam: "Recorded before and after motion" for cameras that record on motion or detections; "Recorded, no motion" for cameras that record all the time.
- Red + directions_run: "Motion".
- Green + person: "Person".
- Violet + directions_car: "Vehicle".
- Amber + category: "Other analytics". Its tooltip lists objects, line crossing, loitering and crowds.
- Hatched + videocam_off: "Not recorded".
- Outline: "Activity, not recorded" (only when there is some).
- Priority shape + notifications: "Alarm".
- Flag + bookmark: "Bookmark".

Chips to show or hide Motion, People, Vehicles, Other analytics and Alarms. The choice is kept on the device.

Notes under the key, when they apply:

- For event cameras: "Keeps 10 s before and 30 s after each event, in whole minutes." The numbers come from the camera's settings.
- `motion_source` is `none`: "This camera reports no motion. Turn on motion detection in Camera settings > Motion and AI." Admins get a button that opens it.
- `history_from` is set: "Motion is kept for 30 days. Older video shows in blue only."
- `truncated`: "Busy period. Zoom in to see each motion period."

Tooltip on hover or long press:

- "Motion 14:02:10 to 14:02:45 (35 s)"
- "Person 14:02:12 to 14:02:30"
- "Recorded before motion 14:02:00 to 14:02:10"
- "Not recorded 13:20 to 14:01"

Screen readers hear: "Recordings timeline, 15 December. Recorded 6 h 12 min. 42 motion periods. 9 people, 3 vehicles, 2 other analytics. 2 alarms. 1 bookmark."

Tests: a painter widget test finds red over blue and the key's words and icons. At 200% text size, the key wraps without overflow. The playhead is not drawn in the alarm or motion colour.

#### B1.5 Previous and next motion

App:

- "Previous motion" and "Next motion" buttons (skip_previous and skip_next, with tooltips) beside back and forward 30 s.
- Ctrl+Left and Ctrl+Right when the player has focus.
- They jump to the start of the previous or next activity band, minus the camera's pre-event seconds, but not before its recording starts.
- A small menu chooses what counts: "Any activity", "Motion", "People" or "Vehicles".
- When there is none: "No more motion on this day."

Tests: jumps land on the right times; the message shows at the end of the day.

#### B1.6 Documents

Update `client/README.md` (line 37), `README.md` (line 57), `docs/product/ui-ux-blueprint.md` sections 4.6 and 6.10.4, and `docs/product/feature-catalog.md` (about 208). Say: on timelines, motion is red and recorded video is blue, as at this site, with analytics in their own colours. On tiles, motion stays blue and alarms red.

---

### Batch 2. Live tiles that move, grow and show recording state

**Goal.** Tiles behave as they do in ACC. Layout changes glide and keep video playing. A tile can be enlarged in place and restored. Tiles can be dragged to swap. Each tile shows its recording state.

#### B2.1 Layout changes that glide and keep cameras (LV-02)

App:

- `LayoutGrid` (`live.dart` about 1351) uses `AnimatedPositioned`, 200 ms, easeInOut.
- Each cell is keyed by what it shows (`ValueKey('cell-camera-$id')` or the panel id), so its video is kept when it moves.
- `_AdaptiveVideo` keeps its current stream until the move ends, then changes stream if the new size needs it.
- `Views.setLayout` (`views.dart`) fills the new layout's tiles in order with what the view showed, skipping empty tiles. When there is more content than tiles, it says "3 cameras didn't fit and were taken off the view." with Undo.

Server: none.

Tests: `views_test.dart` checks order, skipped empty tiles and Undo. A widget test checks that a camera's video widget is the same element after a layout change, and that reduced motion makes it instant.

#### B2.2 Maximise and restore in place (LV-08, TM-06)

App:

- `Views.maximised` holds a cell or null. It isn't saved. It clears when the view or layout changes.
- `ViewGrid` grows that cell to fill the grid (220 ms). The other tiles stay underneath, behind a 60% black veil. Tapping the veil restores.
- A `GlobalKey` per cell keeps the same live video, and a map keeps its zoom and position.
- Hover buttons: "Maximise" (open_in_full) and "Restore" (close_fullscreen). Map, web page and button panels get the same in their header.
- Double-click on a tile maximises or restores, as in ACC. "Open full size" stays in the menu and on Enter.
- Z toggles maximise on the selected tile. Escape restores.
- Screen-reader actions "Maximise tile" and "Restore tile".
- After it grows, the tile moves to the main stream. After restore, it goes back.
- Works in F11 full screen.

Tests: maximise then restore keeps the same video element. Tapping the veil restores. A map keeps its zoom. Escape and Z work. Reduced motion is instant.

#### B2.3 Drag to move or swap tiles (LV-10)

App:

- `Views.swap(a, b)` swaps cameras, tours and panels between two cells. Armed state and a waiting alarm stay with the cell's position.
- Each `_Cell` is a `Draggable<TileDrag>`. With a mouse, drag from anywhere except the buttons. On touch, long-press for 400 ms. The drag shows a half-size copy of the tile, with a shadow and the name.
- A tile's `DragTarget<Object>` places a camera from the list, or swaps with a dragged tile. On an empty tile, it moves.
- While over a tile: a 20% primary fill, a 3 px border, and "Swap with Car park" or "Move here".
- Tiles glide after the drop (B2.1).
- Ctrl+Shift+arrow swaps the selected tile with its neighbour (`TileLayout.beside`). The tile menu has "Move to tile…". Screen-reader actions are "Move left", "Move right", "Move up" and "Move down".
- A message, "Swapped Car park and Gate.", with Undo.

Tests: swap and Undo in `views_test.dart`; a drag widget test; the keyboard swap; armed state stays with the cell.

#### B2.4 One-click tile buttons and Undo (LV-04, LV-09)

Server:

- `POST /api/v1/cameras/{id}/pictures` `{"at": "<RFC 3339>"}`, for viewers, with the same camera limits. It writes the audit entry `video.picture` and answers 204. It sends no picture.

App:

- Hover buttons at the top right, in order: Trigger action (as now), "Save picture" (photo_camera), "Maximise" (B2.2), "Take off this view" (close). Each has a tooltip.
- Save picture takes the frame on screen from the player. If it can't, it uses `GET /api/v1/cameras/{id}/snapshot`. It stamps "Car park · 15/12/2026 15:11:52 · lee" along the bottom, keeps privacy zones covered, and saves a PNG through `client/lib/ui/file_dialogs.dart`. A "Copy picture" choice is in the tile menu. It calls the audit route.
- Take off this view: one click, or Delete on the selected tile. A message, "Took Car park off the view.", with Undo.
- A small mic mark at the bottom right, always shown when the camera has sound, with the tooltip "This camera has sound".

Tests: buttons and Undo; Delete key; the stamp's text; the audit route test on the server (limits, 204, audit row).

#### B2.5 Whole picture in tiles (LV-03)

App:

- A device setting in Settings > Live video: "Live tiles: Show the whole picture (black bars)" (default) or "Fill the tile (crop the edges)".
- A tile menu choice, "Fill this tile" or "Show the whole picture", saved in `CameraView` as a set of filled cells.
- `_Cell` passes `cover: fill`, and `_AdaptiveVideo` passes `full: !fill`. Outlines, privacy and PTZ overlays already follow `cover`.

Tests: the default shows the whole picture; the tile choice is kept; privacy zones line up in both.

#### B2.6 Recording dot: red, blue, white (LV-05)

App (no server change):

- `Board` works out `CameraTile.videoState` from the camera's record mode, the recording flag, recording windows, and the activity it hears. It keeps the last activity end per camera, and rebuilds at end plus `post_event_seconds`. This ignores event preferences, because it is a state, not an alert.
- States, each a shape, an icon and a word:
  - Motion: a red filled dot (`motionVideo`), "Motion". An activity that keeps video is going on. Plain motion counts unless the camera records on detections only.
  - Recording: a blue filled dot (`recordedVideo`), "Recording". The camera records all the time, by hand or by a rule, or motion ended less than `post_event_seconds` ago.
  - Standby: a white ring, "Standby", with the tooltip "Records when there is motion". An event camera with nothing recent.
  - Not recording: a grey stop icon, "Not recording". Recording is off or outside its schedule.
  - Offline: as now.
- It replaces the Rec mark. Tiles 260 px wide or more show the dot and the word. Smaller tiles show the dot, with a tooltip and the screen-reader label "Car park: Motion".
- The camera list row uses the same word.

Tests in `board_test.dart`: motion, then recording during the post-event time, then standby; detections-only mode ignores plain motion; the word shows at 260 px.

#### B2.7 Tree follows the selected tile; on-screen marks (LV-11, TM-03)

App:

- `CameraList` gets the selected camera id and the set of cameras in the open view.
- Cameras in the view: bold name, and "On screen" with a visibility icon in the subtitle ("Online · Recording · On screen").
- The selected tile's camera: `ListTile.selected` with a 3 px accent bar. The list scrolls to it when the selection changes from the grid.
- Screen readers hear "Front door, Online, on screen in tile 3".

Tests: bold and words for cameras in view; the list scrolls to the selection.

#### B2.8 Offline since (LV-06)

App: under the offline icon, "Offline since 14:02". `Board` keeps the time of the last `camera.offline` event, or the health problem's `since`.

Tests: the time shows, and goes when the camera comes back.

---

### Batch 3. Focus of Attention and live events

**Goal.** Focus and the Event monitor work as the user described. Each event has a picture, and the newest is at the top. Alarms stay on top until acknowledged. Alarms can be acknowledged automatically. Clicking a picture plays a 30-second replay.

#### B3.1 Event pictures on the server (EV-02)

Server:

- New table `alarm_pictures (alarm_id INTEGER PRIMARY KEY REFERENCES alarms(id) ON DELETE CASCADE, taken_at INTEGER NOT NULL, width INTEGER, height INTEGER, jpeg BLOB NOT NULL)`. Pruned with event history (`server/internal/store/history.go`). Kept while the alarm is in an incident.
- Taken when an alarm starts. When the server's analytics watch the camera, use the frame they already have; it is decoded and has privacy zones covered (`server/internal/analytics/engine.go`). Otherwise, take the ONVIF snapshot and cover privacy zones as `server/internal/api/snapshot.go` does.
- Scaled to 320 px wide, JPEG quality 70 (about 15 KB). At most one new picture per camera every 5 s; an event inside that time points at the last one. At most 4 snapshots at once, each given up after 3 s.
- A setting in Alarm handling, "Save a picture with each event", on by default.
- `GET /api/v1/alarms/{id}/picture`, for viewers, with the same camera limits as `GET /api/v1/alarms/{id}`. 404 when there is none. `Cache-Control: private, max-age=86400`.
- The alarm JSON gains `has_picture`. A new event, `alarm.picture {id}`, when the picture arrives after `alarm.started`.

Tests: store (save, prune with the alarm, kept in an incident); the watcher (one per 5 s per camera, 4 at once, time-out); the route (limits give 404, cache header); the event is sent.

#### B3.2 Event feed: pictures, newest first, alarms on top (EV-01, EV-02, EV-05)

App:

- One `EventFeed` widget, used by Focus's side panel (`focus.dart` `_AttentionList`) and the Event monitor (`event_dock.dart`).
- Order:
  1. "Alarms to acknowledge": every waiting alarm the user chose to see, newest first. A new alarm comes in at the top. It stays until acknowledged.
  2. "Events": everything else the user chose to see, newest first, as it arrives. An acknowledged alarm moves here, at its time.
- The Event monitor's "Waiting" filter stays. The Alarms page queue keeps its priority order.
- Each card: a 16:9 picture on black, 160x90 in Focus and 96x54 in the Event monitor. 4:3 pictures get side bars. Turned as the camera is (`client/lib/ui/turned_picture.dart`). While loading, the kind's icon on black. With no picture, "No picture".
- Caption: the priority stripe and the kind's icon, the kind in bold ("Motion"), the camera name, and the time with seconds ("18:03:33").
- New events slide in at the top (150 ms). If the user has scrolled down, the list doesn't jump; a "3 new events" button appears at the top.
- A "Pictures" switch in the header. Off when Data saver is on.
- When motion is "Log only" for this user, a one-line note: "Motion is logged only, so it doesn't show here." with a "Show motion" button that opens Events I see with Motion set to Show.
- `Board` keeps up to 500 recent events. "Load older" pages `GET /api/v1/alarms` with `before_id`.
- Screen readers hear "Motion, Gatehouse Entrance, 18:03:33. Play 30-second replay."

Tests: a new alarm goes on top; an event goes under the alarms; acknowledging moves an alarm down; the "new events" button; Data saver hides pictures; the screen-reader label.

#### B3.3 Click a picture for a 30-second replay (EV-07)

App:

- Clicking a picture, or pressing Enter on it, opens a replay in place: a dialog on a desktop, a sheet on a phone.
- It plays the camera from 10 s before the event for 30 s. It uses `clipUrl` with a start and length (`client/lib/api/client.dart`) through `PlaybackProxy` (`client/lib/video/playback_proxy.dart`). Privacy zones and the camera's turn apply as in playback.
- Controls: Play and Pause, a 30-second strip with the event marked (Batch 1 colours), "Open in recordings" (the full player at that time), "Add to incident", "Acknowledge" (for alarms) and "Close" (Escape).
- If the time wasn't recorded: "This event wasn't recorded." with the picture.
- The same replay opens from Alarms page rows and from the Focus preview.

Tests: a tap opens a replay starting 10 s before, 30 s long; the not-recorded message; Escape closes.

#### B3.4 Acknowledge automatically (EV-06)

Server:

- `AlarmSettings` gains `auto_acknowledge`: a list of `{"kind": "...", "source": "..."}`. An empty source means every alarm of that kind. A source names one analytics rule or input, such as "Driveway Boundary Path Activity". At most 100 entries. Activity kinds are refused, because they never wait.
- In the one place alarms are started (`store.StartAlarmPriority`), a matching alarm is stored already acknowledged, by "auto", with the note "Acknowledged automatically (Alarm handling)".
- `alarm.started` carries the acknowledged fields. Rules on `alarm.started` still run. Escalation never starts.
- `PUT /api/v1/alarm-settings` keeps the stored list when the field is absent, so an older app's save doesn't clear it.
- The settings change is audited as now.

App, Settings > Alarm handling (`client/lib/screens/alarm_settings.dart`):

- A section, "Acknowledge automatically". Copy: "Alarms of these kinds are acknowledged as soon as they start. They still show in the event list and run their rules, but they don't wait for anyone, sound or pop up."
- A list of kinds, each with its icon, word and a switch, and an optional "Only from" field that suggests source names seen.
- Turning it on for a high or critical kind shows a warning icon and "Critical alarms acknowledged automatically are never escalated."
- In the feed, such alarms show under Events with a done_all icon and "Acknowledged automatically".

Tests: server (a matching kind is acknowledged on insert; the source filter; activity kinds refused; a save without the field keeps it; no escalation). App (the settings round trip; the feed caption).

#### B3.5 Focus overview: compact view, afterglow, last event (EV-01)

App:

- A "Cards | Compact" switch in the Focus toolbar, kept on the device. Compact cells are at least 48x40 px, with the state icon and the name on up to two lines. They shrink to fit, so 100 cameras fit a 1920x1080 window. Arrow keys move, Enter opens, Space previews.
- Afterglow: `Board` keeps the last activity per camera (kind and time, single moments included). A camera stays "Activity" for 10 s after the event ends, with a fading outline and "Activity ended". With reduced motion, a still outline for 10 s.
- The preview caption reads, for example, "Motion · 18:03:33" under the name, with its icon.
- Headings and tooltips show the full path from `CameraGroup.label` in `client/lib/state/groups.dart` ("Athlone House › Gatehouse › Gatehouse Entrance").
- `client/README.md` line 13: "honeycomb" becomes "a grid of camera cards".

Tests: 100 cameras fit without scrolling at 1920x1080; the afterglow ends after 10 s (fake clock); the path shows.

#### B3.6 Events I see: search, and hide cameras not heard (EV-03)

App:

- `_CameraScope` (`client/lib/screens/event_prefs.dart`) gets a search field, "Find a camera or group". Group chips show "(12 of 14)". "Select all" and "Clear" act on what the search shows.
- Focus toolbar chip: "Only cameras I hear from". It is on by default when the scope isn't every camera. A line under it: "28 cameras hidden by Events I see", with "Show all".

Server: none.

Tests: search filters chips; the counts; Focus hides and shows cameras.

#### B3.7 Mine and Others have (EV-04)

App:

- Chips in the Alarms queue, each with an icon, a word and a count: "All", "Mine" (claimed by or forwarded to me), "Others have", "Nobody has". History gets "Mine".
- Empty states: "None of yours. Alarms you take with “I'm on it”, or that are forwarded to you, appear here." and "Nobody else has an alarm."
- The queue's "Only mine" button changes event preferences, not ownership. Rename it "Only events I chose".

Server (for History paging): `GET /api/v1/alarms?claimed=me|others|none` in `server/internal/api/events.go`.

Tests: each chip's filter and count; the server filter with a limited user.

---

### Batch 4. Several recording disks

**Goal.** An admin can add another disk to extend recording storage.

#### B4.1 Multi-disk recording

Build it to the separate multi-disk recording design, which is being built now. It is not designed again here.

What done looks like, for this comparison:

- An admin adds a second recordings disk from Settings, without stopping recording.
- New recordings use the added space.
- Playback, export, the timeline (Batch 1), event pictures and thumbnail search find video on every disk.
- Retention and the storage guard work across all disks.
- System health shows each disk's space and raises a problem when a disk drops out.

Tests: as set out in that design.

---

### Batch 5. Playback controls and zoom

**Goal.** Playback has ACC's controls: speed, frame step, a clock with milliseconds, zoom from a month to a second, and draggable clip handles.

#### B5.1 Speed, frame step, clock and keys (PB-01)

App:

- A "Speed" menu: ¼×, ½×, 1×, 2×, 4×, 8× and 16×, using `player.setRate`.
- "Previous frame" and "Next frame" while paused, using mpv's `frame-back-step` and `frame-step` through `NativePlayer.command`.
- "Previous recording" and "Next recording" jump over gaps.
- Clock: "15:11:52.052" over "Thursday 10 December 2026", in tabular figures, with the server's time zone. Add `clockMs()` to `client/lib/state/timeline.dart`.
- Keys: Space plays or pauses. Left and Right move 5 s. Shift+Left and Shift+Right move one frame. Ctrl+Left and Ctrl+Right jump to motion (Batch 1). Up and Down change speed.
- Add these to the Keyboard shortcuts page.

Tests: speed choices; frame step only while paused; the clock text; the keys.

#### B5.2 Zoom from a month to a second (PB-03)

App:

- `TimelineView(from, to)` replaces `TimelineZoom`. Any span from 10 s to 31 days.
- Ticks adapt: 1 s, 5 s, 10 s, 30 s, 1, 5, 10 and 30 min, 1, 3, 6 and 12 h, 1 day, 7 days. Labels change form ("ss", "HH:MM", "Thu 10").
- The wheel zooms around the pointer. Drag or Ctrl+wheel pans. Pinch zooms on touch. The + and − keys zoom. Buttons: "24 h", "6 h", "1 h", "10 min" and "1 min".
- A date header above the ruler ("Thursday 10 December 2026") changes as you pan past midnight.
- Loads recorded spans and activity for the visible window, 300 ms after the user stops. Activity is read in 7-day pieces.
- The future is hatched grey ("Not recorded yet"). Time before the oldest recording kept is hatched grey ("Before the oldest recording kept").
- Opening playback from a search fits the timeline to its range.
- Screen readers treat it as a slider: "Playback position, 15:11:52, Thursday 10 December 2026". Page Up and Page Down move one tick.

Tests: tick choice at each zoom; wheel zoom keeps the time under the pointer; loading across midnight; shading.

#### B5.3 Clip handles, dimming and bookmark highlight (PB-04)

App:

- Clip start and end become two flags on the ruler that can be dragged. Each is a slider for screen readers ("Clip start, 14:02:31"). The arrow keys move them 1 s. "[" and "]" set them at the playhead.
- Outside the clip, the timeline dims to 50%.
- A bookmark picked in the Bookmarks sheet is drawn larger, with a focus ring and its note as a tooltip.
- The painter takes an optional list of lettered pins, for thumbnail search (Batch 11).

Tests: dragging and keys move the handles; dimming; the highlighted bookmark.

#### B5.4 Open a result in a tile (PB-05)

App:

- "Open in tile" on search results and alarms puts the camera in the selected Live tile, in Recordings mode, at the exact time, with the timeline at 1 minute. While loading: "Security Office · Loading 02:51:56…".
- Search uses the shell's desktop actions, as alarms do (`shell.dart` about 1252-1261), so both behave the same on a desktop.

Tests: the tile opens at the exact time; search and alarms open the same way.

---

### Batch 6. Analytics setup

**Goal.** One place to set what counts as motion and detection, with ACC's threshold time, sensitivity, number of objects and timeout.

#### B6.1 Motion and object detection in one card (AN-01)

Server:

- `store.Analytics` gains `motion_seconds` (1 to 10; 0 means 2). `Motion.Start` becomes the seconds divided by the analytics interval, rounded up. The interval is a server option, at least 200 ms.
- It also gains `detect_sensitivity` (1 to 10; 0 keeps today's 0.45). It maps to a confidence floor from 0.70 (1) to 0.30 (10), with 5 at 0.45.
- The detector drops everything under its minimum score before the engine sees it (`server/internal/detect/yolox.go` about 180-185). So lower the shared detector's minimum to 0.30, and apply each camera's floor after detection to every user: object events, rule followers, the search index and live outlines (`engine.go` about 262-296). Cameras left at 0 behave exactly as today.
- `PATCH /api/v1/cameras/{id}` keeps stored analytics fields that are absent from the request.

App, Camera settings > Motion and AI:

- The first card, "Motion and object detection": the camera picture with its zones (tap to edit), "Look for" chips, "Motion sensitivity", and a new "Detection sensitivity" with the help "Higher finds more people and vehicles, and more false events."
- "Movement must last": 1, 2, 3, 5 or 10 seconds, with the help "Shorter catches more. Longer ignores flicker and rain."
- A read-only line: "Keeps 10 s before and 30 s after each event. Shown in blue either side of red on the timeline." with "Change", which opens the Recording tab.
- The zone editor (`client/lib/ui/zones.dart`) zooms: "Zoom in", "Zoom out" and "Fit" buttons with tooltips.

Tests: the floor applies on every path; 0 changes nothing; start frames follow the interval; a save without the fields keeps them; the widgets.

#### B6.2 Rule editor: objects, time, timeout, on or off (AN-04)

Server (`AnalyticsRule`):

- Area intrusion uses the existing `seconds` as "must be in the area for" (0 is at once; up to 3,600) and `count` as the number of objects (0 is 1). No new fields for these.
- New fields: `off` (bool); `timeout_seconds` (0 is until the area is clear; 10 to 86,400; the event ends then and starts again only after the area clears); `sensitivity` (0 is the camera's; 1 to 10 per rule, as in B6.1).
- Absent fields are kept on save, so an older app can't switch a rule back on.
- The engine skips rules that are off, applies the rule's floor, and holds the timeout.

App (`AnalyticsRuleDialog` in `client/lib/screens/analytics_rules.dart`):

- An "On" switch at the top.
- The activity reads "Objects in area (area intrusion)". The "What" chips always show.
- "Sensitivity", 1 to 10, with "Use the camera's setting".
- "Number of objects": 1, 2, 3, 5, 10 or more.
- "Must be in the area for": 0, 1, 2, 3, 5, 10 or 30 s, or 1 min. Loitering also gets values under 5 s.
- "End the event after": "When the area is clear", 30 s, 1, 2, 5 or 10 min, or 1 hour.
- The name field suggests rule names from other cameras.
- A live summary: "Raises “Gate day activity” when 1 or more people are in the area for 2 s. Ends after 2 minutes."

Tests: intrusion with a count and a time; timeout; off; floors; fields kept; the summary text.

#### B6.3 Rule list: on or off, picture, detail, camera's own events (AN-03)

Server:

- `GET /api/v1/alarms/names?camera=&after=&before=` returns the distinct `{kind, source, camera_ids, count}`, limited to cameras the user may see. Batch 10 uses it too.
- Rule triggers get `source_names`, matched against an alarm's source for `alarm.started`. Then Rules, which already have a weekly schedule, can act on "Day activity" only by day.

App:

- Each row: a 96x54 picture of the camera with the area or line drawn; the name; "Person · Objects in area · 2 s · 1 or more · ends after 2 min"; a switch with "On" or "Off"; a menu with Edit, "Duplicate" and Remove.
- Empty state: "No analytics events yet. Add one to raise an event when a person or vehicle enters an area, crosses a line or stays too long."
- "Events from the camera itself": the sources this camera sent in the last 30 days, each with its icon and count, and the note "Set up on the camera. Amax receives these events."
- The Rules editor offers "Only from" source names for alarm triggers.

Tests: the names route (limits, counts); source-name matching in rules; the list row.

#### B6.4 Pixel motion: live level, threshold, areas to ignore (AN-02)

Server:

- `Motion` keeps `Level` (the share of zone cells that changed in the last frame) and `Need` (the share the settings ask for). Live frames (`GET /api/v1/analytics/live`) gain `motion {level, need, active}`.
- `POST /api/v1/cameras/{id}/motion/preview` (admin) with draft settings runs a temporary detector on snapshots for up to 2 minutes, one per camera. `GET` on the same path returns `{level, need, active, box}`.
- `Analytics.threshold` (1 to 10; 0 follows sensitivity) sets the area share apart from the change per spot.
- Areas to ignore go in a separate list, `ignore_zones`, not a flag on a zone. Older code then drops them rather than treating them as areas to watch. "No zones to watch" means the whole picture, on the server and in the app.

App:

- A "Motion now" meter on a log scale, with a tick labelled "Enough change from here", and an icon and word: "Still", "Changing" (enough changes, but movement has not lasted long enough yet) or "Motion" (the server's `active`: the settings would call it motion now). Text: "Motion now: 0.4% of the zones changed. Needs 0.8%." It updates once a second while the tab is open.
- Two sliders: "Sensitivity: how much a spot must change" and "Threshold: how much of the zones must change".
- Zone tools: "Whole picture", "Clear all" and "Add area to ignore". Ignored areas are hatched and labelled "Ignored".
- "Restore defaults", after a confirm.

Tests: level and need; preview runs one per camera and stops; ignore zones in the mask; older JSON without `ignore_zones`.

---

### Batch 7. Logs, devices and connections

**Goal.** Admins can search what happened to servers and devices, manage devices in a table, and see who is signed in.

#### B7.1 Site logs (AD-06)

Server:

- New table `system_events (id, at, type, severity, source_kind, source_id, source_name, code, message, data)`. `type` is server, device, user or access. `severity` is info, warning or error. Indexes on `(at)` and `(source_kind, source_id, at)`.
- A subscriber on the event bus writes `camera.online`, `camera.offline`, `recording.started`, `recording.stopped`, `storage.pruned`, `health.problem` (warning or error), `health.resolved` (info), `server.started`, `server.stopping`, `mail.failed` and access system connect and disconnect.
- Audit entries are included as type user by a joined query, not copied.
- Pruned with event history.
- Not in settings backups. A restore keeps the server's own events, as it keeps the audit log (pre-release review: a restore used to put back the backup's events and drop those since).
- `GET /api/v1/logs?types=&severities=&sources=camera:3,access_system:2&from=&to=&q=&before_id=&limit=` and `GET /api/v1/logs.csv`. Admins see all. Operators see device events for their cameras.

App, Settings > Logs (the Audit log moves under it):

- Filters: "Show" (Server, Cameras and devices, Users, Access control); "Severity", each with an icon and a word ("Information", "Warning", "Error"); "Sources", a searchable tree; "When" (Last hour, Today, Last 7 days, Custom with From, To and Duration).
- A results table: Time, Severity, Type, Source, Message. "Load older" and "Download CSV".
- A camera row has "Open recording at this time".

Tests: events are written; each filter; limits for operators; CSV; pruning.

#### B7.2 Devices table, Add and Remove (CS-01)

Server:

- Keep each camera's MAC, HTTPS state and ports in the store. Fill them when a camera is added or replaced, and refresh them hourly, so opening the page makes no camera calls.
- `GET /api/v1/devices` (admin): every camera with status, mac, secure, firmware, model, kind, replaced_at and checked_at, in one query.
- Results from finding cameras gain `added` and `camera_id`.
- `POST /api/v1/devices/initialise {address, username, password}` sets the first user on a factory-new ONVIF device, then adds it.

App, Setup > Devices:

- On wide screens, a sortable table: Name, Address, Model, MAC, Status, Security. Status is an icon and a word ("Connected", "Not present", "Not checked"). Security is "Encrypted (HTTPS)" with a padlock, or "Not encrypted (HTTP)" with an open padlock.
- A "Server" choice, "All servers" by default when signed in to several as admin, with a heading per server.
- Found devices get "Add…", which opens Add a camera filled in. Add a camera hides cameras already added.
- "Remove from Amax…", with the password asked again. Copy: "Remove Front Door? Its recordings stay until they expire. You can add it again later."
- "Replaced on 3 Dec 2026" when there is a date.

Tests: the route (one query, admin only); found devices marked added; first user set; the table sorts.

#### B7.3 Signed in now (AD-07)

Server:

- `sessions` gains `public_id`, `ip`, `client` and `device`. The app sends `X-Amax-Client` ("Amax app 0.20; Windows") and the computer's name at sign-in. API tokens record "API".
- `GET /api/v1/sessions` (admin): user, client, device, IP, signed in at, last used, live streams, and whether it is this one.
- `DELETE /api/v1/sessions/{id}` and `POST /api/v1/sessions/end {ids}` or `{all_but_me: true}`. Both ask for the password again, are audited as `sessions.end`, and close live video at once.
- Events `session.started` and `session.ended`.

App, Settings > Users > "Signed in now":

- A table: User, Client (icon and word, such as "App on Windows" or "API"), Computer, Address, Signed in for ("2 days 4 h"), Last used ("3 min ago"), Watching ("2 cameras").
- Tick rows, then "Sign out" ("Sign out 2 connections? They must sign in again."), or "Sign everyone else out". Your own row reads "(this app)" and can't be ticked.

Tests: the routes (admin, step-up, audit, video closed); the table and its actions.

#### B7.4 Site servers list (AD-04, stage 1)

App:

- The Servers screen becomes "Site servers". Each row: name, address, version, cameras online out of all, and status as an icon and a word ("Working", "2 warnings", "1 critical", "Not answering", "Signed out"), from `GET /api/v1/health/overview`. Polled every 30 s.
- Selecting a row opens that server's System health.
- The top-bar health pill adds up all servers ("2 servers · 1 warning").

Server: none.

Tests: the rows and statuses with fake servers; the pill's total.

---

### Batch 8. Main menu, tabs and app settings

**Goal.** Every function can be found in one menu, pages keep their state, and the app has a settings window.

#### B8.1 Main menu and About (CL-01)

App:

- A "Menu" button left of the logo opens a drawer over the content. Escape or a click outside closes it.
- Groups, each item an icon and a word, with the open page marked "Open now":
  - View: Live, Focus, Alarms ("3 waiting"), Incidents, Maps, Doors, Open view in new window.
  - Search: Events, People and vehicles, Data, Bookmarks. Each opens Search in that mode (`SearchPage(initialMode:)`).
  - Export: Export a clip, Check an exported clip.
  - Manage (by role): System health, Reports, Server settings, Logs, Server log, Signed in now, Site servers.
  - Help: Keyboard shortcuts, and "About Amax VMS" (app and server versions, and licences through `showLicensePage`).
- On phones, the More sheet gets the same groups. The drawer's items are added to the command palette.

Tests: the drawer opens and closes; each item opens its page; About shows both versions.

#### B8.2 Resizable camera list (TM-01)

App:

- An 8 px splitter between the list and the tiles, with a resize cursor and the tooltip "Drag to resize the camera list". For screen readers it is a slider, "Camera list width, 256 pixels". Arrow keys change it by 16 px. Double-click resets it.
- Width between 200 px and the smaller of 480 px and 40% of the window. Saved on the device.
- When hidden, a 28 px strip stays at the edge with a "Show camera list" button and "Cameras" written upwards.
- While dragging, tiles keep their stream until the pointer has rested for 1 s.

Tests: drag and keys change the width; it is kept; the strip shows when hidden.

#### B8.3 Pages keep their state; admin pages as tabs (CL-02)

App:

- Each page opened is kept alive, as Live is (`Offstage`, `TickerMode` and `ExcludeFocus` in `shell.dart`). Going back restores the query, filters, results and scroll. A hidden page makes no requests and plays nothing: a recording or clip left playing in a hidden tab (or in Live's review) pauses and plays on when it shows again (`PauseWhenHidden` in `video/seen.dart`, as media_kit's player is not a ticker), and analytics outlines stop being asked for.
- System health, Reports and Server settings open as closable tabs after the fixed ones, with an icon, the name and an X ("Close System health"). Ctrl+W closes the open one. On phones they stay as pages.
- On desktops, "Open in new window" for Alarms, Search and System health, reusing `client/lib/windows/monitors.dart`. The Alarms window has the queue's keys, as the main window does (`AlarmKeys`).

Tests: Search keeps its results after Live and back; closing a tab returns to the page before.

#### B8.4 App settings window (CL-04)

App: "App settings (this computer)" in the account menu, the main menu and the palette. Tabs, each setting saved on the device:

- General: "Open at start" (Live, or the page I was on); "Remember window size and position" (main window, using `window_manager`); "Start in full screen"; "Seconds per camera for new tours" (3 to 600, default 10); "Tell me about new servers on this network" (B8.5).
- Video: video engine and Save data (moved here); "Most live video at once": Automatic, Small streams only, or up to 4, 8 or 20 Mbit/s. Over the cap, tiles play their small stream and show a speed icon with "Small stream: bandwidth limit".
- Display: theme and analytics outlines (moved here).
- Notifications: "Show desktop notifications when Amax VMS is minimised or behind other windows" (on), for events set to Sound or Pop up, through `flutter_local_notifications`. Each notice has the camera, event and time, and an "Open" action. Also "Play the alert sound". None while the user works in one of the app's extra windows, the main window minimised or not. The notices shown are taken away (`cancelAll`) when the shell goes: Log out, or the sign-in ends.
- Security: change password, two-factor, sign out everywhere else (moved here).
- Language shows "English (UK)", disabled, with "More languages later". Automatic sign-in is left out on purpose: passwords are never stored.

Tests: each setting is kept; the bandwidth cap picks small streams; a notice is sent when the window is in the background.

#### B8.5 Notice of new servers, and server search (CL-03)

App:

- While signed in, look for servers once an hour, and every 5 minutes while Site servers is open. A server not in the list brings up "Found a new server on this network: Depot (192.168.1.20)" with "Add". As built: servers found together share one notice ("Found 3 new servers on this network."), a look takes at most 10, and the notice is a quiet one (`AppMessenger`): it waits while another message shows and makes way at once for any message, so an alarm's message never waits behind it.
- A "Search servers" box above the list when there are more than 8.

Server: none (the network finder already answers).

Tests: a new server brings the message once; the search filters.

---

### Batch 9. Recorded mode for the whole view

**Goal.** Switching a view to Recorded plays every tile together, from where the user left off, with one timeline row per camera.

#### B9.1 Shared playback state (LV-01)

App:

- `Views` gets a playback state for the open view: time, playing or not, and speed. `CameraView.lastPlayback` is kept, so going back to Recorded resumes where the user stopped. A "Go to now" button.
- A `PlaybackClock` (`ChangeNotifier`) drives every tile. It follows the selected tile's player and moves any tile more than 0.5 s out.
- The view bar's switch reads "Live" (videocam) and "Recorded" (history). "Back to live" returns.

Tests: the clock keeps tiles within 0.5 s; resume from the last position; "Go to now".

#### B9.2 Recorded tiles and a row per camera (LV-01, PB-01)

App:

- In Recorded, each camera tile plays its recording through `PlaybackProxy`. Up to 16 tiles play at once. Past that, tiles show the frame at the playhead and the selected one plays.
- Each tile shows "15/12/2026 15:11:52" at the top left, in tabular figures.
- The bottom panel has one row per camera tile, named on the left, each drawn with Batch 1's colours and its own previous and next motion buttons. Shared controls below: Play, Pause, back and forward 30 s, speed, zoom and day. A grip, "Resize timeline", resizes the panel.
- This replaces the RecordingStrip under the player in review mode, so the camera isn't shown on two timelines.
- Screen readers hear each row, such as "Car park: 12 motion periods".
- Status line: "Playing 9 cameras from 15:11:52".

Server: none (activity and the media server's list exist).

Tests: rows match tiles; per-row jumps; 16-tile limit; the strip is gone in review.

#### B9.3 Search menu in the view bar (LV-01)

App: in Recorded, a "Search" menu after the switch: "Motion in this view…", "People and vehicles…" and "Alarms…". Each opens Search filtered to the view's cameras and the visible time.

Tests: each choice opens Search with the right cameras and time.

---

### Batch 10. Search form, alarms, bookmarks and appearance

**Goal.** One search form for every mode, with ticked cameras and an exact time range, and ACC's bookmark and alarm searches.

#### B10.1 Shared search form (SR-01)

Server: `cameras=1,2,3` (up to 500) on `GET /api/v1/alarms`, `/bookmarks`, `/objects` and `/data`, beside `camera`. It is checked against the user's limits in the store, with the same `json_each` pattern.

App, `client/lib/ui/search_scope.dart`, used by every mode:

- "Cameras: All (96)" opens "Cameras to search": "Find a camera", the group tree with three-state ticks, "Select all" and "Clear", and "12 cameras ticked". Search is disabled, with "Tick at least one camera", when none is ticked.
- "When": "Last hour", "24 hours", "7 days", "30 days" and "Custom…". Custom has From and To, each a date (DD/MM/YYYY with a calendar) and a time (HH:MM:SS.mmm). "Length" can be edited: it moves To, and editing To updates it. Error: "To must be after From."
- Playback and Live review get "Search near this time". It ticks that camera and sets 15 minutes either side, or the marked clip.
- Each mode keeps its own form and results when you switch modes.

Tests: the server's `cameras` limits; the form's Length sync; the pre-fill.

#### B10.2 Alarm search (SR-03)

Server: `source=a,b` (up to 50) on `GET /api/v1/alarms`, with `kind=` and `cameras=`. Uses `GET /api/v1/alarms/names` from B6.3.

App, Search > "Alarms":

- "Alarms to search": a "Find an alarm" box, then groups (Analytics rules, Detections, Inputs, Doors, Tampering). Each row has a tick, the kind's icon, the name, its cameras and a count: "Driveway Boundary Path Activity · Driveway · 41".
- A sortable table: Alarm (icon and word), Camera, Started, Length, Outcome, Notes, with Play and "Add to incident". "Save as CSV" (`client/lib/ui/csv_files.dart`).
- Empty state: "No “Driveway Boundary Path Activity” alarms between 14:00 and 15:00 on 10 Dec."

Tests: the source filter; the table and CSV.

#### B10.3 Bookmarks (SR-02)

Server:

- `bookmarks` gains `title` and `keep_video` (default 1). A new table, `bookmark_cameras (bookmark_id, camera_id)`. `camera_id` stays as the main camera for older apps; the JSON adds `cameras`.
- A user sees a bookmark if they may see any of its cameras, and only those cameras are listed.
- Kept video covers every camera of bookmarks with `keep_video` on.
- `PATCH /api/v1/bookmarks/{id}` `{title, note, start, end, cameras, keep_video}`, for the author or an admin. Changing someone else's, narrowing the time or letting video go asks for the password again. Audited as `bookmark.edit`. Event `bookmark.changed`.
- `POST /api/v1/bookmarks/delete {ids}` and `POST /api/v1/bookmarks/keep {ids, keep}`, answering per item.

App, Search > "Bookmarks":

- A list with ticks: Title, Start, Cameras, and a padlock with "Kept". A "Search bookmarks" box.
- A preview pane playing the bookmark, with a camera choice when it has several. Details: Title, Start, End, Length, Created by, Created on, Cameras, Description.
- Buttons: "Play in recordings", "Export clip" (one file per camera, up to 2 h), "Search for motion in this bookmark", "Edit bookmark", "Add to incident".
- A selection bar: "3 bookmarks selected", with "Keep video", "Let video go" (admins), "Export", "Remove" and "Clear selection". "Save list as CSV".
- The playback bookmark dialog gains a Title, and "Also bookmark the other cameras in this view".

Tests: edit rights and step-up; several cameras and limits; kept video; bulk answers; the panes.

#### B10.4 Describe dialog (SR-06)

App: "Describe…" beside the query in People and vehicles. "Describe who or what you're looking for", with Person or Vehicle.

- Person: "Top" and "Bottom" colour swatches (the 11 colours in `server/internal/analytics/colour.go`, each named); "Carrying" chips (Backpack, Handbag, Suitcase, Umbrella); "Hair" swatches, shown only when free-text search is on.
- Vehicle: "Type" chips (Car, Van or lorry, Bus, Motorbike, Bicycle) and "Colour" swatches.
- It writes the words into the query box, such as "person in red top and blue trousers with a backpack".
- "Search" is disabled with "Choose at least one thing to look for" until something is chosen.
- No gender or age, on purpose: the product does no face or biometric identification, and inferred sex and age are sensitive data under UK GDPR.

Tests: each choice writes the right words; the disabled state.

---

### Batch 11. Thumbnail and motion search

**Goal.** ACC's thumbnail drill-down and motion search in a drawn area.

#### B11.1 Thumbnail search with Step in and Step out (SR-05)

App only:

- New `client/lib/video/frame_grabber.dart` and `client/lib/screens/frame_search.dart`. Opened from Search > "Thumbnails" and from playback's "Search thumbnails" (the visible window or the marked clip).
- Times: 26 times spread evenly over recorded time only, so gaps are skipped. `evenTimes(spans, from, to, n)` in `timeline.dart`.
- Grabbing: 2 or 3 hidden players. For each time, open `clipUrl(t, 2 s)` through `PlaybackProxy`, wait for the first frame, then `screenshot('image/jpeg')`. Tiles fade in left to right. "Searching… 9 of 26" with "Stop". When done, "Search again" and "Change search". Frames are cached by camera and time.
- Each tile: a letter A to Z and "Sun 13 Dec 2026 02:51:56.151". Turned as the camera is, with privacy zones covered.
- Selected tile: a thick border and a tick. Hover raises the tile and grows its lettered pin on the timeline (B5.3).
- Toolbar: "Step in" (search again between the selected tile's neighbours), "Step out", a breadcrumb ("7 days › 33 min › 2 min 30 s › 11 s"), "Open in recordings", "Open in tile" (B5.4), "Bookmark", "Add to incident", and "Small", "Medium" and "Large".
- Keys: arrows move, Enter steps in, Backspace steps out, O opens.
- Screen readers hear "Thumbnail C, 02:51:56.151".

Server: none. Frames come through the media server with the user's own sign-in, so viewing stays audited.

Tests: `evenTimes` skips gaps; Step in narrows to the neighbours; Step out restores; the breadcrumb.

#### B11.2 Motion search in a drawn area (SR-04)

Server:

- `Motion.Feed` also returns a 32x18 mask of changed cells. When any changed, the engine appends the second and the mask (74 bytes) to `<recordings>/motion/cam<ID>/<YYYY-MM-DD-HH>.idx`. At most about 260 KB per camera-hour. Deleted with the camera's video.
- `GET /api/v1/cameras/{id}/motion?from=&to=&area=<polygon 0..1>&threshold=1..10&join=5` returns `{periods: [{start, end, peak}], whole_picture_until}`. Time with no index falls back to that camera's motion periods, for the whole picture, and says so.
- Tracked objects save a `path` of up to 24 foot points. `GET /api/v1/objects` gains `area`, `min_seconds`, `min_score` and `join`.

App, Search > "Motion", one camera:

- "Any movement" or "People and vehicles".
- A frame with an area editor reusing the zone painter: "Whole picture", "Draw area", "Clear".
- Any movement: "Sensitivity", "Join results less than 5 seconds apart", "Show where it moved" (a heat overlay).
- People and vehicles: Person and Vehicle chips, "Confidence" (50 to 95%), "At least 2 seconds in view", and "Each person or vehicle" or "Grouped by time".
- Results: a table (Start, Length, What with icon and word, Play) and a red strip on a timeline.
- Copy: "No movement in that area between 14:00 and 15:00." When part has no index: "Before 15 Dec 09:12 the server wasn't watching this camera, so only the camera's own motion events (whole picture) are searched."

Tests: index writing and size; area matching; join; fallback; object area filter.

---

### Batch 12. Site explorer, shared views and maps

**Goal.** One tree for the site, views shared from the server, and maps that work as ACC's do.

#### B12.1 Site explorer (TM-02, TM-03)

Server: cameras gain a `ptz` flag from ONVIF when added or refreshed, in `GET /api/v1/cameras`. Maps gain a `folder` field (`server/internal/store/maps.go`).

App: the camera list becomes "Site explorer".

- Each server is a root. Folders nest by splitting the group path on "/", and each level folds. Open or closed is kept on the device.
- Each folder lists sub-folders, then cameras, shared views (dashboard icon), maps (map icon) and web pages (globe icon). Cameras show their status word.
- PTZ cameras get the control_camera icon and "PTZ".
- The search box becomes "Find a camera, view or map" and shows each result's folder.
- On desktops, resting the pointer on a camera for 500 ms shows a 240x135 snapshot card with its name and status, refreshed every 2 s. "Preview" in the row menu does the same from the keyboard.
- Selecting a map puts it in the selected tile. Selecting a view opens it. Double-click opens full size.

Tests: nesting; mixed items; search across types; the preview delay.

#### B12.2 Shared views on the server (TM-04, LV-12)

Server:

- Table `views (id, name, folder, layout, owner, shared, version, updated_at)`. The layout is in `CameraView.toJson` form.
- `GET /api/v1/views` (shared views and the user's own). `POST` (operators save their own; admins share). `PUT /api/v1/views/{id}` with the version; a stale version gets 409, "Someone else changed this view. Reload it to see their changes." `DELETE` by the owner or an admin. `POST /api/v1/views/{id}/send {user | window}`.
- Audited as `view.create`, `view.update`, `view.delete` and `view.send`. Events `views.changed` and `view.sent`.
- Tiles showing cameras the user may not see come back empty, reading "Not allowed", without the camera's name.

App:

- Views show "On this device" and "Shared". A "Views" picker grouped by folder.
- A Save button with a menu: "Save", "Save as new view…", "Share with everyone…" (admins), "Move to folder…", "Send to…".
- "Copy my views to the server", once.
- A received view: "Lee sent you the view Gate house." with "Open".
- Help copy: "Shared views are kept on the server. Everyone who can see their cameras can open them."

Tests: versions and 409; rights; hidden cameras; send.

#### B12.3 Web page links (TM-05)

Server: table `links (id, name, url, folder)`. `GET /api/v1/links` for viewers. `POST`, `PUT` and `DELETE` for admins, http and https only, audited.

App: Settings > Web pages, with Add, Edit and Remove. An http address warns: "This page is not encrypted (http). Use https if the site offers it." Links show in the explorer with a globe. Selecting one puts it in the selected tile. Its menu has "Open in browser".

Tests: scheme check; rights; the tree item.

#### B12.4 Map zoom with icons at a fixed size (TM-08, TM-06)

App:

- The map's viewer gets a `TransformationController`. Markers and labels move into a layer above it, placed through the controller, so the plan and cones scale but the 32 px icons and labels don't.
- A column of buttons at the right edge: "Zoom in", "Zoom out", "Fit map". Keys +, − and 0 when the map has focus.
- `TilePanel` gains optional `zoom`, `cx` and `cy`, so a map tile reopens where it was.
- A "North" map symbol (an arrow with N) in `client/lib/ui/map_symbols.dart`.

Tests: icon size stays the same at 1x and 8x; buttons and keys; the zoom is kept.

#### B12.5 Map preview and drag to a tile (TM-09)

App:

- On desktops, resting on a marker for 400 ms shows a 240x135 card beside it with live video (or a snapshot), name and status ("Front door · Online · Recording"). It closes when the pointer leaves. Touch keeps tap-to-open. Keyboard focus and Enter open the sheet.
- Outside editing, markers can be dragged onto any tile.
- The sheet gains "Show in selected tile". Opening a camera selects it in the explorer.

Tests: the hover delay; drag places the camera; selection follows.

#### B12.6 Coverage cones and labels (TM-07)

Server: `MapCamera` gains `fov` (5 to 360 degrees, default 60) and `reach` (0.01 to 1 of the plan's longer side, default 0.12), with checks.

App:

- The cone is drawn from them. In the map editor, "Field of view" and "Reach" sliders beside "Direction", and a handle at the cone's tip.
- Markers add a small "PTZ" badge for PTZ cameras.
- Labels are cut at 20 characters with "…", with the full name in a tooltip and for screen readers. A "Names: Always / When zoomed in / Off" choice. Labels that would overlap hide until zoomed in, except for cameras in alarm.

Tests: fields checked and kept; cone size; label cutting.

#### B12.7 Cycle views (LV-12)

App: "Cycle views" (autorenew) in the view bar, with seconds per view (5 to 60) in View options. Cycling pauses on alarm views and when a tile is touched, and tells screen readers the view's name.

Tests: the timer; pauses.

---

### Batch 13. Site health report

**Goal.** One report per server, as ACC's Site Health shows, with export.

#### B13.1 Server figures (AD-05)

Server: the health overview's server part gains `host {os, cpu_model, cores, cpu_percent, memory_used, memory_total, gpu, machine_uptime_s, service_uptime_s}` and `network [{name, up, link_mbps, ipv4, in_mbps, out_mbps}]`. On Linux these come from `/proc`; on Windows from `GetSystemTimes`, `GlobalMemoryStatusEx` and `GetIfTable2`. `peak_3d {cpu_percent, inbound_mbps, at}`, sampled every 30 s into memory and saved hourly.

App, System health > "Server": CPU and Memory as bars with numbers, "Up 258 days", OS, GPU, the AI engine, and a network table whose figures update every 5 s while open.

Tests: reading `/proc` from fixtures; the Windows code built; peak tracking.

#### B13.2 Device table and export (AD-05)

Server:

- `GET /api/v1/health/devices` (operator, limited to their cameras): per camera, state and reason, address, MAC, make, model, firmware, serial, control (https or http), video (rtsps or rtsp), streams with codec, size, frame rate, live kbit/s, viewers and recording, days recorded and retention, and analytics in use.
- `GET /api/v1/health/devices.csv`, and `GET /api/v1/health/report`, a printable HTML report like the incident report.

App, System health > "Devices": a sortable table in column groups (General, Network, Hardware, Encryption, Video, Recording, Analytics), scrolling sideways on narrow screens. "Find a camera…" and "Problems only". Status is an icon and a word ("Working", "Not streaming", "Offline"). A row opens the camera's device panel. "Download CSV" and "Save report (PDF)". One card per server when signed in to several.

Tests: the route's limits; CSV columns; the report renders.

#### B13.3 Site name and update notice (AD-03)

Server: a site name setting, and `GET /api/v1/system/update {current, latest, url}`, checking GitHub releases at most once a day, only when "Check for new versions" is ticked.

App: a "General" tile (site name, shown in the title bar, on System health and in reports; the server's time zone, read-only). An "Updates" tile: "Amax VMS 0.19.1. A newer version, 0.20.0, is available." with "What's new" and "Install it from the Amax Server Admin Tool on the server computer."

Tests: the check is off by default and runs once a day.

---

### Batch 14. Users, groups and sign-in rules

**Goal.** Rights set once for a group. Names and email on users. An idle sign-out and password rules.

#### B14.1 Groups and names (AD-01)

Server:

- Tables `user_groups (id, name, description, role, camera_access)` and `user_group_members (user_id, group_id)`. A user's role is the highest of their own and their groups'. Their cameras are the union. Worked out in one place, beside `CameraAccess.allows`.
- `users` gains `first_name`, `last_name`, `email` and `kind` (person or service; a service account can't sign in to the app).
- `GET`, `POST`, `PATCH` and `DELETE /api/v1/user-groups`. `PATCH /api/v1/users/{id}` takes `groups`. Step-up and audit as for users.

App: Settings > Users gets "Users", "Groups" and later "External directory" tabs. Users is a sortable table (Username, Name, Role, Groups, Cameras, Status, Two-factor) with "Find a user…". Status is an icon and a word ("Can sign in", "Sign-in stopped"). A group dialog: Name, Role, cameras and members. Copy: "Groups give their members a role and cameras. Someone in several groups gets the most any of them gives."

Tests: the union of roles and cameras applies to live, playback, alarms and events; step-up; the table.

#### B14.2 Edit user, password rules and idle sign-out (AD-02)

Server:

- `users` gains `password_changed_at`, `must_change_password`, `password_never_expires` and `idle_minutes`.
- Site setting `account_policy {password_expiry_days 0 to 365, idle_minutes 0 to 240, min_length at least 10}` at `GET` and `PUT /api/v1/account-policy` (admin; step-up when loosened).
- An expired or must-change password signs in to a session that may only change the password or sign out; other routes answer 403 `{password_change_required: true}`.
- Idle sign-out counts real use: the app sends `POST /api/v1/me/active` at most once a minute while there is input, and the server ends a session idle past its limit plus a minute. Audited as `session.idle_end` and `password.expired`.

App: one "Edit user" dialog (also for Add) with "Details" and "Member of". Details: Username, First name, Last name, Email, Role, "Stop sign-in", "Sign out after [Off, 5, 10, 15, 30, 60, 120, 240] minutes without use", Password and Confirm password with a strength bar (icon and word: "Weak", "Fair", "Strong"), "Ask for a new password at next sign-in", "Password never runs out", "Password runs out after 90 days". On sign-in, 14 days before expiry: "Your password runs out in 5 days. Change it now?" with "Change password" and "Later". After idle sign-out: "Signed out after 15 minutes without use."

Tests: expiry and must-change limits; idle end; the dialog.

#### B14.3 Directory sign-in (AD-01, CL-03)

Server: LDAP or Active Directory sign-in over LDAPS or StartTLS only, per roadmap 20.1. Settings: server address, base DN, bind account (secret stored encrypted), "Test connection", and directory groups mapped to Amax groups. Directory users show "Directory" and have no password fields.

App: Settings > Users > External directory. Later, "Sign in with my Windows account" on Windows.

Tests: against a test LDAP server; group mapping; TLS required.

---

### Batch 15. Camera setup pages

**Goal.** Setup reached from a tree, with ACC's extra settings pages.

#### B15.1 Setup tree (CS-02)

App: a "Devices" pane on the left of Setup at 900 px and wider: each server signed in as admin, then camera groups, then cameras, with a search box. Icons by type (fixed, PTZ, intercom). "Not present" in red with an icon. A loading server shows "Loading cameras…". A camera opens its settings in the right pane; a server opens its Setup tiles. Empty: "Pick a server or camera to set it up." Uses `GET /api/v1/devices` (B7.2).

Tests: the tree and selection; empty state.

#### B15.2 Inputs and outputs, Audio, copy image settings (CS-03)

Server: per-camera `input_names`. `POST /api/v1/cameras/settings/picture/apply {from, to, fields}`, answering per camera. ONVIF audio encoder settings, when offered.

App:

- "Inputs and outputs" tab: relays with "Test" (a 1 s pulse, after a confirm), and inputs seen, with names that can be edited.
- "Audio" tab: "Listen", and "Microphone" on or off. Speaker and talk-back only when the camera offers audio outputs; otherwise "This camera has no speaker that Amax can use."
- Image: "Copy to other cameras…" and "Undo changes". Help: "ONVIF can only reset the whole camera, so there is no Restore defaults here."
- A one-line header on every tab: "Front Door · Avigilon 3.0C-H4A-DO1-IR-B · 4.x · 10.0.0.21 · 00:18:85:…".

Tests: relay test; names kept; copy answers per camera.

#### B15.3 Exposure and white balance (CS-04)

Server: `onvif.Picture` and its options gain `exposure_priority`, `max_exposure_us`, `max_gain_db`, `iris_mode`, `backlight_level`, `wb_cr_gain`, `wb_cb_gain` and `night_threshold` (−1 to 1), read and written over ONVIF imaging, and checked against the options.

App, Image tab: an "Exposure" section (Auto or Manual; "Longest shutter"; "Highest gain"; "Prefer": "Smooth video" or "Less noise"); "Switch to night" from "Earlier" to "Later"; a backlight "Level"; white balance "Custom" with Red and Blue; a "Brightness spread" histogram with the words "Mostly dark", "Balanced" or "Mostly bright".

Tests: the ONVIF requests built; ranges refused; histogram words.

#### B15.4 Format choice and vendor notes (CS-05)

App: Format becomes a choice when the camera offers both H.264 and H.265, with the help "H.265 uses about half the disk; some older apps can't play it." A note on Streams: "Avigilon SmartCodec and Axis Zipstream are set on the camera's own web page."

Server: write the encoding when offered.

Tests: choice shown only when both are offered.

---

### Batch 16. Access control and later items

**Goal.** Finish ACM, and the items that depend on outside parts or are little used.

#### B16.1 ACM live events (AD-08)

Server: an intake for ACM's "Events – Generic XML" collaboration, which sends each event as XML over TCP. One listener per ACM system (default port 7450, optional TLS, only from the appliance's address). It maps granted, denied, forced, held, opened and closed to door events by the door's identifier (already stored from `Doors()`), and updates last contact so the "silent" health check works. Door unlock only after testing against a real appliance with ACM's partner REST guide; until then it stays refused.

App: in Doors > Access control systems > ACM, a "Live events" section: "Set up a collaboration in ACM: Settings > Collaboration > Add, type “Events – Generic XML”, host <server address>, port 7450", with "Copy settings", and "Waiting for the first event…" turning into "Receiving events" with a tick.

Tests: parsing recorded ACM XML; address check; door event mapping; health contact.

#### B16.2 Export queue (PB-06)

App only, reusing `GET /api/v1/cameras/{id}/export`: an "Exports" page with "Add" (clip from playback, bookmark, all cameras in this view for the same time, an incident's clips), "Remove" and "Clear finished". Rows with a tick, camera, time and length, and status as an icon and a word ("Waiting", "Exporting 42%", "Saved", "Failed: …" with "Try again"). Two at a time, into one folder, with `hashes.csv` (file, camera, from, to, SHA-256, by, at). Kept on the device so it can resume. "Export" on bookmark rows.

Tests: the queue order and limits; the hash file; resume.

#### B16.3 Teach by example (AN-05)

Server: table `teach_markers`. Intrusion and left-object alarms already have outcomes, so use those as marks. For activity kinds, `POST /api/v1/alarms/{id}/teach {correct}`. `POST /api/v1/cameras/{id}/teach/apply` (admin) first previews ("Would have stopped 7 of 9 wrong events and 0 of 4 right ones"), then applies on confirm. `DELETE` restores.

App: "Right" and "Wrong" on detection events. A "Teach by example" page with a marker table, "Apply" (needs at least 5 wrong and 2 right) and "Restore to default".

Tests: preview counts; apply and restore.

#### B16.4 Several servers as one site, stage 2 (AD-04)

Per roadmap 23.1 and 23.2: one server holds users, groups, rules, maps and alarm settings and copies them to members. Cameras are assigned to a recording server. A standby member takes over a failed member's cameras after 2 minutes.

#### B16.5 Dewarping (CS-07)

When the site adds a fisheye: a per-camera dewarp setting and a shader in `TurnedVideo`, so live view and playback both dewarp.

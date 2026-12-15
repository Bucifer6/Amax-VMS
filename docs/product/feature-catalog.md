# Amax VMS feature catalog

The features a best-in-class enterprise VMS and PSIM offers, and where Amax VMS stands on each. Written for v0.19.0 (December 2026).

## Contents

1. [Introduction](#1-introduction)
2. [Feature catalog by domain](#2-feature-catalog-by-domain)
   1. [Device management and discovery](#21-device-management-and-discovery)
   2. [Live monitoring and video wall](#22-live-monitoring-and-video-wall)
   3. [Recording and storage](#23-recording-and-storage)
   4. [Playback, investigation and search](#24-playback-investigation-and-search)
   5. [Evidence, export and case management](#25-evidence-export-and-case-management)
   6. [Video analytics and AI](#26-video-analytics-and-ai)
   7. [Alarm and event management](#27-alarm-and-event-management)
   8. [PSIM integration, correlation and workflows](#28-psim-integration-correlation-and-workflows)
   9. [Situational awareness, maps and GIS](#29-situational-awareness-maps-and-gis)
   10. [Incident management, reporting and dashboards](#210-incident-management-reporting-and-dashboards)
   11. [Users, security, privacy and compliance](#211-users-security-privacy-and-compliance)
   12. [Scalability, federation, failover and health](#212-scalability-federation-failover-and-health)
   13. [Remote, web and mobile access](#213-remote-web-and-mobile-access)
   14. [APIs, SDKs and extensibility](#214-apis-sdks-and-extensibility)
   15. [Administration, deployment and licensing](#215-administration-deployment-and-licensing)
   16. [Operator ergonomics](#216-operator-ergonomics)
3. [Coverage summary](#3-coverage-summary)
4. [Roadmap after v0.19](#4-roadmap-after-v019)
5. [Sources](#5-sources)

## 1. Introduction

### Purpose

This catalog lists 442 distinct features found across 43 enterprise VMS, cloud and PSIM products and gives Amax VMS's position on each. It is the reference for product planning: every row says what the feature does, how common it is, which products have it and whether Amax has it, and every gap points to a release in the [roadmap](#4-roadmap-after-v019) or gives a reason for leaving it out.

### How it was built

- Four research dossiers were read one at a time: enterprise leaders, challengers, cloud and AI-first products, and PSIM and alarm-monitoring platforms. Their features were merged into one list, with duplicates combined under one name.
- Amax's status comes from four code audits (server core, media layer, PSIM functions and client workspace), from the server and client READMEs, and from spot checks in the code. A feature counts as Have only if it works in v0.18.4.
- The v0.19 status comes from the six v0.19.0 feature specifications: F1 alarm priority and lifecycle, F2 incidents, F3 reports and KPIs, F4 health overview, F5 keyboard operation and F6 the audit trail.
- The UK and EU obligations in [section 2.11](#211-users-security-privacy-and-compliance) were added from own knowledge where the dossiers did not cover them. Those rows are marked "(own knowledge)". Figures from BS 8418, BS EN 50518 and BS 5979 come from the NSI technical bulletins cited in the PSIM dossier, not from the standards themselves, and should be checked against the current editions before they are relied on.

### Prevalence

Prevalence describes the enterprise VMS and PSIM market as a whole, judged from how many of the surveyed products offer a feature and how they present it.

| Prevalence | Meaning | How it was judged |
| --- | --- | --- |
| Table-stakes | Buyers assume it. Lacking it loses tenders. | Offered by most leaders and most challengers, or by every product in a segment (for example every ARC platform). |
| Common | Widely offered, but not by everyone. | Offered by several products across more than one group. |
| Differentiator | Offered by a few products and used to win deals. | One to three products, usually leaders, promote it. |
| Emerging | New in roughly the last two years, mostly AI or cloud. | Recent releases, often in beta or limited to cloud products. |

Some features are table-stakes only for alarm receiving centres (ARCs) or only for cloud products; the Notes say so where it matters.

### Products surveyed

| Group | Products (version where the dossier stated one) | Short names used in "Seen in" |
| --- | --- | --- |
| Enterprise leaders | Genetec Security Center 5.14 with Mission Control and Clearance; Milestone XProtect 2026 R2 with Arcules, BriefCam and AI Bridge; Motorola Solutions Avigilon Unity Video 8.7 | Genetec, Milestone, Avigilon |
| Challengers | Axis Camera Station Pro 6.20, Camera Station Edge and Case Insight; Hanwha Vision WAVE 6.1; Network Optix Nx Witness 6.1; Bosch (Keenfinity) BVMS 13.1; Hikvision HikCentral Professional 3.1; Dahua DSS 8.8 and Ultimate; Hexagon Qognify VMS 7.4 and HxGN dC3; Digifort 7.4; exacqVision 26.0; March Networks Command; Salient CompleteView 8.0 | Axis, Hanwha WAVE, Nx Witness, Bosch BVMS, Hikvision HCP, Dahua DSS, Qognify, Hexagon, Digifort, exacqVision, March Networks, Salient |
| Cloud and AI-first | Verkada; Eagle Eye Networks (with Brivo); Rhombus; Avigilon Alta; Spot AI; Ambient.ai; Coram; Lumana; Actuate; Genetec Security Center SaaS; Milestone AI services; Cisco Meraki | Verkada, Eagle Eye, Rhombus, Avigilon Alta, Spot AI, Ambient, Coram, Lumana, Actuate, Genetec SaaS |
| PSIM and alarm monitoring | Genetec Mission Control; Hexagon Situator and Octave Coda Orchestrator; Vidsys CSIM; Everbridge Visual Command Center; Johnson Controls C-CURE IQ; AppVision; Advancis WinGuard; AMAG Symmetry; Gallagher Command Centre; LenelS2 OnGuard; Senstar Symphony; Immix; SureView Response; evalink talos; Patriot; Manitou | Situator, Octave Coda, Vidsys, Everbridge, C-CURE IQ, AppVision, WinGuard, AMAG, Gallagher, OnGuard, Senstar, Immix, SureView, evalink, Patriot, Manitou |

"All surveyed VMSs" means every VMS in the first three groups that the dossiers describe in enough detail to tell. A dash (-) means the dossiers or the standards state the requirement but do not attribute it to particular products.

### Status key

| Amax status | Meaning |
| --- | --- |
| Have | Works in Amax VMS today (v0.18.4). Notes give limits worth knowing. |
| Partial | Some of it works. Notes say what is missing and which roadmap item finishes it. |
| v0.19 | Built in v0.19.0, as the F1 to F6 specifications describe. Notes name the specification. |
| Planned | On the roadmap in section 4. Notes link the roadmap item. |
| Not planned | Deliberately left out. Notes give the reason. |

## 2. Feature catalog by domain

Each table has the same columns. "Seen in" names products, not standards; standards that set a requirement are named in Notes.

### 2.1 Device management and discovery

Finding, adding, configuring and looking after cameras and other devices.

| Feature | What it does | Prevalence | Seen in | Amax status | Notes |
| --- | --- | --- | --- | --- | --- |
| ONVIF network discovery | Finds cameras on the local network by WS-Discovery and lists them, ticked, for adding. | Table-stakes | Genetec, Milestone, Axis, Nx Witness, Coram, Eagle Eye | Have | Probes go out of every network card, twice, so a camera network on a second card or beside a VPN is reached. |
| Address-range scan | Probes a typed range of addresses for cameras on another subnet or with discovery turned off. | Table-stakes | Milestone, Genetec | Have | CIDR, spans and wildcards, up to 1024 addresses. |
| Bulk add with shared credentials | Adds many found cameras in one step with one camera login. | Table-stakes | Genetec, Milestone, Axis | Have | Cameras that refuse the login stay ticked to try again. |
| Device import from a spreadsheet | Adds cameras from a CSV list of addresses, names, groups and credentials. | Common | Bosch BVMS | Planned | Roadmap: v0.23, [23.7 Device onboarding](#237-device-onboarding). |
| Generic ONVIF driver (Profiles S and T) | Reads any conformant camera's profiles, streams, events and PTZ without a vendor driver. | Table-stakes | All surveyed VMSs | Partial | Media1 profiles and encoder settings only, so H.265 encoder settings are missing; SOAP calls do not answer an HTTP Digest challenge. The rest: v0.21, [21.9 ONVIF breadth](#219-onvif-breadth). |
| Vendor event mapping | Turns vendor-specific event topics into common kinds such as motion, tamper, input, person and vehicle. | Common | Milestone, Genetec, Dahua DSS | Have | Standard ONVIF rule events plus Axis, Avigilon, Hanwha, Hikvision and Dahua topics and AXIS Object Analytics scenarios. |
| Device packs released apart from the VMS | Adds support for new camera models without upgrading the VMS. | Common | Milestone, Genetec, Eagle Eye | Not planned | Amax is ONVIF-first and vendor quirks ship in the normal, frequent releases. |
| Plain RTSP and other non-ONVIF sources | Adds a stream by its URL (an encoder, a drone, an older camera) when the device has no ONVIF. | Common | Rhombus, Verkada, Nx Witness, Digifort | Planned | Today every camera is added and read over ONVIF. Roadmap: v0.23, [23.7 Device onboarding](#237-device-onboarding). |
| Logical tree with nested groups | Organises cameras into sites, buildings and areas that drive the camera list, searches and permissions. | Table-stakes | Genetec, Milestone, Avigilon | Have | Groups are paths such as Head office/Car park. |
| Permission inheritance for new devices | A camera added to a group is visible straight away to the users given that group. | Emerging | Milestone | Have | Group grants in camera_access include subgroups and cameras added later. |
| Replace a failed camera, keeping its history | Swaps the hardware while keeping the camera's id, settings and recordings. | Differentiator | Genetec, Axis, Salient | Have | Replace device also trusts the new camera's certificate. |
| Remote camera configuration | Changes a camera's picture, encoder, lens, IR, network and password settings from the client. | Table-stakes | Verkada, Eagle Eye, Rhombus, Axis | Partial | Imaging, Media1 encoders, focus, IR lamp, rotation, IP settings (it follows the camera to its new address) and password exist; no Media2 encoder settings. The rest: v0.21, [21.9 ONVIF breadth](#219-onvif-breadth). |
| Remote restart | Restarts a camera or the VMS service without a site visit. | Common | Axis | Have | Camera reboot over ONVIF; the service restarts from the Admin Tool, the Windows tray icon or the command line. |
| Copy settings to many cameras | Applies one camera's recording, analytics, picture or privacy settings to a chosen set. | Common | Genetec, Axis | Partial | Recording defaults can be applied in bulk and schedules are named templates; analytics zones, picture and privacy settings can't be copied. The rest: v0.26, [26.3 Fleet care](#263-fleet-care). |
| Firmware inventory | Lists model, firmware and serial number for every device and flags outdated firmware. | Common | Hikvision HCP, Dahua DSS, March Networks | Partial | Model, firmware and serial are read and shown per camera; there is no fleet list or outdated flag. The rest: v0.26, [26.3 Fleet care](#263-fleet-care). |
| Bulk firmware upgrade | Pushes one firmware image to many cameras in a maintenance window, with rollback on failure. | Common | Genetec, Milestone, Verkada, Genetec SaaS | Planned | Roadmap: v0.26, [26.3 Fleet care](#263-fleet-care). |
| Bulk camera password rotation | Sets new random passwords on many cameras and stores them encrypted. | Common | Axis | Partial | A single camera's password can be changed and the server keeps it; there is no bulk rotation. The rest: v0.26, [26.3 Fleet care](#263-fleet-care). |
| Encrypted device links by default | Uses HTTPS for control and RTSPS for video whenever the camera offers them. | Common | Milestone (Arcules), Genetec, Axis | Have | The camera's certificate is pinned on first use. The audit found that the re-check at each start can silently drop to plain RTSP and re-pin without checking. |
| Device certificate management | Issues, renews and validates camera certificates from the VMS's own authority, including 802.1X. | Common | Axis, Bosch BVMS | Partial | Trust-on-first-use pinning with a 'certificate changed' state; no issuing, renewal or 802.1X. The rest: v0.26, [26.3 Fleet care](#263-fleet-care). |
| Camera clock synchronisation | Keeps every camera on the server's time, by built-in NTP or by setting the clock directly. | Differentiator | Genetec, Axis | Have | Automatic, direct and measure-only modes; sends the local time zone with summer time; corrections are logged as events. |
| Clock drift warnings | Raises a health warning when a server or camera clock drifts past a limit. | Differentiator | Genetec | v0.19 | F4 health overview has a time area for clock problems. |
| Camera inputs and outputs | Lists a camera's digital inputs and relay outputs with live state and lets operators switch outputs. | Table-stakes | Milestone, Genetec, Avigilon | Partial | Outputs are listed, switched and pulsed; inputs show as tile icons and raise alarms. There is no I/O list per site, and relay state after a switch is not tracked. The rest: v0.24, [24.7 Protocols and site systems](#247-protocols-and-site-systems). |
| Device supervision events | Reports communication lost or restored, tamper, power and battery faults as typed events. | Table-stakes | Situator, Senstar, Gallagher | Partial | Camera online/offline, tamper and point faults exist; online/offline has no debounce. F4 (v0.19) adds connector state and silent panels. The rest: v0.21, [21.5 Recording integrity and supervision](#215-recording-integrity-and-supervision). |
| Connection test before saving | Checks that a device or integration answers before it is saved. | Emerging | Verkada, Coram | Have | Test for access systems, email and webhooks; the probe command reads a camera's streams. |
| IoT and environmental sensors | Adds sensors such as air quality, leak or vape detectors as devices with alarm thresholds. | Emerging | Axis, Salient, Verkada, Milestone (Arcules) | Partial | MQTT and HTTP points carry active, normal and fault states; there are no analogue readings with thresholds. The rest: v0.24, [24.7 Protocols and site systems](#247-protocols-and-site-systems). |
| Set up factory-new cameras | Sets the first password and network settings on cameras still at factory defaults. | Common | Milestone, Axis | Planned | Roadmap: v0.26, [26.3 Fleet care](#263-fleet-care). |
| Placeholder devices | Adds cameras before they are installed, so layouts and rules are ready on the day. | Emerging | Axis | Not planned | Discovery and bulk add are quick enough on the day. |
| Computer screen as a video source | Records a workstation screen as if it were a camera. | Differentiator | Digifort, Salient | Not planned | Not needed for Amax sites. |
| Body-worn cameras | Offloads, stores and reviews body-worn camera footage with its own retention. | Differentiator | Axis | Not planned | A separate market with its own evidence products; Amax sites do not use body-worn cameras. |
| Network switch and PoE visibility | Shows each camera's switch port, PoE class and power budget. | Emerging | Dahua DSS, Hikvision HCP, Coram | Not planned | Left to the site's network management tools. |
| Existing NVRs and DVRs as sources | Uses a legacy recorder's channels and recordings as sources in the VMS. | Common | Digifort, Bosch BVMS, Hikvision HCP | Not planned | Cameras are added directly; footage already on old recorders stays there until it ages out. |

### 2.2 Live monitoring and video wall

What operators watch, how they arrange it and how it reaches wall screens.

| Feature | What it does | Prevalence | Seen in | Amax status | Notes |
| --- | --- | --- | --- | --- | --- |
| Grid layouts and custom tile patterns | Shows cameras in grids from 1x1 upwards, including merged tiles and layout presets. | Table-stakes | Genetec, Milestone, Avigilon, Nx Witness | Have | Up to 8x8 with merged tiles; phones show cards by group. |
| Drag and drop from the camera list | Places a camera on a tile by dragging it, or by selecting a tile and then a camera. | Table-stakes | All surveyed VMSs | Have | Tiles can't be swapped by dragging, and cameras can't be dragged from Focus, events or map markers. |
| Named views restored at sign-in | Keeps several named layouts per user and brings them back at the next sign-in. | Table-stakes | Milestone, Avigilon, Genetec | Partial | Views are kept per device, not on the server; Close view deletes without confirmation or undo. The rest: v0.23, [23.4 Shared views and wall workflow](#234-shared-views-and-wall-workflow). |
| Shared and role-based views | Publishes view sets to roles so they follow the user to any workstation. | Table-stakes | Milestone, Genetec, exacqVision | Planned | Roadmap: v0.23, [23.4 Shared views and wall workflow](#234-shared-views-and-wall-workflow). |
| Low-latency live video | Plays live video with sub-second delay in the client and browsers, without plug-ins. | Table-stakes | Verkada, Eagle Eye, Axis, Milestone (API Gateway) | Have | WebRTC (WHEP), with a media-player fallback over RTSPS. |
| Adaptive stream selection | Plays the small stream in small tiles and switches to the main stream when a tile is enlarged. | Common | Hikvision HCP, Axis, Rhombus | Have | Adds an H.264 copy for H.265 cameras; Save data keeps small streams everywhere. |
| Full-size single camera | Opens one camera full size with its controls and alarms, and returns to the wall. | Table-stakes | All surveyed VMSs | Have | Double-click a tile or use Open. |
| Hotspot tile | Shows whichever small tile the operator selects in one large tile at full quality. | Common | Milestone, Axis | Partial | Spotlight is a fixed 1 + 3 layout; selecting a small tile does not move it into the large tile. The rest: v0.23, [23.4 Shared views and wall workflow](#234-shared-views-and-wall-workflow). |
| Event-driven alarm tiles | Reserves tiles that fill with cameras as alarms arrive, then restores the previous view. | Differentiator | Genetec, Axis, exacqVision | Have | Armed tiles and up to five alarm views. |
| Tours and view sequences | Cycles cameras in a tile, or whole views across monitors, with a dwell time. | Table-stakes | Milestone, Genetec, Avigilon, Nx Witness, Rhombus | Partial | Single tiles can tour with pause and step; whole-view sequences and salvos are missing. The rest: v0.23, [23.4 Shared views and wall workflow](#234-shared-views-and-wall-workflow). |
| Instant replay | Rewinds a live tile by a set time without leaving the layout. | Common | Avigilon, Hikvision HCP, Qognify, Bosch BVMS | Have | 30-second replay, and review from an event. |
| Tile history | Steps a tile back and forward through the cameras it showed before. | Differentiator | Genetec, Qognify | Planned | Roadmap: v0.23, [23.4 Shared views and wall workflow](#234-shared-views-and-wall-workflow). |
| PTZ control with presets | Pans, tilts and zooms with on-screen controls, speed, presets and home. | Table-stakes | All surveyed VMSs | Have | Hold to move, tap to nudge; moves are audited. |
| Click to point and box zoom | Turns a PTZ camera to a clicked spot, or zooms so a drawn box fills the view. | Common | Milestone, Axis | Have | ONVIF field-of-view moves, Hikvision 3D positioning, or an estimate from the zoom position. |
| PTZ preset management | Saves, renames and deletes presets from the client. | Table-stakes | Milestone, Avigilon | Planned | Presets set on the camera can be used but not saved from Amax. Roadmap: v0.23, [23.5 PTZ management](#235-ptz-management). |
| PTZ patrols | Runs a PTZ camera through presets on a schedule and returns it home when idle. | Table-stakes | Milestone, Axis, Genetec | Planned | Roadmap: v0.23, [23.5 PTZ management](#235-ptz-management). |
| PTZ priority and lock | Gives higher-priority users control, lets an operator lock a camera and shows who is moving it. | Table-stakes | Milestone, Genetec, Avigilon | Planned | Roadmap: v0.23, [23.5 PTZ management](#235-ptz-management). |
| Digital zoom | Zooms into live or recorded video by pinch, scroll or buttons and pans around. | Table-stakes | All surveyed VMSs | Have |  |
| Fisheye dewarping | Flattens fisheye and panoramic images into ordinary views in the client. | Table-stakes | Genetec, Axis, Dahua DSS, Hikvision HCP | Planned | Roadmap: v0.23, [23.6 Fisheye and tile overlays](#236-fisheye-and-tile-overlays). |
| Camera sound | Plays a camera's microphone with its live video. | Table-stakes | Milestone, Axis | Have | One camera at a time. |
| Two-way audio and talk-down | Speaks through a camera or site speaker, live or with a recorded message, and logs each challenge. | Common | Milestone, Axis, Verkada, Immix | Planned | BS 8418 expects the remote centre to be able to give an audio challenge. Roadmap: v0.24, [24.7 Protocols and site systems](#247-protocols-and-site-systems). |
| Video wall control | Sends cameras or views to named or numbered wall monitors from any operator desk. | Table-stakes | Milestone, Genetec, Nx Witness, Bosch BVMS, Hikvision HCP | Planned | Roadmap: v0.23, [23.3 Video wall and control-room hardware](#233-video-wall-and-control-room-hardware). |
| Rule-driven wall presets | Switches wall layouts automatically on events or on a schedule, with operator override. | Differentiator | Milestone, Senstar, Dahua DSS, Axis | Planned | Roadmap: v0.23, [23.3 Video wall and control-room hardware](#233-video-wall-and-control-room-hardware). |
| Multicast to wall decoders | Sends one stream to many decoders on the local network by multicast. | Table-stakes | Milestone, Genetec, Bosch BVMS | Planned | Roadmap: v0.23, [23.3 Video wall and control-room hardware](#233-video-wall-and-control-room-hardware). |
| Kiosk wall client | Runs a locked full-screen wall that restarts itself after a crash and needs a password to exit. | Differentiator | Rhombus, Senstar | Planned | Roadmap: v0.23, [23.3 Video wall and control-room hardware](#233-video-wall-and-control-room-hardware). |
| Extra monitor windows | Opens views in detached windows on other screens and restores them at the next start. | Table-stakes | All surveyed VMSs | Partial | Window positions and full screen are restored, but views there are read-only and don't follow edits in the main window. The rest: v0.23, [23.4 Shared views and wall workflow](#234-shared-views-and-wall-workflow). |
| Distraction-free wall | Hides all controls so the screen shows only video. | Common | Milestone, Avigilon, Genetec | Partial | F11 gives a full-screen wall; it keeps the layout it opened with and has no maps or replay. The rest: v0.23, [23.4 Shared views and wall workflow](#234-shared-views-and-wall-workflow). |
| Tile name, time and state overlays | Shows each tile's camera name, time, recording and alarm state over the video. | Table-stakes | Genetec, Axis, Milestone | Partial | Camera names, a Rec marker and the alarm overlay exist; there is no time overlay on the video. The rest: v0.23, [23.6 Fisheye and tile overlays](#236-fisheye-and-tile-overlays). |
| Stream diagnostics overlay | Shows resolution, frame rate, bitrate and delay on a tile. | Common | Milestone, Rhombus | Planned | Roadmap: v0.23, [23.6 Fisheye and tile overlays](#236-fisheye-and-tile-overlays). |
| Self-healing tiles | Rebuilds a stalled stream by itself and shows the last frame meanwhile. | Differentiator | Rhombus | Partial | WebRTC falls back to the small stream and reconnects; the audit found reconnects leak peer connections and media-player tiles never pause when hidden. The rest: v0.23, [23.4 Shared views and wall workflow](#234-shared-views-and-wall-workflow). |
| Live analytics overlays | Draws detection boxes on live video. | Common | Milestone, Avigilon, Hikvision HCP, Bosch BVMS | Have | Outlines are polled every 500 ms, with a toggle per camera. |
| Action buttons on tiles | Runs an operator-pressed action (siren, gate, web call) from the camera tile or toolbar. | Common | Nx Witness, Axis, Digifort, Genetec | Have | Rule buttons; critical outputs fire without a confirmation. |
| Door and device tiles | Shows a door's recent events with unlock and lockdown buttons inside a view. | Common | Verkada, Axis, Hikvision HCP | Partial | Tiles can hold a web page, a map or a buttons panel; there is no door tile with live events. The rest: v0.24, [24.3 Alarm handling details](#243-alarm-handling-details). |
| Web pages in tiles | Shows a web page or dashboard in a tile beside video. | Common | Milestone, Genetec, Nx Witness | Have | No allow-list limits where a web tile can navigate. |
| Exception overview | Shows every camera as a cell coloured by what needs attention, with a live preview on hover. | Differentiator | Avigilon (Focus of Attention) | Have | Focus page: status cards with counts, grouped by area, with a live preview on hover. |
| Snapshot from a live tile | Saves a still stamped with camera name and time, to a file or the clipboard. | Table-stakes | Axis, Avigilon, Milestone | Planned | The server has a snapshot endpoint; the client has no snapshot button. Roadmap: v0.22, [22.6 Capture from live](#226-capture-from-live). |
| Quick bookmark and clip from live | Marks the current moment or saves the last minutes from a live tile in one action. | Common | Axis, Milestone | Planned | Roadmap: v0.22, [22.6 Capture from live](#226-capture-from-live). |
| Camera-to-camera links | Jumps to the next camera by clicking where a subject leaves the picture. | Common | Genetec, Milestone, Hanwha WAVE, Nx Witness, Qognify, Hikvision HCP | Planned | Roadmap: v0.22, [22.1 Timeline and synchronised playback](#221-timeline-and-synchronised-playback). |
| Favourite cameras | Pins an operator's most-used cameras to the top of the camera list. | Common | Verkada, Rhombus | Planned | Roadmap: v0.23, [23.4 Shared views and wall workflow](#234-shared-views-and-wall-workflow). |
| User watermark on live video | Overlays the viewer's name on live video to deter filming the screen. | Emerging | Genetec | Planned | Roadmap: v0.22, [22.3 Signed evidence exports](#223-signed-evidence-exports). |
| 'Someone is watching' signal | Tells the site, by a light or output, when an operator opens a camera. | Differentiator | Axis | Not planned | Rarely wanted; a rule on the video.live audit event could do it if needed. |
| Hardware-accelerated decoding | Decodes many HD tiles on the graphics card so large walls stay smooth. | Table-stakes | Milestone, Genetec, Avigilon, Nx Witness | Partial | Relies on the platform's WebRTC and libmpv decoders; the audit found the whole client redraws on every live event, so a 64-tile wall stutters during alarm bursts. The rest: v0.23, [23.3 Video wall and control-room hardware](#233-video-wall-and-control-room-hardware). |

### 2.3 Recording and storage

How video is recorded, kept, protected and made resilient.

| Feature | What it does | Prevalence | Seen in | Amax status | Notes |
| --- | --- | --- | --- | --- | --- |
| Continuous recording | Records every camera all the time. | Table-stakes | All surveyed VMSs | Have | In 10-minute fragmented MP4 files. |
| Scheduled recording with templates | Records only in weekly time windows, from named schedules shared by many cameras. | Table-stakes | Milestone, Genetec | Have | Overnight windows count from the day they start. Renaming or deleting a template moves its cameras to record all the time (audit). |
| Motion and detection recording with buffers | Keeps video only around motion or detections, with seconds before and after. | Table-stakes | All surveyed VMSs | Have | 0 to 600 s buffers, done with 1-minute segments and a sweep. |
| Object-triggered recording | Records on a person or vehicle detection rather than any change in the picture. | Common | Axis, Eagle Eye | Have |  |
| Main and sub stream recording | Records the high and low streams, so playback and export can choose. | Common | Eagle Eye, Axis | Have | Both streams, or the main stream only. |
| Audio recording | Records the camera's sound track with the video. | Table-stakes | All surveyed VMSs | Have | When the camera sends sound. |
| Per-camera retention | Sets how long each camera's video is kept, with a server default. | Table-stakes | All surveyed VMSs | Have | Up to 3650 days; 30 by default. |
| Event-based retention extension | Keeps all video for some days, then only the minutes around events. | Differentiator | Axis, Qognify | Have | keep_all_days, then only footage around alarms, motion, detections and bookmarks. |
| Bookmark-protected footage | Keeps footage under a bookmark until the bookmark is removed. | Table-stakes | Axis, Qognify, Hikvision HCP | Have | A single-moment bookmark covers a minute either side. |
| Manual and rule-triggered recording | Records a camera on demand or from a rule for a set time. | Table-stakes | Milestone, Avigilon, Axis, Qognify | Partial | 1 to 480 minutes from a tile or a rule; the audit found it is deleted by the events-only sweep on motion-recording cameras (the default) and is held in memory only. The rest: v0.21, [21.5 Recording integrity and supervision](#215-recording-integrity-and-supervision). |
| Evidence lock (legal hold) | Protects chosen cameras and time ranges from any deletion, with a reason, owner and expiry. | Table-stakes | Milestone, Axis, Qognify, Hikvision HCP, Digifort | Partial | Bookmarks protect footage, and F2 (v0.19) bookmarks every incident item; there is no lock with reason or expiry, and no bulk lock. The rest: v0.22, [22.5 Evidence lock and case files](#225-evidence-lock-and-case-files). |
| Free-space guard | Deletes the oldest footage early when the disk nears full, and reports it. | Table-stakes | All surveyed VMSs | Have | Deletes the oldest footage first across all cameras, never the newest segment or bookmarked footage. |
| Storage health | Shows disk state, RAID and SMART health, and warns before a disk fails. | Common | Axis, Genetec SaaS, Milestone | Partial | Free space and per-camera use are shown, and the recordings folder must carry a marker file; a disk that drops out while running is not noticed, and there is no RAID or SMART status. The rest: v0.21, [21.5 Recording integrity and supervision](#215-recording-integrity-and-supervision). |
| Retention target monitoring | Warns when a camera's footage won't reach its retention target. | Common | March Networks, Genetec SaaS | v0.19 | F4: days held, retention target and whether it is met. |
| Recording gap detection | Alarms on gaps in a camera's recording, frozen frames or frame-rate drops. | Common | Axis, Genetec | Planned | Roadmap: v0.21, [21.5 Recording integrity and supervision](#215-recording-integrity-and-supervision). |
| Recording at the site through internet outages | Keeps recording on site when the wide-area link is down. | Table-stakes | Coram, Eagle Eye, Lumana, Spot AI | Have | Recording is on the site's own server; the relay carries remote viewing only. |
| Storage pools and tiers | Spreads recording over several volumes and moves older video to cheaper storage. | Common | Milestone, Genetec, Bosch BVMS | Planned | One recordings folder today. Roadmap: v0.21, [21.3 Storage pools, tiers and archive](#213-storage-pools-tiers-and-archive). |
| Per-camera storage priority | Chooses which cameras lose footage last when space runs out. | Differentiator | Nx Witness, Hanwha WAVE | Planned | Roadmap: v0.21, [21.3 Storage pools, tiers and archive](#213-storage-pools-tiers-and-archive). |
| Object storage archive (S3) | Copies or moves recordings to S3-compatible storage on site or in the cloud. | Common | Genetec, Milestone (Arcules), Axis, exacqVision, Eagle Eye | Planned | Roadmap: v0.21, [21.3 Storage pools, tiers and archive](#213-storage-pools-tiers-and-archive). |
| Smart codec and idle-scene bitrate | Lowers the bitrate when the scene is still, to cut storage. | Differentiator | Avigilon, Axis | Not planned | Done by the camera (such as Axis Zipstream); Amax records what the camera sends. |
| Frame-rate thinning on archive | Keeps older footage at a lower frame rate to save space. | Common | Milestone | Not planned | H.264 and H.265 can only be thinned to key frames; tiers and events-only retention save more. |
| Edge recording and backfill (ONVIF Profile G) | Pulls footage from the camera's SD card to fill the gap after a network outage. | Common | Genetec, Milestone, Axis, Digifort, Bosch BVMS | Planned | Today every outage leaves a permanent gap. Roadmap: v0.21, [21.2 Edge recording and backfill](#212-edge-recording-and-backfill). |
| Recording to the camera's card when the server is lost | The camera records locally while it can't reach the server, ready for backfill. | Common | Axis, Digifort | Planned | Roadmap: v0.21, [21.2 Edge recording and backfill](#212-edge-recording-and-backfill). |
| Failover recording server | A standby server takes over a failed recorder's cameras within seconds. | Table-stakes | Genetec, Milestone, Avigilon, Nx Witness, Bosch BVMS, Hikvision HCP, Dahua DSS | Planned | Roadmap: v0.21, [21.1 Failover and redundant recording](#211-failover-and-redundant-recording). |
| Redundant recording | Records the same camera on two servers at once, so losing one loses no footage. | Common | Genetec, Avigilon, Bosch BVMS, Digifort | Planned | Roadmap: v0.21, [21.1 Failover and redundant recording](#211-failover-and-redundant-recording). |
| Encryption of recordings at rest | Encrypts stored video so a stolen disk can't be played. | Differentiator | Genetec, Axis | Planned | Roadmap: v0.21, [21.4 Encryption of recordings at rest](#214-encryption-of-recordings-at-rest). |
| Signing recordings as they are written | Signs footage when recorded so later tampering can be shown. | Common | Milestone, Genetec | Planned | Roadmap: v0.22, [22.3 Signed evidence exports](#223-signed-evidence-exports). |
| Event and metadata retention | Keeps alarm, door and data history for its own period, apart from video, with legal hold. | Common | Genetec, Milestone, Salient | Partial | F6 (v0.19) sets audit retention and F2 keeps incidents until deleted; alarm, door and data history still follow video retention or are deleted with their door. The rest: v0.21, [21.3 Storage pools, tiers and archive](#213-storage-pools-tiers-and-archive). |

### 2.4 Playback, investigation and search

Reviewing recorded video and finding the moments that matter.

| Feature | What it does | Prevalence | Seen in | Amax status | Notes |
| --- | --- | --- | --- | --- | --- |
| Timeline with recording and event lanes | Shades recorded time and marks alarms, motion and bookmarks on the timeline. | Table-stakes | Milestone, Genetec, Nx Witness, Axis, Verkada, Eagle Eye | Have | Alarms and motion in a lane underneath; bookmarks as flags. |
| Timeline zoom | Zooms the timeline between a whole day and minutes. | Table-stakes | Eagle Eye, Verkada, Nx Witness | Have | 24 hours, 6 hours or 1 hour. |
| Day picker | Picks a day from a calendar that marks the days with footage. | Table-stakes | All surveyed VMSs | Partial | Date picker and previous/next day; days with footage are not marked. The rest: v0.22, [22.1 Timeline and synchronised playback](#221-timeline-and-synchronised-playback). |
| Variable speed, reverse and frame step | Plays fast or slow, backwards, or a frame at a time. | Table-stakes | All surveyed VMSs | Planned | Play, pause and 30-second skips only. Roadmap: v0.22, [22.1 Timeline and synchronised playback](#221-timeline-and-synchronised-playback). |
| Jump to the previous or next event | Skips straight to the next alarm, motion period or bookmark. | Table-stakes | Avigilon, Axis, Nx Witness, Dahua DSS | Planned | Roadmap: v0.22, [22.1 Timeline and synchronised playback](#221-timeline-and-synchronised-playback). |
| Gap skipping | Plays on across gaps in recording instead of stopping. | Common | Milestone, Avigilon | Planned | Roadmap: v0.22, [22.1 Timeline and synchronised playback](#221-timeline-and-synchronised-playback). |
| Frame previews while scrubbing | Shows frames as the pointer moves along the timeline. | Common | Coram, Verkada, Qognify, Genetec | Planned | Roadmap: v0.22, [22.1 Timeline and synchronised playback](#221-timeline-and-synchronised-playback). |
| Loop a range | Plays a marked stretch of the timeline over and over. | Common | Genetec | Planned | Roadmap: v0.22, [22.1 Timeline and synchronised playback](#221-timeline-and-synchronised-playback). |
| Review in the live layout | Switches the selected tile to recorded video under the wall and back to live. | Table-stakes | Milestone, Avigilon, Genetec | Have | Review starts ten seconds before an event; Return to live restores the wall. |
| Synchronised multi-camera playback | Plays a whole view at one time from one timeline. | Table-stakes | Genetec, Milestone, Nx Witness | Partial | Review keeps the moment when the operator switches camera, but the tiles of a view do not play in step. The rest: v0.22, [22.1 Timeline and synchronised playback](#221-timeline-and-synchronised-playback). |
| Time selection on the timeline | Marks a start and end to export, bookmark or lock. | Common | Milestone, Nx Witness, Eagle Eye | Have | Set start and Set end at the playhead. |
| Bookmarks with notes | Marks a moment or a stretch with a note that can be searched later. | Table-stakes | All surveyed VMSs | Have | Notes up to 500 characters; flags on the timeline and a list per day. |
| Bookmark tags and categories | Adds tags or colour categories to bookmarks for filtering and longer retention. | Common | Axis, Nx Witness, Eagle Eye | Planned | Roadmap: v0.22, [22.5 Evidence lock and case files](#225-evidence-lock-and-case-files). |
| Alarm and event search | Finds alarms by kind, input or camera over a period and plays from each one. | Table-stakes | All surveyed VMSs | Have | Search covers bookmarks and alarms over 24 hours, 7 days or 30 days. |
| Motion search in a drawn area | Searches recorded video for motion inside an area drawn after the event. | Table-stakes | Genetec, Milestone, Nx Witness, Axis, Verkada | Partial | Server motion zones are set beforehand and motion alarms can be searched; there is no after-the-fact pixel search. The rest: v0.22, [22.2 Search tools](#222-search-tools). |
| Line-crossing search after the event | Finds objects that crossed a line drawn on recorded video. | Common | Verkada, Axis | Planned | Roadmap: v0.22, [22.2 Search tools](#222-search-tools). |
| Frame grid search | Shows a grid of frames at a chosen step to spot a change quickly. | Common | Nx Witness, Digifort, Avigilon | Planned | Roadmap: v0.22, [22.2 Search tools](#222-search-tools). |
| People and vehicle attribute search | Finds people by clothing colour and what they carry, and vehicles by type and colour. | Table-stakes | Milestone, Avigilon, Axis, Salient, Qognify, Eagle Eye, Verkada | Have | Plain words such as 'white van' or 'person with a backpack'; unknown words are listed as left out. |
| Free-text (natural-language) search | Finds footage from any typed description, best matches first. | Common | Verkada, Genetec SaaS, Axis, Hikvision HCP, Dahua DSS, March Networks, Eagle Eye | Have | SigLIP 2 on the server, with no cloud service; English only. |
| Search by example | Finds the same or a similar person or vehicle on every camera from one picture. | Differentiator | Avigilon, Axis, Dahua DSS, Hikvision HCP, Genetec SaaS | Have | Find look-alikes. |
| Search by uploaded photo | Uses a photo from outside the system, such as a description sheet, as the query. | Common | Verkada, Avigilon Alta, Genetec SaaS, Dahua DSS, March Networks | Planned | Roadmap: v0.25, [25.4 Search refinements](#254-search-refinements). |
| Teach the search a new class | Learns a site-specific class, such as a hi-vis vest, from a few examples and labels footage with it. | Emerging | Spot AI, Milestone (BriefCam), Avigilon | Have | Three or more examples; the class works in searches and can start rules. |
| Click to track across cameras | Clicks a person or vehicle in paused video and gathers their other sightings into a timeline. | Differentiator | Verkada, Avigilon, Rhombus, Coram, Genetec SaaS | Planned | Look-alike search is the building block. Roadmap: v0.25, [25.3 Cross-camera tracking](#253-cross-camera-tracking). |
| Journey view on a floor plan | Plays a subject's confirmed sightings in order and shows the route on the map. | Differentiator | Verkada, Rhombus, Coram | Planned | Roadmap: v0.25, [25.3 Cross-camera tracking](#253-cross-camera-tracking). |
| Movement trails | Draws the path an object took across the picture or the map. | Differentiator | Verkada, Genetec SaaS, Rhombus, Dahua DSS, Bosch BVMS | Planned | Roadmap: v0.25, [25.3 Cross-camera tracking](#253-cross-camera-tracking). |
| Door and data events on the timeline | Shows access, plate and transaction events in playback beside the video. | Differentiator | Verkada, Genetec SaaS, Avigilon Alta | Partial | Door alarms raised on linked cameras show as alarms; granted and denied events and data records don't. The rest: v0.22, [22.1 Timeline and synchronised playback](#221-timeline-and-synchronised-playback). |
| Entry, exit, first and last seen | Finds when a subject entered or left a scene or site. | Differentiator | Genetec SaaS, Coram | Planned | Roadmap: v0.25, [25.3 Cross-camera tracking](#253-cross-camera-tracking). |
| Search result actions | Acts on many results at once: add to export, bookmark, add to incident, open in playback. | Differentiator | Milestone, Axis | Partial | Each result plays from its moment; F2 (v0.19) adds Add to incident; there are no bulk actions. The rest: v0.22, [22.2 Search tools](#222-search-tools). |
| Saved and shared searches | Saves a search to run again or share with colleagues. | Common | Axis, March Networks, Hikvision HCP | Planned | Roadmap: v0.22, [22.2 Search tools](#222-search-tools). |
| Result grouping and confidence | Groups results by camera or time and filters them by a sensitivity or confidence slider. | Common | Axis, March Networks, Eagle Eye | Partial | Free-text results are ranked best first; no grouping or slider. The rest: v0.25, [25.4 Search refinements](#254-search-refinements). |
| Non-video data search | Searches records from access control, plate readers, tills and other systems, linked to video. | Differentiator | Axis, March Networks, Dahua DSS | Have | Search > Data by text, field, system, camera and time. |
| Plate search | Finds plate reads by full or partial plate and exports them. | Table-stakes | Verkada, Coram, Eagle Eye, Axis, Dahua DSS | Partial | Plate reads sent by plate cameras as data records can be searched by field; no fuzzy matching. The rest: v0.25, [25.1 Licence plate recognition](#251-licence-plate-recognition). |
| Video synopsis | Condenses hours of video by showing objects from different times together. | Differentiator | Milestone (BriefCam) | Not planned | Licensed third-party technology; object search and look-alikes answer the same question. |
| Geographic search | Finds cameras and footage within a radius of an address. | Differentiator | Milestone | Not planned | Amax sites are few and known; camera groups already narrow a search. |
| Search within clip summaries | Finds footage by searching the written summaries of clips and alarms. | Emerging | Milestone | Planned | Depends on on-site summaries. Roadmap: v0.25, [25.2 On-site vision-language model](#252-on-site-vision-language-model). |
| Built-in AI assistant | Answers typed questions about cameras, alarms and events with linked clips. | Emerging | Coram, Verkada, Spot AI | Not planned | An in-app chatbot adds risk without clear value to operators; the read-only MCP server (v0.25) lets an organisation's approved assistant ask questions instead. |

### 2.5 Evidence, export and case management

Getting footage out of the system in a form that holds up, and keeping an investigation together.

| Feature | What it does | Prevalence | Seen in | Amax status | Notes |
| --- | --- | --- | --- | --- | --- |
| Clip export to MP4 | Saves a chosen stretch of one camera's recording as a standard video file. | Table-stakes | All surveyed VMSs | Have | Up to 2 hours per clip, from playback or the API. |
| Export hash in the audit log | Records a SHA-256 hash, the user and the time for every export. | Common | Milestone, Genetec, Axis | Have | Also kept in an exports table. |
| Export verification | Checks whether a file someone hands back is exactly what was exported. | Common | Milestone, Genetec, Axis | Have | In the app and at /exports/verify; the hash is worked out on the device, so the video isn't uploaded. |
| Signed export with a standalone player | Exports in a signed format with a player that checks the signature and shows the metadata. | Table-stakes | Milestone, Genetec, Avigilon, Nx Witness, Bosch BVMS, Hanwha WAVE | Planned | UK police guidance asks for a working player, original quality and proof the footage is unaltered. Roadmap: v0.22, [22.3 Signed evidence exports](#223-signed-evidence-exports). |
| Multi-camera storyboard export | Joins clips from several cameras into one export in time order, with notes. | Common | Milestone, Genetec, Axis, Avigilon | Planned | Roadmap: v0.22, [22.3 Signed evidence exports](#223-signed-evidence-exports). |
| Export in a case bundle | Packs clips, stills, notes and a report into one folder or archive with a manifest of hashes. | Common | Axis, Genetec, Milestone | Planned | F2 (v0.19) reports list each export's hash; the files are not bundled. Roadmap: v0.22, [22.3 Signed evidence exports](#223-signed-evidence-exports). |
| Timestamp and camera name burned into exports | Writes camera name, date and time into the exported picture. | Table-stakes | Milestone, Avigilon, Hikvision HCP | Planned | Roadmap: v0.22, [22.3 Signed evidence exports](#223-signed-evidence-exports). |
| Export watermark | Marks exported video with who exported it and when, to deter leaks. | Common | Milestone, Genetec, Digifort | Planned | Roadmap: v0.22, [22.3 Signed evidence exports](#223-signed-evidence-exports). |
| Password-protected exports | Encrypts an export so only someone with the password can play it. | Common | Milestone, Genetec, Avigilon | Planned | Roadmap: v0.22, [22.3 Signed evidence exports](#223-signed-evidence-exports). |
| Export list with status | Lists past and running exports with their size, hash, requester and progress, for download again. | Common | Milestone, Genetec, Verkada | Planned | The exports table exists on the server; there is no list in the app. Roadmap: v0.22, [22.3 Signed evidence exports](#223-signed-evidence-exports). |
| Still image export | Saves a stamped still from playback with its time and camera. | Table-stakes | All surveyed VMSs | Planned | Roadmap: v0.22, [22.6 Capture from live](#226-capture-from-live). |
| Redaction before release | Blurs faces, plates or areas in exported video, with manual tracking fixes. | Common | Genetec, Milestone, Axis, Verkada, Avigilon | Planned | Needed to answer UK GDPR subject access requests without disclosing other people. Roadmap: v0.22, [22.4 Redaction and privacy](#224-redaction-and-privacy). |
| Privacy masks kept in exports | Keeps the camera's privacy masks in exported video and stills. | Table-stakes | Milestone, Axis, Bosch BVMS | Partial | Masks drawn by the camera are in the video; masks drawn only by the app are not in exports or server stills. The rest: v0.22, [22.4 Redaction and privacy](#224-redaction-and-privacy). |
| Subject access request workflow | Finds a person's images, gathers them into one case and redacts others before disclosure. | Differentiator | Genetec, Axis | Partial | Look-alike search finds a person and F2 (v0.19) gathers clips into an incident; redaction is missing. The rest: v0.22, [22.4 Redaction and privacy](#224-redaction-and-privacy). |
| Export permission apart from playback | Lets a role watch recordings without being able to export them. | Table-stakes | Milestone, Genetec, Avigilon | Partial | Only operators and admins can export, but there is no separate export privilege. The rest: v0.20, [20.2 Custom roles and approvals](#202-custom-roles-and-approvals). |
| Four-eyes approval for export | Needs a second, senior user to approve an export or a playback session. | Common | Milestone, Genetec | Planned | Roadmap: v0.20, [20.2 Custom roles and approvals](#202-custom-roles-and-approvals). |
| Incidents (case records) | Groups alarms, bookmarks, clips, exports and notes into one incident with an owner, status and priority. | Common | Milestone, Genetec, Axis, Situator, Senstar | v0.19 | F2. |
| Incident timeline | Shows everything in an incident in time order, each with play, hash or note. | Common | Milestone, Genetec, Situator | v0.19 | F2. |
| Incident report | Produces a printable report of the incident, its items, hashes and who added what. | Common | Milestone, Genetec, Situator, Senstar | v0.19 | F2: self-contained HTML; generating it is audited. |
| Add to incident from alarms, playback and search | Adds the item in front of the operator to an open or new incident. | Common | Milestone, Genetec | v0.19 | F2. |
| Incident footage protection | Keeps the video of every incident item until the incident is deleted. | Common | Milestone, Axis, Genetec | v0.19 | F2 adds a protecting bookmark for each alarm or clip item. |
| Chain of custody record | Records who added, viewed, exported or changed each piece of evidence, in order. | Common | Genetec, Axis, Milestone | v0.19 | F2 records who added each item and when; F6 records who watched which camera and every export and report. |
| File attachments in incidents | Attaches statements, photos or documents from outside the VMS to an incident. | Common | Genetec, Axis, Situator | Planned | Roadmap: v0.22, [22.5 Evidence lock and case files](#225-evidence-lock-and-case-files). |
| Case retention and disposal | Sets when a closed case and its footage are released for deletion, with a review date. | Common | Genetec, Axis | Planned | F2 keeps incidents until someone deletes them. Roadmap: v0.22, [22.5 Evidence lock and case files](#225-evidence-lock-and-case-files). |
| Sharing evidence through a web link | Sends a time-limited link to evidence held in the cloud to police or insurers. | Common | Genetec, Axis, Verkada, Eagle Eye | Not planned | Amax has no cloud store; exports go to police on their own portal or on media, with the hash. |
| Digital evidence management system hand-off | Sends exports straight to a police or corporate evidence system. | Differentiator | Genetec, Axis | Not planned | Signed exports and bundles (v0.22) are the hand-off; no single UK police portal is common to all forces. |

### 2.6 Video analytics and AI

Detection and understanding done on the server or taken from cameras.

| Feature | What it does | Prevalence | Seen in | Amax status | Notes |
| --- | --- | --- | --- | --- | --- |
| Server motion detection with zones | Detects motion on the server in drawn areas, for any camera. | Table-stakes | All surveyed VMSs | Have | A grid detector on about one frame a second. |
| Camera-side analytics events | Takes person, vehicle, line, area and loitering events from the camera's own analytics. | Table-stakes | Milestone, Genetec, Axis, Nx Witness | Have | ONVIF rule events and the vendors' own topics. |
| Person and vehicle detection on the server | Classifies people and vehicles on the server, so any camera gets object detection. | Table-stakes | Avigilon, Milestone, Coram, Spot AI, Lumana, Hanwha WAVE | Have | YOLOX-nano; vehicles by type. |
| GPU acceleration for analytics | Runs detection on a graphics card or AI accelerator to cover more cameras. | Common | Milestone, Avigilon, Coram, Lumana | Have | ONNX Runtime with GPU, and a benchmark command that estimates capacity. |
| Line crossing | Raises an event when an object crosses a drawn line in a set direction. | Table-stakes | All surveyed VMSs | Have |  |
| Area intrusion | Raises an event when a person or vehicle enters a drawn area. | Table-stakes | All surveyed VMSs | Have |  |
| Loitering | Raises an event when a person stays in an area longer than a set time. | Table-stakes | Milestone, Avigilon, Axis, Hikvision HCP, Verkada | Have |  |
| Crowd threshold | Raises an event when more than a set number of people are in an area. | Common | Verkada, Axis, Hikvision HCP, Avigilon | Have |  |
| Left object | Raises an event when a bag or case stays unattended in an area. | Common | Avigilon, Hikvision HCP, Dahua DSS, Bosch BVMS | Have | Backpacks, handbags and suitcases. |
| Removed object | Raises an event when an object disappears from a watched area. | Common | Bosch BVMS, Dahua DSS, Hikvision HCP | Planned | Roadmap: v0.25, [25.5 Counting and occupancy](#255-counting-and-occupancy). |
| Tailgating at doors | Flags more people passing a door than access was granted for. | Differentiator | Genetec, Avigilon, Verkada | Planned | Needs people counting tied to the door's access events. Roadmap: v0.25, [25.5 Counting and occupancy](#255-counting-and-occupancy). |
| People counting | Counts people crossing a line or in an area over time. | Common | Axis, Verkada, Hikvision HCP, Hanwha WAVE, Milestone | Planned | Roadmap: v0.25, [25.5 Counting and occupancy](#255-counting-and-occupancy). |
| Occupancy monitoring | Shows how many people are inside an area now and alerts at a limit. | Common | Axis, Verkada, Rhombus, Avigilon | Planned | Roadmap: v0.25, [25.5 Counting and occupancy](#255-counting-and-occupancy). |
| Heatmaps | Shows where people move or dwell most in a scene over a period. | Common | Verkada, Avigilon, Hikvision HCP, Axis | Planned | Roadmap: v0.25, [25.5 Counting and occupancy](#255-counting-and-occupancy). |
| Licence plate recognition | Reads number plates on the server, including UK plates, from ordinary or dedicated cameras. | Table-stakes | Genetec, Milestone, Avigilon, Verkada, Coram, Hikvision HCP, Dahua DSS | Planned | Plates read by plate cameras can already be pushed in as data records. Roadmap: v0.25, [25.1 Licence plate recognition](#251-licence-plate-recognition). |
| Plate lists and alerts | Alerts on plates in allow, deny or watch lists, with list import and expiry. | Table-stakes | Genetec, Milestone, Verkada, Avigilon, Rhombus | Planned | Roadmap: v0.25, [25.1 Licence plate recognition](#251-licence-plate-recognition). |
| Vehicle make, model and colour | Records a vehicle's make, model and colour with each plate read. | Common | Verkada, Genetec, Avigilon | Planned | Colour and type already come from attribute search. Roadmap: v0.25, [25.1 Licence plate recognition](#251-licence-plate-recognition). |
| Face recognition | Matches faces against a watch list. | Common | Genetec, Milestone, Avigilon, Verkada, Hikvision HCP, Dahua DSS | Not planned | Special category biometric data under UK GDPR, needing a strong lawful basis and a DPIA; the ICO has acted against unjustified use (own knowledge). |
| Weapon detection | Detects guns or knives in video. | Emerging | Verkada, Avigilon Alta, Actuate | Not planned | Mainly a US product category with a high cost for false positives. |
| Fire and smoke detection from video | Detects flames or smoke in the picture. | Emerging | Verkada, Hikvision HCP | Not planned | Not a recognised fire detection method under BS 5839; fire panels are integrated instead. |
| Audio analytics | Detects sounds such as glass breaking, shouting or gunshots. | Common | Axis, Hikvision HCP, Verkada | Not planned | Left to cameras that do it themselves; their events reach Amax through ONVIF. |
| Camera tamper detection | Raises an alarm when a camera is covered, moved, sprayed or defocused. | Table-stakes | All surveyed VMSs | Have | From the camera's tamper events. |
| Image health against reference images | Compares each camera with its stored reference image to find a moved view, blur or poor night picture. | Common | Milestone, Senstar, Immix | Planned | BS 8418 asks for reference images per camera and preset. Roadmap: v0.25, [25.6 Image health](#256-image-health). |
| AI check of alarms before an operator sees them | Drops alarms where AI finds no person or vehicle, and passes on the rest. | Common | Actuate, Immix, SureView, Avigilon Alta, Lumana | Partial | Rules can require a person or vehicle detection, and server detection checks camera events; there is no separate verification step. The rest: v0.25, [25.2 On-site vision-language model](#252-on-site-vision-language-model). |
| Natural-language alerts | Alerts when a typed description, such as 'a person climbing the fence', matches live video. | Emerging | Verkada, Genetec SaaS, Coram, Spot AI, Lumana | Planned | Free-text search already runs on site; this applies it to live video. Roadmap: v0.25, [25.2 On-site vision-language model](#252-on-site-vision-language-model). |
| Alarm and clip summaries | Writes a one-line description of an alarm's clip for the queue and reports. | Emerging | Milestone, Verkada, Genetec SaaS, Coram | Planned | On site, with no cloud service. Roadmap: v0.25, [25.2 On-site vision-language model](#252-on-site-vision-language-model). |
| PPE and site-specific objects | Detects hi-vis vests, hard hats, forklifts and similar site objects. | Common | Coram, Verkada, Spot AI | Have | Through taught classes, which can start rules. |
| Fall and climbing detection | Alerts when someone falls or climbs a fence or wall. | Emerging | Verkada, Coram | Planned | Planned as natural-language alerts rather than separate detectors. Roadmap: v0.25, [25.2 On-site vision-language model](#252-on-site-vision-language-model). |
| Unusual activity detection | Learns what is normal for a scene and alerts on anything unusual. | Differentiator | Avigilon | Not planned | Hard for operators to understand or tune; natural-language alerts keep admins in control. |
| Site-specific detector training | Trains a detector on the site's own footage for objects the stock model misses. | Differentiator | Milestone, Spot AI, Avigilon | Have | Exports a training kit, trains with the supplied script and installs the model. |
| Third-party analytics in | Takes events from other analytics systems and treats them as detections or alarms. | Common | Milestone, Genetec, Nx Witness | Have | Through HTTP points, MQTT and external data records. |
| ONVIF Profile M metadata | Reads standard analytics metadata streams and object classes from any Profile M camera. | Common | Milestone, Genetec, Axis | Partial | Events come from PullPoint subscriptions; metadata streams are not read. The rest: v0.21, [21.9 ONVIF breadth](#219-onvif-breadth). |
| Analytics run on the site's own server | Keeps every frame on site, with no cloud processing. | Differentiator | Milestone, Avigilon, Nx Witness, Coram | Have | Including free-text search and look-alikes. |
| Analytics per camera and schedule | Turns analytics on or off per camera and limits rules to set times. | Table-stakes | All surveyed VMSs | Have |  |
| Detection overlays in playback | Draws boxes for recorded detections when playing back. | Common | Milestone, Avigilon, Axis | Partial | Outlines are drawn on live video only. The rest: v0.22, [22.1 Timeline and synchronised playback](#221-timeline-and-synchronised-playback). |
| AI use audit | Records each AI search, its query and its user for review. | Emerging | Verkada, Rhombus | Planned | Wanted for proportionality checks under the Surveillance Camera Code. Roadmap: v0.25, [25.7 AI governance and assistant connector](#257-ai-governance-and-assistant-connector). |

### 2.7 Alarm and event management

How events become alarms, reach the right operator and get handled.

| Feature | What it does | Prevalence | Seen in | Amax status | Notes |
| --- | --- | --- | --- | --- | --- |
| Live event stream | Pushes alarms, detections, doors, points and system events to every client at once. | Table-stakes | All surveyed VMSs | Have | Server-sent events, filtered by the user's cameras. |
| Alarm queue with acknowledgement | Lists open alarms for operators to acknowledge, with a note. | Table-stakes | All surveyed VMSs | Have |  |
| Claim an alarm | Marks an alarm as taken by one operator, so others don't handle it too. | Common | Genetec, Situator, Senstar, Immix, SureView | Have | Another operator can take over the claim. |
| Alarm notes | Lets operators add notes to an alarm that can't be edited later. | Table-stakes | All surveyed VMSs | Have |  |
| Server-side alarm priority | Stores a priority on every alarm, with defaults per kind that admins can change. | Table-stakes | Genetec, Milestone, Bosch BVMS, Situator, Immix | v0.19 | F1: four levels; a rule can set the priority of the alarm it raises. |
| Priority-sorted queue | Orders the queue by priority, then age, with counts per priority and the oldest waiting time. | Table-stakes | Genetec, Bosch BVMS, Immix, SureView | v0.19 | F1. |
| Resolution with an outcome code | Closes an alarm with an outcome such as genuine, false alarm (weather) or test. | Table-stakes | Genetec, Situator, Immix, SureView, Patriot | v0.19 | F1, with an admin-set list and an option to make the outcome required. |
| Snooze (shelving) | Hides an alarm for a set time; it comes back by itself. | Common | Genetec, Situator, Bosch BVMS | v0.19 | F1: 1 to 480 minutes; the EEMUA 191 term is shelving. |
| Forward to a named operator | Passes an alarm to a chosen operator and tells them. | Common | Genetec, Bosch BVMS, Situator | v0.19 | F1. |
| Escalation of unattended alarms | Raises an escalation event when an alarm waits too long, by priority. | Table-stakes | Genetec, Bosch BVMS, Situator, AMAG, Gallagher | v0.19 | F1: rules can email or post to chat on escalation, which also warns a supervisor when a desk is unattended; it does not change the priority (ISA-18.2). |
| Escalation to another user or group | Moves an unattended alarm to the next operator, supervisor or group. | Common | Genetec, Bosch BVMS, Situator, Gallagher | Partial | F1 raises the escalation and rules notify people; it does not reassign the alarm. The rest: v0.24, [24.4 Dispatch, guard tours and load sharing](#244-dispatch-guard-tours-and-load-sharing). |
| Bulk acknowledge | Acknowledges many selected alarms at once with one note. | Common | Genetec, Milestone, Hikvision HCP | v0.19 | F1: up to 200 at a time. |
| Alarm history | Shows who claimed, acknowledged, snoozed, forwarded, escalated and resolved an alarm, and when. | Table-stakes | Genetec, Situator, Immix | v0.19 | F1. |
| Queue filters | Filters alarms by priority, state and kind. | Table-stakes | All surveyed VMSs | v0.19 | F1. |
| Manual alarm | Lets an operator raise an alarm on a camera with a note. | Common | Milestone, Genetec, Situator | Have |  |
| Alarm with its video | Opens the camera's recording from just before the alarm, straight from the alarm. | Table-stakes | All surveyed VMSs | Have | Review starts 10 seconds before. |
| Alarm clip saved with the alarm | Keeps the minutes either side of every alarm, linked to it, even under short retention. | Common | Genetec, Bosch BVMS, Immix, SureView | Planned | Events-only retention keeps footage around alarms; there is no linked clip. Roadmap: v0.24, [24.3 Alarm handling details](#243-alarm-handling-details). |
| Notification preferences per user | Lets each user or role choose to log, show, sound or pop up each kind of event, above a minimum priority. | Common | Rhombus, Milestone | Have | F1 makes priority come from the server. |
| Pop-up and sound from a rule | Opens a camera full size with a message, and plays a sound, on every client that can see it. | Common | Bosch BVMS, Qognify, Hikvision HCP | Have |  |
| Sound until acknowledged | Keeps sounding for high-priority alarms until someone acknowledges them. | Table-stakes | Hikvision HCP, Senstar, Genetec | Planned | Roadmap: v0.24, [24.3 Alarm handling details](#243-alarm-handling-details). |
| Acknowledge conditions | Stops an alarm being closed while its input is still active, or before set steps are done. | Differentiator | Genetec | Planned | Roadmap: v0.24, [24.3 Alarm handling details](#243-alarm-handling-details). |
| Actions on acknowledgement | Turns off a siren or resets an output when an alarm is acknowledged. | Common | OnGuard | Planned | Rules don't run when an alarm is acknowledged. Roadmap: v0.24, [24.3 Alarm handling details](#243-alarm-handling-details). |
| Acknowledge by rule | Lets a rule acknowledge an alarm, such as when a detector restores. | Common | Genetec, Bosch BVMS | Have | The ack_alarm rule action. |
| Event rules engine | Runs actions when events happen, with filters, conditions, schedules and a cooldown. | Table-stakes | All surveyed VMSs | Have | 23 triggers and 18 actions; rules cannot start each other, so they can't loop. |
| Multi-event correlation | Raises one alarm when several events happen together or in order within a time window. | Common | Genetec, Situator, Vidsys, WinGuard | Planned | Roadmap: v0.24, [24.2 Correlation, flood control and test mode](#242-correlation-flood-control-and-test-mode). |
| Flood control and repeat counts | Counts repeats of an open alarm instead of opening new ones, and holds back bursts. | Common | Genetec, Immix, SureView | Partial | One open alarm per camera, kind and source, and rule cooldowns; there is no visible repeat count. The rest: v0.24, [24.2 Correlation, flood control and test mode](#242-correlation-flood-control-and-test-mode). |
| Suppression and maintenance mode | Silences a device's alarms for a set time with a reason, such as during maintenance or a test. | Table-stakes | Genetec, Bosch BVMS, Immix, Patriot | Planned | BS 8418 sites need a test mode that the ARC can see. Roadmap: v0.24, [24.2 Correlation, flood control and test mode](#242-correlation-flood-control-and-test-mode). |
| Email alerts with groups | Sends alarm emails to named recipient groups. | Table-stakes | All surveyed VMSs | Have | STARTTLS or TLS; no queue or retry. |
| Chat alerts | Posts alarms to Microsoft Teams, Slack, Google Chat or Discord. | Common | Verkada, Rhombus, Coram, Spot AI | Have |  |
| SMS, voice and paging alerts | Sends alarms by SMS, a voice call or an on-call service such as PagerDuty. | Common | Verkada, Rhombus, Situator, Everbridge | Planned | Roadmap: v0.24, [24.8 SMS, voice and paging](#248-sms-voice-and-paging). |
| Guaranteed notification delivery | Queues notifications with retries and shows when one failed to arrive. | Common | Genetec, Situator | Planned | Webhooks retry twice and nothing is stored; email has no retry. Roadmap: v0.21, [21.6 Guaranteed delivery](#216-guaranteed-delivery). |

### 2.8 PSIM integration, correlation and workflows

Joining other site systems to video and guiding operators through the response.

| Feature | What it does | Prevalence | Seen in | Amax status | Notes |
| --- | --- | --- | --- | --- | --- |
| Access control events | Takes door events (granted, denied, forced, held) from access systems and links them to cameras. | Table-stakes | Genetec, Milestone, Avigilon, Situator, C-CURE IQ, Gallagher, AMAG | Have | 2N and Paxton Net2 built in, and a token push for any other system. |
| Door unlock from the VMS | Lets an operator unlock a door from the app, with an audit record. | Table-stakes | Genetec, Milestone, Verkada, Gallagher | Have | Through a connector or an admin-set URL. |
| Avigilon ACM integration | Takes door events from Avigilon Access Control Manager and unlocks its doors. | Common | Avigilon | Partial | Doors are listed; events and unlock are missing. The rest: v0.24, [24.6 Access control depth and threat levels](#246-access-control-depth-and-threat-levels). |
| Cardholder photo check | Shows the cardholder's photo beside live video when a card is used. | Common | Genetec, Milestone, Gallagher, C-CURE IQ | Planned | Roadmap: v0.24, [24.6 Access control depth and threat levels](#246-access-control-depth-and-threat-levels). |
| Lockdown and threat levels | Changes door modes, camera recording and operator procedures at once when the site threat level changes. | Differentiator | Genetec, C-CURE IQ, Coram | Planned | Roadmap: v0.24, [24.6 Access control depth and threat levels](#246-access-control-depth-and-threat-levels). |
| Fire and intruder panels | Turns a fire or intruder panel's printer or serial output into zone alarms. | Common | Situator, WinGuard, Octave Coda | Have | Through an IP serial converter, with regular-expression patterns and presets. |
| Arm and disarm intruder panels | Sets or unsets intruder areas from the VMS. | Common | Genetec, Hikvision HCP, Dahua DSS, Bosch BVMS | Planned | Roadmap: v0.24, [24.7 Protocols and site systems](#247-protocols-and-site-systems). |
| Alarm receiver (SIA DC-09, Contact ID) | Receives alarm-panel signals over IP in the standard formats. | Common | evalink, Patriot, Manitou | Planned | Roadmap: v0.24, [24.7 Protocols and site systems](#247-protocols-and-site-systems). |
| Alarms out to an ARC | Sends alarms with video links to an alarm receiving centre in a format its platform reads. | Common | Avigilon, evalink | Planned | For BS 8418 remote monitoring by an outside ARC. Roadmap: v0.24, [24.7 Protocols and site systems](#247-protocols-and-site-systems). |
| MQTT | Maps MQTT topics to detectors and publishes events to a broker. | Common | Axis | Have | MQTT 3.1.1; client certificates and MQTT 5 are planned with v0.24 protocols. |
| HTTP inputs and virtual inputs | Accepts states pushed over HTTP and keeps rule-set virtual inputs. | Common | Digifort, Axis, Nx Witness | Have |  |
| External data records | Accepts transaction, plate or sensor records from other systems and links them to cameras. | Differentiator | March Networks, Axis, Dahua DSS | Have |  |
| Building systems (Modbus, BACnet, OPC UA) | Reads and sets points in building management, lift and plant systems. | Common | WinGuard, Gallagher, AppVision, Dahua DSS, Bosch BVMS | Planned | Roadmap: v0.24, [24.7 Protocols and site systems](#247-protocols-and-site-systems). |
| OSDP readers | Talks to card readers directly over OSDP. | Common | Gallagher, AMAG, C-CURE IQ | Not planned | OSDP links readers to door controllers; Amax talks to the access system instead. |
| Intercom call handling | Shows intercom calls in a queue with video, and answers or opens the door. | Common | Axis, exacqVision, Hikvision HCP, Dahua DSS | Planned | 2N is connected for doors; calls are not handled. Roadmap: v0.24, [24.7 Protocols and site systems](#247-protocols-and-site-systems). |
| Perimeter detection systems | Shows fence, radar or buried-cable zones on the map with video call-up. | Common | Senstar, Genetec, Situator | Partial | Through inputs, MQTT, HTTP points or serial; no zone or track display. The rest: v0.24, [24.7 Protocols and site systems](#247-protocols-and-site-systems). |
| Cross-system cause and effect | Lets an event from one system act on another, such as a door forced moving a PTZ camera. | Table-stakes | Genetec, Situator, WinGuard, Octave Coda | Have | Rules across doors, points, panels, data and cameras. |
| Response instructions with alarms | Shows written instructions for the operator with each alarm. | Table-stakes | Genetec, Situator, Immix, SureView, Patriot | Have | Free text on the rule. |
| Step-by-step procedures | Guides operators through required steps and branching questions, recording each answer. | Table-stakes | Genetec, Situator, Vidsys, WinGuard, Octave Coda, C-CURE IQ | Planned | Roadmap: v0.24, [24.1 Step-by-step procedures](#241-step-by-step-procedures). |
| Actions inside procedures | Lets a procedure step unlock a door, move a camera or send a message. | Common | Genetec, Manitou | Planned | Roadmap: v0.24, [24.1 Step-by-step procedures](#241-step-by-step-procedures). |
| Site contacts and call lists | Shows who to call for the site, in order, and records each call made. | Table-stakes | Immix, SureView, Patriot, Manitou | Planned | Roadmap: v0.24, [24.1 Step-by-step procedures](#241-step-by-step-procedures). |
| Automatic incidents from correlated alarms | Opens an incident by itself when rules decide alarms belong together. | Common | Genetec, Situator, Vidsys | Planned | F2 (v0.19) incidents are opened by hand. Roadmap: v0.24, [24.2 Correlation, flood control and test mode](#242-correlation-flood-control-and-test-mode). |
| Dispatch and responder tracking | Sends a guard or responder to an alarm and tracks their progress. | Common | Genetec, AMAG, Everbridge | Planned | Roadmap: v0.24, [24.4 Dispatch, guard tours and load sharing](#244-dispatch-guard-tours-and-load-sharing). |
| Guard tours | Plans patrol routes with checkpoints and alarms on missed points. | Common | AMAG, Gallagher, Patriot, Hikvision HCP | Planned | Roadmap: v0.24, [24.4 Dispatch, guard tours and load sharing](#244-dispatch-guard-tours-and-load-sharing). |
| Operator availability and load sharing | Gives each alarm to an operator who is on duty and has capacity. | Common | Gallagher, Genetec, Manitou | Planned | Roadmap: v0.24, [24.4 Dispatch, guard tours and load sharing](#244-dispatch-guard-tours-and-load-sharing). |
| Shift handover | Records handover notes and passes claimed alarms on when an operator signs off. | Common | Milestone, AMAG, Gallagher | Planned | Roadmap: v0.24, [24.5 Shifts, handover and operator welfare](#245-shifts-handover-and-operator-welfare). |
| Operator safety check | Asks a lone operator to confirm they are well at set intervals, and alarms if they don't. | Common | WinGuard | Planned | EN 50518 asks for a check at least every 60 minutes (from NSI guidance). Roadmap: v0.24, [24.5 Shifts, handover and operator welfare](#245-shifts-handover-and-operator-welfare). |
| Integration supervision | Raises a fault when an access system, panel or broker goes silent or disconnects. | Table-stakes | Situator, Genetec, Senstar, WinGuard | v0.19 | F4: connection state, last message and an optional expected-message interval. |
| Mustering | Counts who is in each area during an evacuation from access events. | Common | Gallagher, C-CURE IQ, Hikvision HCP, Axis | Not planned | Fire roll call is done in the access control system. |
| Radio and public address | Lets operators talk on radio channels or make PA announcements from the console. | Common | WinGuard, Genetec, Immix, Gallagher | Not planned | Left to the site's radio and PA systems; talk-down through camera speakers is planned. |
| Visitor management | Registers visitors, prints badges and checks them against watch lists. | Common | Verkada, Coram, Hikvision HCP | Not planned | A separate product category. |
| Mass notification | Sends alerts to many staff or the public by text, app and voice. | Common | Everbridge, Genetec, Situator | Not planned | Left to dedicated services, reached through webhooks. |
| External risk feeds | Brings in weather, news or threat feeds as events on the map. | Differentiator | Everbridge, Genetec, Vidsys | Not planned | Not needed for Amax sites. |
| Drone and radar fusion | Combines drone video and radar tracks with fixed cameras. | Differentiator | Genetec, Senstar, Vidsys | Not planned | Not needed for Amax sites. |
| ARC customer and keyholder records | Keeps customer sites, keyholders, passwords and contracts for a monitoring centre. | Table-stakes | Patriot, Manitou, Immix | Not planned | Amax is a site system, not ARC software. |

### 2.9 Situational awareness, maps and GIS

Showing where things are and what state they are in.

| Feature | What it does | Prevalence | Seen in | Amax status | Notes |
| --- | --- | --- | --- | --- | --- |
| Floor plans from images | Uses a PNG or JPEG site plan as a map. | Table-stakes | All surveyed VMSs | Have |  |
| PDF and DXF plans | Imports architects' PDF and CAD (DXF) drawings as maps, keeping them sharp when zoomed. | Differentiator | Qognify, Nx Witness, WinGuard, Senstar | Have |  |
| Camera markers with view cones | Places cameras on the plan with their direction and field of view. | Common | Milestone, Genetec, Senstar, Bosch BVMS | Have |  |
| Device icons for detectors and doors | Places detectors, zones and doors on the plan, linked to their inputs. | Table-stakes | Genetec, Gallagher, OnGuard, Senstar | Have |  |
| Drawings and labels on maps | Adds lines, areas and text to a plan in the app. | Common | Genetec, Milestone | Have |  |
| Live state on map icons | Colours cameras and flashes detectors and doors on the map while they are in alarm. | Table-stakes | Genetec, Milestone, Gallagher, Hikvision HCP, Dahua DSS | Have | Flashing stops when the system asks for reduced motion. |
| Live preview from the map | Shows a camera's live picture when its marker is selected, with a way to open it. | Differentiator | Milestone, Genetec | Have |  |
| Maps in view tiles | Shows a map in a tile beside live video. | Common | Genetec, Milestone | Have |  |
| Control devices from the map | Unlocks doors, switches outputs and starts actions from the map icons. | Common | Genetec, Milestone, Gallagher, WinGuard | Partial | Icons show state and open linked cameras; doors and outputs can't be worked from the map. The rest: v0.23, [23.8 Map hierarchy and GIS](#238-map-hierarchy-and-gis). |
| Map hierarchy | Links site, building and floor maps so operators drill down, with alarm counts on each level. | Table-stakes | Genetec, Hikvision HCP, Dahua DSS, Digifort, C-CURE IQ | Planned | Maps are a flat list. Roadmap: v0.23, [23.8 Map hierarchy and GIS](#238-map-hierarchy-and-gis). |
| GIS outdoor maps | Places cameras and sites on a street or satellite map. | Table-stakes | Genetec, Nx Witness, Bosch BVMS, Digifort, Hikvision HCP | Planned | Online map tiles need an allowed map server; an offline tile set suits closed networks. Roadmap: v0.23, [23.8 Map hierarchy and GIS](#238-map-hierarchy-and-gis). |
| Alarm on the map | Opens the right map and highlights the device when an alarm is selected. | Common | Genetec, Milestone, Situator | Planned | Roadmap: v0.23, [23.8 Map hierarchy and GIS](#238-map-hierarchy-and-gis). |
| Incident markers on the map | Shows open incidents on the map with their priority. | Common | Genetec, Octave Coda, WinGuard, AppVision | Planned | Roadmap: v0.23, [23.8 Map hierarchy and GIS](#238-map-hierarchy-and-gis). |
| Multi-site overview map | Shows every site with its alarm and health state on one map. | Common | Genetec, Hikvision HCP, Milestone | Planned | Roadmap: v0.23, [23.1 Federation and multi-site](#231-federation-and-multi-site). |
| Responder positions on the map | Shows guards' and vehicles' GPS positions on the map. | Common | Genetec, WinGuard, Immix, Everbridge | Planned | Roadmap: v0.24, [24.4 Dispatch, guard tours and load sharing](#244-dispatch-guard-tours-and-load-sharing). |
| 3D and BIM site models | Shows the site as a 3D model or digital twin. | Emerging | Hexagon, Octave Coda | Not planned | Flat plans and GIS meet the need at a fraction of the cost. |

### 2.10 Incident management, reporting and dashboards

Measuring how the control room performs and keeping a record of what happened.

| Feature | What it does | Prevalence | Seen in | Amax status | Notes |
| --- | --- | --- | --- | --- | --- |
| Alarm KPI report | Reports alarm totals by priority, kind, outcome, day and hour over a chosen period. | Common | Milestone, Hikvision HCP, Dahua DSS, C-CURE IQ | v0.19 | F3, for up to 366 days, scoped to the user's cameras. |
| Time to acknowledge and resolve | Reports the median and 90th percentile time to acknowledge and to resolve, by priority. | Common | Genetec, Ambient, Immix, evalink | v0.19 | F3. |
| False-alarm rate | Reports the share of resolved alarms that were false, and the cameras that cause most. | Common | Hikvision HCP, Immix, SureView | v0.19 | F3, from F1 outcome codes. |
| Alarm rate (EEMUA 191) | Reports average and peak alarms per 10 minutes, to show when operators are overloaded. | Differentiator | - | v0.19 | F3. EEMUA 191 is the process-industry guide to alarm rates; no surveyed product reports it by name. |
| Operator workload | Reports alarms acknowledged and resolved, and median response, per operator. | Common | Hikvision HCP, Dahua DSS, C-CURE IQ, evalink | v0.19 | F3. |
| Report charts | Draws bars by day and priority, an hourly histogram and top-camera tables. | Common | Hikvision HCP, Dahua DSS, Genetec | v0.19 | F3: labelled bars, not colour alone. |
| Alarm data as CSV | Downloads one row per alarm with its times, outcome and handler. | Common | Verkada, Axis, Hikvision HCP | v0.19 | F3; the download is audited. |
| Incident register | Lists incidents by status with search, owner, priority and last update. | Common | Genetec, Milestone, Situator | v0.19 | F2. |
| Response-time compliance (EN 50518, BS 8418) | Reports the share of alarms answered within the standard's limits, over a rolling 12 months. | Table-stakes | Patriot, Manitou, evalink | Planned | EN 50518 targets (from NSI guidance): fire and hold-up 80% in 30 s and 98.5% in 60 s; other alarms 80% in 90 s and 98.5% in 180 s. BS 8418 image evaluation: 80% in 90 s and 98.5% in 180 s. Roadmap: v0.24, [24.9 Compliance KPIs and scheduled reports](#249-compliance-kpis-and-scheduled-reports). |
| Scheduled reports | Emails chosen reports to named people every day, week or month. | Table-stakes | C-CURE IQ, Gallagher, WinGuard, Manitou, Dahua DSS | Planned | BS 5979 asks for monthly KPIs (from NSI guidance). Roadmap: v0.24, [24.9 Compliance KPIs and scheduled reports](#249-compliance-kpis-and-scheduled-reports). |
| PDF reports | Produces reports as print-ready PDF files. | Table-stakes | Genetec, Milestone, Verkada | Planned | F2 incident reports are printable HTML. Roadmap: v0.24, [24.9 Compliance KPIs and scheduled reports](#249-compliance-kpis-and-scheduled-reports). |
| Live supervisor dashboard | Shows queue length, oldest alarm and operator status on a wall screen, updating live. | Common | Situator, WinGuard, AMAG, C-CURE IQ | Planned | F3 reports are run on demand. Roadmap: v0.24, [24.9 Compliance KPIs and scheduled reports](#249-compliance-kpis-and-scheduled-reports). |
| Response and resolution timers on incidents | Counts down to an incident's response and resolution targets and warns before they pass. | Common | Genetec, Octave Coda | Planned | Roadmap: v0.24, [24.9 Compliance KPIs and scheduled reports](#249-compliance-kpis-and-scheduled-reports). |
| Incident types and custom fields | Defines incident types with their own fields, procedures and retention. | Common | Genetec, Situator | Planned | Roadmap: v0.24, [24.1 Step-by-step procedures](#241-step-by-step-procedures). |
| Door and access activity report | Reports door use, denials and forced or held doors over a period. | Common | Gallagher, OnGuard, Hikvision HCP | Partial | Each door has an event list; there is no report across doors. The rest: v0.24, [24.9 Compliance KPIs and scheduled reports](#249-compliance-kpis-and-scheduled-reports). |
| Daily activity and shift reports | Records what happened on a shift for the next team and for management. | Common | AMAG, Gallagher, Patriot | Planned | Roadmap: v0.24, [24.5 Shifts, handover and operator welfare](#245-shifts-handover-and-operator-welfare). |
| Health and inventory report | Downloads the state, firmware and recording status of every camera and server. | Common | Hanwha WAVE, Axis | Planned | F4 (v0.19) shows the state in the app only. Roadmap: v0.26, [26.3 Fleet care](#263-fleet-care). |
| Retail and footfall dashboards | Shows footfall, dwell and queue trends for business use. | Common | Verkada, Axis, March Networks | Not planned | Business analytics are outside Amax's security scope. |

### 2.11 Users, security, privacy and compliance

Who can do what, how the system protects itself and the footage, and the UK and EU rules it must help sites meet. Rows marked (own knowledge) draw on the standards and guidance themselves rather than the dossiers.

| Feature | What it does | Prevalence | Seen in | Amax status | Notes |
| --- | --- | --- | --- | --- | --- |
| Local users with fixed roles | Gives each user a viewer, operator or admin role. | Table-stakes | All surveyed VMSs | Have |  |
| Camera access per user | Limits each user to chosen cameras or camera groups, everywhere in the system. | Table-stakes | All surveyed VMSs | Have | Applies to live, playback, search, alarms and events. |
| Custom roles from fine-grained rights | Builds roles from separate rights such as live, playback, export, PTZ, bookmarks and door control. | Table-stakes | Genetec, Milestone, Avigilon, Bosch BVMS, Axis | Planned | Roadmap: v0.20, [20.2 Custom roles and approvals](#202-custom-roles-and-approvals). |
| Partitions for separate teams | Splits one system into areas with their own admins and users. | Common | Genetec, Milestone, WinGuard | Partial | Camera groups limit what users see; admins see everything. The rest: v0.20, [20.2 Custom roles and approvals](#202-custom-roles-and-approvals). |
| Step-up sign-in for sensitive actions | Asks for the password or a code again before backups, user changes or door unlocks. | Common | Milestone | Planned | Roadmap: v0.20, [20.2 Custom roles and approvals](#202-custom-roles-and-approvals). |
| Directory sign-in (Active Directory, LDAP) | Signs users in with their directory account and maps directory groups to roles. | Table-stakes | Genetec, Milestone, Avigilon, Bosch BVMS, Axis, Nx Witness | Planned | Roadmap: v0.20, [20.1 Directory and single sign-on](#201-directory-and-single-sign-on). |
| Single sign-on (OIDC, SAML) | Signs users in through Microsoft Entra ID, Okta or another identity provider. | Table-stakes | Genetec, Milestone, Verkada, Eagle Eye, Rhombus, Coram | Planned | Roadmap: v0.20, [20.1 Directory and single sign-on](#201-directory-and-single-sign-on). |
| Automatic user provisioning (SCIM) | Creates and removes users when the identity provider does. | Common | Verkada, Coram | Planned | Roadmap: v0.20, [20.1 Directory and single sign-on](#201-directory-and-single-sign-on). |
| Temporary users | Gives a user access that ends by itself on a set date. | Differentiator | Hanwha WAVE, Nx Witness | Planned | Roadmap: v0.20, [20.1 Directory and single sign-on](#201-directory-and-single-sign-on). |
| Two-factor sign-in | Asks for an authenticator code as well as the password. | Table-stakes | All surveyed VMSs | Have | TOTP, chosen per user. |
| Two-factor required by role | Makes two-factor sign-in compulsory for chosen roles. | Table-stakes | Milestone, Genetec, Verkada | Planned | Roadmap: v0.20, [20.3 Session and account policy](#203-session-and-account-policy). |
| Passkeys and smart cards | Signs in with a passkey, security key or smart card instead of a password. | Emerging | - | Planned | Not compared in the dossiers. Roadmap: v0.20, [20.1 Directory and single sign-on](#201-directory-and-single-sign-on). |
| Sign-in rate limiting | Locks out an address for a time after repeated failed sign-ins. | Table-stakes | All surveyed VMSs | Have | 5 failures lock the address for 15 minutes. |
| Account lockout and password policy | Sets per-account lockout, password length, history and checks against breached passwords. | Table-stakes | Milestone, Genetec, Manitou | Partial | A 10-character minimum and the per-address limit only. The rest: v0.20, [20.3 Session and account policy](#203-session-and-account-policy). |
| Session policy | Sets idle time-outs, session lifetime and client auto-lock, and lists and ends sessions. | Table-stakes | Milestone, Genetec, Verkada | Partial | Sessions last a fixed 30 days. The rest: v0.20, [20.3 Session and account policy](#203-session-and-account-policy). |
| Dormant account review | Lists accounts not used for a set time so they can be disabled. | Common | - | Planned | BS 5979 asks for this (from NSI guidance); the dossiers name the requirement, not a product. Roadmap: v0.20, [20.3 Session and account policy](#203-session-and-account-policy). |
| Operator licence records | Records each operator's SIA licence number and expiry and warns before it lapses (own knowledge). | Differentiator | - | Planned | Public space CCTV operators in the UK need an SIA licence. No surveyed product was found to do this. Roadmap: v0.24, [24.5 Shifts, handover and operator welfare](#245-shifts-handover-and-operator-welfare). |
| Audit log | Records every change, export, unlock, PTZ move and sign-in with the user and time. | Table-stakes | All surveyed VMSs | Have |  |
| Audit search, paging and CSV | Filters the audit log by user, action, text and dates, and downloads it as CSV. | Table-stakes | Verkada, Eagle Eye, Coram, Axis, Nx Witness | v0.19 | F6. |
| Video viewing audit | Records who watched which camera, live or recorded, and when. | Table-stakes | Milestone, Genetec, Axis, Nx Witness, Digifort | v0.19 | F6: at most once per user, camera and action every 10 minutes. |
| Audit retention | Keeps audit records for a set period, apart from video. | Table-stakes | Axis, Qognify, Hikvision HCP | v0.19 | F6: 365 days by default, never under 30. |
| Tamper-evident audit log | Chains audit records with hashes, so deleted or edited entries can be shown. | Common | - | Planned | Raised by the server-core audit; the PSIM dossier treats an operator audit that can't be changed as table-stakes. Roadmap: v0.20, [20.5 SIEM, syslog and metrics](#205-siem-syslog-and-metrics). |
| Log forwarding to a SIEM | Sends audit and security events to a SIEM by syslog or OpenTelemetry. | Common | Milestone, Axis, Nx Witness, Qognify | Planned | Roadmap: v0.20, [20.5 SIEM, syslog and metrics](#205-siem-syslog-and-metrics). |
| Footage restrictions | Hides chosen cameras and time ranges from everyone but named users, such as during an internal inquiry. | Differentiator | Milestone | Planned | Roadmap: v0.22, [22.5 Evidence lock and case files](#225-evidence-lock-and-case-files). |
| Camera blocking | Blocks chosen cameras from lower roles for a time, live and recorded. | Differentiator | Genetec | Planned | Roadmap: v0.24, [24.6 Access control depth and threat levels](#246-access-control-depth-and-threat-levels). |
| Encrypted connections to the server | Uses HTTPS for the API and encrypted RTSPS or WebRTC for video to clients. | Table-stakes | All surveyed VMSs | Have |  |
| Trusted server certificates | Installs a certificate from the organisation's own or a public authority, and renews it. | Table-stakes | Genetec, Milestone, Axis, Bosch BVMS | Partial | The server makes its own self-signed certificate; there is no install of a CA-signed one or ACME renewal. F4 (v0.19) warns before it expires. The rest: v0.20, [20.6 Certificates, keys and signed installers](#206-certificates-keys-and-signed-installers). |
| Secrets encrypted at rest | Stores camera, mail and integration passwords encrypted, never sending them back to the app. | Table-stakes | All surveyed VMSs | Have | AES-GCM with a key file beside the database. |
| Hardware key storage | Keeps the master key in the operating system's key store, a TPM or an HSM, and rotates it. | Common | - | Planned | Raised by the server-core audit; the dossiers don't compare products on it. Roadmap: v0.20, [20.6 Certificates, keys and signed installers](#206-certificates-keys-and-signed-installers). |
| Secure first run | Starts with no default password, a one-time setup code and encryption on. | Table-stakes | - | Have |  |
| Hardening guide and posture score | Documents secure settings and scores how well a system follows them. | Common | Genetec, Milestone, Axis | Planned | Roadmap: v0.26, [26.2 Privacy and security compliance](#262-privacy-and-security-compliance). |
| Security advisories and SBOM | Publishes security fixes with advisories and a software bill of materials. | Table-stakes | Axis, Genetec, Milestone | Planned | Needed for the EU Cyber Resilience Act, whose reporting duties start in September 2026 and full duties in December 2027 (own knowledge). Roadmap: v0.26, [26.2 Privacy and security compliance](#262-privacy-and-security-compliance). |
| FIPS 140 mode | Restricts encryption to FIPS 140 validated modules. | Common | Genetec, Milestone | Not planned | A US federal requirement; Amax uses Go's standard cryptography. |
| Privacy masking | Hides private areas such as windows and gardens, live and in recordings where the camera supports it. | Table-stakes | All surveyed VMSs | Have | Masks drawn on the camera are in recordings; masks drawn only by the app cover the video in the app only. |
| Live anonymisation of people | Blurs every person in live view until an authorised user lifts it. | Common | Milestone, Genetec, Axis, Verkada | Planned | Roadmap: v0.22, [22.4 Redaction and privacy](#224-redaction-and-privacy). |
| Permission to lift privacy masks | Lets only named users see under a mask, with a record each time. | Differentiator | Genetec, Avigilon, Milestone, Qognify | Planned | Roadmap: v0.22, [22.4 Redaction and privacy](#224-redaction-and-privacy). |
| Per-camera audio recording switch | Turns sound recording off for cameras where it isn't justified. | Common | - | Planned | The ICO's CCTV guidance treats audio as highly intrusive and expects it off unless justified (own knowledge). Roadmap: v0.26, [26.2 Privacy and security compliance](#262-privacy-and-security-compliance). |
| Purpose and DPIA record | Keeps each camera's purpose, lawful basis, DPIA reference and review date with the camera. | Differentiator | - | Planned | Supports the ICO's accountability expectations and principle 1 of the Surveillance Camera Code (own knowledge). Roadmap: v0.26, [26.2 Privacy and security compliance](#262-privacy-and-security-compliance). |
| UK GDPR and ICO CCTV guidance | Helps sites limit retention, control access, answer subject access requests and record purpose (own knowledge). | Table-stakes | - | Partial | Retention per camera, camera-scoped access, the audit log and person search exist. Redaction comes in v0.22 (22.4). The rest: v0.26, [26.2 Privacy and security compliance](#262-privacy-and-security-compliance). |
| Surveillance Camera Code of Practice (12 principles) | Supports the code's principles on purpose, privacy, transparency, accountability, rules, retention, access, standards, security, review, evidence and accuracy (own knowledge). | Common | - | Partial | Strong on retention (6), access (7) and security (9); evidence (11) waits on signed exports; purpose and review (1, 10) wait on purpose records. The rest: v0.26, [26.2 Privacy and security compliance](#262-privacy-and-security-compliance). |
| BS EN 62676 video surveillance systems | Meets the European standard's system requirements for recording, time keeping, export and operator functions (own knowledge). | Common | - | Partial | Time stamping, camera clock sync and exports with a hash are covered; a signed export format with a player comes in v0.22. The rest: v0.22, [22.3 Signed evidence exports](#223-signed-evidence-exports). |
| BS 8418 remotely monitored systems | Supports detector-activated remote monitoring: test mode, audio challenge, reference images and logs kept at least 6 months. | Table-stakes | Immix, SureView, Patriot, Manitou | Partial | From NSI guidance: path failure detected within 3 minutes and video loss not restored within 30 s logged. Missing: test mode (v0.24, 24.2), audio challenge (v0.24, 24.7), response-time reports (v0.24, 24.9) and reference images (v0.25). The rest: v0.25, [25.6 Image health](#256-image-health). |
| BS EN 50518 and BS 9518 alarm handling | Supports monitoring-centre rules on response times, time sync, operator checks and record keeping. | Table-stakes | Patriot, Manitou, evalink, Immix, SureView | Partial | From NSI guidance: UTC sync every 24 hours with over 5 s deviation a fault, operator checks at least every 60 minutes, records kept at least 3 years. F1 and F3 (v0.19) give priority, outcomes and response times; the operator safety check comes in v0.24 (24.5). The rest: v0.24, [24.9 Compliance KPIs and scheduled reports](#249-compliance-kpis-and-scheduled-reports). |
| NDAA section 889 camera check | Flags cameras from manufacturers named in US NDAA section 889, which UK government sites also restrict (own knowledge). | Common | - | Planned | Model and manufacturer are already read from each camera. Roadmap: v0.26, [26.2 Privacy and security compliance](#262-privacy-and-security-compliance). |
| Cyber Essentials support | Lets an organisation meet Cyber Essentials controls for the VMS: secure settings, access control, updates and malware protection (own knowledge). | Common | - | Partial | Secure defaults, roles and an update check exist. Signed installers come in v0.20 (20.6); there are no automatic updates yet. The rest: v0.26, [26.3 Fleet care](#263-fleet-care). |
| NCSC Secure by Default | Ships secure out of the box, in line with the NCSC's Secure by Default principles and the Software Security Code of Practice (own knowledge). | Common | - | Partial | No default passwords, encryption on and a setup code; missing are signed installers, SBOM and published advisories. The rest: v0.26, [26.2 Privacy and security compliance](#262-privacy-and-security-compliance). |
| IEC 62443 alignment | Follows IEC 62443-4-1 secure development and 4-2 component requirements (own knowledge). | Common | - | Partial | Authentication, encryption and audit exist; identity and SIEM forwarding come in v0.20, hardening guidance in v0.26. Certification is not planned. The rest: v0.26, [26.2 Privacy and security compliance](#262-privacy-and-security-compliance). |
| Export integrity for evidence | Produces exports that UK police and courts accept: original quality, a working player and proof of integrity (own knowledge). | Table-stakes | Milestone, Genetec, Avigilon | Partial | SHA-256 per export and a verify tool exist; signed native exports with a player come in v0.22. The rest: v0.22, [22.3 Signed evidence exports](#223-signed-evidence-exports). |
| WCAG 2.2 AA and EN 301 549 | Makes the client usable with a keyboard, screen readers and high contrast, and publishes an accessibility statement (own knowledge). | Emerging | None of the surveyed products (no public statement found) | Partial | F5 (v0.19) gives full keyboard use and focus rings, and F1 does not rely on colour alone; missing are a high-contrast theme, screen-reader checks and a statement. The rest: v0.26, [26.1 Accessibility and localisation](#261-accessibility-and-localisation). |
| EU AI Act limits | Avoids AI uses the Act bans or treats as high risk, such as remote biometric identification (own knowledge). | Emerging | Axis, Genetec, Rhombus | Have | No face or biometric identification; search uses appearance only. |
| Operator screen recording | Records operators' screens as evidence of what they saw and did. | Emerging | Hikvision HCP | Not planned | The audit log and video viewing audit give the record without filming staff. |

### 2.12 Scalability, federation, failover and health

Keeping the system running, seeing when it isn't, and growing past one server.

| Feature | What it does | Prevalence | Seen in | Amax status | Notes |
| --- | --- | --- | --- | --- | --- |
| Health overview | Shows every failing camera, recording, disk, integration, access system, clock, certificate and backup on one page. | Table-stakes | Genetec, Milestone, Nx Witness, Hikvision HCP, Dahua DSS | v0.19 | F4. |
| Health events and alerts | Raises an event when a problem lasts a minute and another when it clears, so rules can email or post to chat. | Table-stakes | Genetec, Milestone, Rhombus | v0.19 | F4. |
| Status in the top bar | Shows 'All working' or the number of warnings, and opens the health page. | Common | Lumana | v0.19 | F4. |
| Camera online and offline events | Raises events when a camera stops or starts sending video. | Table-stakes | All surveyed VMSs | Have | With no debounce, so a short blip or a media server restart floods events (audit). |
| Media server watchdog | Restarts the streaming service by itself if it stops. | Table-stakes | Genetec | Have | With backoff up to 30 s; F4 (v0.19) reports when it is down. |
| Stream and viewer statistics | Measures each camera's bitrate in and out and how many people are watching. | Common | Milestone, Rhombus | Have |  |
| Live load limits | Caps outbound bandwidth, streams per user and viewers per camera so the server's uplink isn't overloaded. | Differentiator | Genetec, Milestone | Have | Over the limit, new viewers get small streams only. |
| Server resource monitoring | Shows CPU, memory, disk input and output and network use, with alerts. | Common | Manitou, Senstar, C-CURE IQ, Genetec SaaS | Planned | Roadmap: v0.21, [21.5 Recording integrity and supervision](#215-recording-integrity-and-supervision). |
| Metrics for monitoring tools | Publishes metrics for Prometheus or OpenTelemetry, or SNMP traps, so IT monitoring sees the VMS. | Common | Milestone, Axis, Dahua DSS | Planned | Roadmap: v0.20, [20.5 SIEM, syslog and metrics](#205-siem-syslog-and-metrics). |
| Scheduled self-tests | Tests recording, alarm paths and notifications on a schedule and reports failures. | Table-stakes | Patriot, Manitou | Planned | Roadmap: v0.21, [21.5 Recording integrity and supervision](#215-recording-integrity-and-supervision). |
| Several servers in one client | Signs in to several servers and shows their cameras and alarms together. | Common | Milestone, Genetec, Nx Witness, Hanwha WAVE | Partial | Works, but a server that is down is silently left out, and action buttons work only on the first (home) server. The rest: v0.23, [23.1 Federation and multi-site](#231-federation-and-multi-site). |
| Federation | Joins independent servers under one central system for live, playback and alarms. | Table-stakes | Genetec, Milestone, Bosch BVMS, Hikvision HCP, Dahua DSS, Nx Witness | Planned | Roadmap: v0.23, [23.1 Federation and multi-site](#231-federation-and-multi-site). |
| Central users across sites | Manages users and rights once for every site. | Common | Genetec, Milestone, Nx Witness | Planned | Roadmap: v0.23, [23.1 Federation and multi-site](#231-federation-and-multi-site). |
| Recording servers under one management server | Spreads cameras over several recording servers run as one system. | Table-stakes | Genetec, Milestone, Avigilon, Bosch BVMS | Planned | Roadmap: v0.23, [23.2 Distributed servers](#232-distributed-servers). |
| Load-balanced streaming | Spreads live viewers across several streaming servers. | Differentiator | Hikvision HCP | Planned | Roadmap: v0.23, [23.2 Distributed servers](#232-distributed-servers). |
| Standby server for configuration and alarms | Keeps a second server with a copy of the database that takes over if the first fails. | Common | Genetec, WinGuard, Senstar, AppVision | Planned | Roadmap: v0.21, [21.1 Failover and redundant recording](#211-failover-and-redundant-recording). |
| Overload protection for analytics | Slows analytics before they starve recording when the server is busy. | Common | Senstar, Immix | Partial | Analytics run on about one frame a second per camera; there is no automatic back-off. The rest: v0.21, [21.5 Recording integrity and supervision](#215-recording-integrity-and-supervision). |

### 2.13 Remote, web and mobile access

Reaching the system from outside the control room.

| Feature | What it does | Prevalence | Seen in | Amax status | Notes |
| --- | --- | --- | --- | --- | --- |
| Desktop apps | Runs the full client on Windows, macOS and Linux. | Table-stakes | All surveyed VMSs | Have |  |
| Mobile apps | Runs the client on iOS and Android phones and tablets. | Table-stakes | All surveyed VMSs | Have | The same app as the desktop. The iOS build isn't signed, so the organisation signs and distributes it itself. |
| Full feature set on phones | Gives phones live view, playback, export, alarms, PTZ and search, not a cut-down viewer. | Table-stakes | Verkada, Rhombus, Eagle Eye | Have | Phones use a bottom navigation bar and show cameras as cards. |
| Remote access without opening ports | Reaches the server from the internet through a relay, with no port forwarding. | Table-stakes | Hanwha WAVE, Nx Witness, Axis, exacqVision, March Networks | Have | The amaxrelay relay carries end-to-end TLS, so it can't read the traffic. |
| Server discovery on the local network | Finds servers on the LAN without typing an address. | Common | Nx Witness, Hanwha WAVE | Have |  |
| Peer-to-peer video through firewalls | Sends remote WebRTC video directly between server and client where the network allows. | Common | Rhombus, Verkada | Have | With STUN. |
| TURN fallback | Relays video through a TURN server when a direct path can't be made. | Common | Rhombus | Planned | Roadmap: v0.21, [21.8 Remote access resilience](#218-remote-access-resilience). |
| Relay redundancy | Keeps remote access working when one relay fails. | Common | Hanwha WAVE, Nx Witness | Planned | Roadmap: v0.21, [21.8 Remote access resilience](#218-remote-access-resilience). |
| Web client | Gives live view, playback and alarms in a browser with nothing to install. | Table-stakes | Milestone, Genetec, Avigilon, Nx Witness, Verkada, Immix | Planned | Roadmap: v0.23, [23.9 Web client](#239-web-client). |
| Push notifications | Sends alarms to phones, with a picture, even when the app is closed. | Table-stakes | Verkada, Rhombus, Milestone, Genetec, Hikvision HCP | Planned | Roadmap: v0.23, [23.10 Mobile push and transcoding](#2310-mobile-push-and-transcoding). |
| Transcoding for slow links | Re-encodes video at a lower bitrate on the server for phones on poor connections. | Common | Milestone, Genetec, Nx Witness | Planned | Save data and small streams help today. Roadmap: v0.23, [23.10 Mobile push and transcoding](#2310-mobile-push-and-transcoding). |
| Connection state for each server | Shows when a server can't be reached, rather than leaving its cameras out. | Common | Rhombus | Planned | Roadmap: v0.23, [23.1 Federation and multi-site](#231-federation-and-multi-site). |
| Guest share links | Sends a time-limited link to live or recorded video to someone without an account. | Common | Verkada, Avigilon, Milestone, Eagle Eye | Not planned | Would put video outside the organisation's accounts; temporary users (v0.20) cover visitors. |
| Embed live video in web pages | Puts a camera's live view in another web page. | Common | Verkada | Not planned | Not needed for security sites, and it widens access. |
| Phone as a field camera | Streams a phone's camera into the VMS. | Differentiator | Digifort, Genetec, Milestone | Not planned | Not needed for Amax sites. |
| Cloud-hosted service | Runs the VMS as a cloud service, with cameras connected to the cloud. | Common | Verkada, Eagle Eye, Rhombus, Avigilon Alta, Genetec SaaS | Not planned | Amax keeps video on site; remote access goes through the relay. |

### 2.14 APIs, SDKs and extensibility

How other systems and developers work with Amax.

| Feature | What it does | Prevalence | Seen in | Amax status | Notes |
| --- | --- | --- | --- | --- | --- |
| REST API for everything | Exposes every function the app uses through a versioned REST API. | Table-stakes | Milestone, Genetec, Nx Witness, Verkada, Eagle Eye, Coram | Have | 148 routes under /api/v1 with the same roles as the app. |
| Published API specification | Publishes an OpenAPI document and an interactive reference. | Common | Verkada, Dahua DSS, Eagle Eye | Planned | The README lists the endpoints. Roadmap: v0.20, [20.4 Integration identity and API contract](#204-integration-identity-and-api-contract). |
| API keys and service accounts | Gives integrations their own scoped keys with expiry, instead of a person's sign-in. | Table-stakes | Coram, Rhombus, Verkada | Planned | Integrations use a user's token or a per-integration push token. Roadmap: v0.20, [20.4 Integration identity and API contract](#204-integration-identity-and-api-contract). |
| Rate limits per key | Limits how fast each integration can call the API. | Common | Verkada, Eagle Eye | Planned | Roadmap: v0.20, [20.4 Integration identity and API contract](#204-integration-identity-and-api-contract). |
| Paging on large lists | Returns long lists in pages with a cursor. | Table-stakes | All surveyed VMSs | Partial | F6 (v0.19) adds keyset paging to the audit log; other lists use a limit. The rest: v0.20, [20.4 Integration identity and API contract](#204-integration-identity-and-api-contract). |
| Event stream API | Streams events to other programs as they happen. | Table-stakes | Milestone, Genetec, Nx Witness | Have | Server-sent events, with the same camera limits as the app. |
| Signed webhooks | Posts chosen events to other systems with an HMAC signature, retries and a test button. | Table-stakes | Coram, Verkada, Avigilon Alta | Have | Two retries; the event catalogue is in the README. |
| Rule actions that call URLs | Calls a URL from a rule, to drive I/O boxes, sirens or other systems. | Table-stakes | Nx Witness, Digifort, Milestone | Have |  |
| Inbound integration endpoints | Accepts points, access events and data records pushed by other systems with a token. | Table-stakes | Senstar, WinGuard, Nx Witness | Have |  |
| Video for other systems | Lets authorised programs read live and recorded video as RTSPS or WebRTC. | Common | Digifort, Milestone | Have | With the user's own token. |
| Search API | Runs attribute, free-text and look-alike searches from other programs. | Differentiator | Eagle Eye | Have |  |
| Read-only AI assistant connector (MCP) | Lets an organisation's approved AI assistant ask about cameras, alarms and reports, without changing anything. | Emerging | Verkada | Planned | Roadmap: v0.25, [25.7 AI governance and assistant connector](#257-ai-governance-and-assistant-connector). |
| Plug-in SDK | Lets third parties add panels, drivers or analytics inside the client or server. | Table-stakes | Milestone, Genetec, Nx Witness, C-CURE IQ | Not planned | Web tiles, buttons, webhooks and the API cover the need without code running inside Amax. |
| ONVIF output to other systems | Presents Amax cameras as ONVIF devices to other VMSs. | Common | Milestone, Senstar | Not planned | Other systems can read RTSPS streams and the API directly. |

### 2.15 Administration, deployment and licensing

Installing, running, updating and backing up the system.

| Feature | What it does | Prevalence | Seen in | Amax status | Notes |
| --- | --- | --- | --- | --- | --- |
| Installers for each platform | Installs the server on Windows, macOS and Linux (.run, .deb and .rpm). | Table-stakes | Nx Witness, Hanwha WAVE, Milestone, Genetec | Have |  |
| Code-signed installers | Signs installers and apps so operating systems and IT teams can trust them. | Table-stakes | All surveyed VMSs | Planned | Installers aren't signed today. Roadmap: v0.20, [20.6 Certificates, keys and signed installers](#206-certificates-keys-and-signed-installers). |
| First-run setup | Walks through the setup code, the recordings disk and finding cameras on first start. | Table-stakes | All surveyed VMSs | Have |  |
| Runs as a service | Installs the server as a system service that starts with the machine. | Table-stakes | All surveyed VMSs | Have |  |
| Local admin tool | Controls the service, backups, password resets and updates from the server machine. | Common | Milestone, Genetec, Axis | Have | On 127.0.0.1 only, with a Windows tray icon. |
| Command-line tools | Resets passwords and checks cameras from the command line. | Common | Genetec | Have |  |
| Settings in the app | Changes server, users, cameras, rules and integrations from the client. | Table-stakes | Nx Witness, Hanwha WAVE, Verkada | Have | No separate admin client. |
| Server log in the app | Shows the server's log to admins in the client. | Common | Nx Witness | Have |  |
| Updates | Checks for, downloads and installs new versions of the server and clients. | Table-stakes | All surveyed VMSs | Partial | The Admin Tool checks for an update and links the download; installs are manual. The rest: v0.26, [26.3 Fleet care](#263-fleet-care). |
| Configuration backup and restore | Saves the whole configuration to an encrypted file and restores it. | Table-stakes | All surveyed VMSs | Partial | Manual only, size-limited and kept in the data folder. The rest: v0.21, [21.7 Scheduled off-site backups](#217-scheduled-off-site-backups). |
| Scheduled off-site backups | Backs up the configuration on a schedule to a network share or cloud store, keeping several copies. | Common | Senstar, Milestone, Genetec | Planned | Roadmap: v0.21, [21.7 Scheduled off-site backups](#217-scheduled-off-site-backups). |
| Backup age warning | Warns when the last backup is too old. | Common | - | v0.19 | F4 reports the last backup time. |
| Runs on ordinary or virtual servers | Installs on any suitable PC, server or virtual machine, with an optional graphics card. | Common | Milestone, Genetec, Nx Witness | Have |  |
| Container image | Ships the server as a container image. | Common | Nx Witness | Not planned | ONVIF discovery needs multicast on the camera network, which containers complicate; the Linux packages serve the same purpose. |
| Hardware appliances | Sells pre-built recording servers. | Table-stakes | Avigilon, Axis, Verkada, Coram, Spot AI, March Networks | Not planned | Amax is software only. |
| Claim devices by serial number | Adds cameras or appliances by typing or scanning their serial number into a cloud portal. | Common | Verkada, Rhombus | Not planned | No cloud portal; discovery finds cameras on site. |
| Licences and editions | Sells the VMS by camera licences in editions with different features. | Table-stakes | Milestone, Genetec, Avigilon, Bosch BVMS, Hikvision HCP | Not planned | Amax is an internal product with no licences or editions. |
| Usage telemetry | Sends anonymous usage data to the vendor. | Common | Axis, Milestone | Not planned | Amax sends nothing home. |
| Migration from other VMSs | Imports cameras, users and footage from another VMS. | Differentiator | Qognify, Patriot | Not planned | Discovery adds cameras quickly; old footage stays on the old system until it ages out. |
| Long-term support releases | Keeps a slower release line with only security fixes. | Common | Milestone, Genetec | Not planned | One release line, updated often. |
| Sizing guidance | Tells admins how many cameras, streams and analytics a server can take. | Common | Bosch BVMS, Milestone, Manitou | Planned | The ai-benchmark command measures analytics capacity on the machine. Roadmap: v0.23, [23.2 Distributed servers](#232-distributed-servers). |
| Support bundle | Collects logs and settings, without secrets, into one file for support. | Common | Rhombus, Milestone | Planned | Roadmap: v0.26, [26.3 Fleet care](#263-fleet-care). |
| Client settings set centrally | Lets admins set client defaults and lock settings for roles. | Differentiator | Milestone | Planned | Roadmap: v0.23, [23.4 Shared views and wall workflow](#234-shared-views-and-wall-workflow). |
| In-product help | Explains each screen and setting in the app, with links to more detail. | Common | Rhombus, Milestone, Axis | Planned | Roadmap: v0.26, [26.1 Accessibility and localisation](#261-accessibility-and-localisation). |

### 2.16 Operator ergonomics

How fast, accurate and comfortable the client is to use over a long shift.

| Feature | What it does | Prevalence | Seen in | Amax status | Notes |
| --- | --- | --- | --- | --- | --- |
| Light and dark themes | Switches between light and dark themes or follows the system. | Common | Milestone, C-CURE IQ, Hikvision HCP | Have |  |
| High-contrast and large-text theme | Offers a high-contrast, larger-text theme for control rooms and low vision. | Common | Hikvision HCP | Planned | Roadmap: v0.26, [26.1 Accessibility and localisation](#261-accessibility-and-localisation). |
| Localisation | Shows the client in other languages with local date and time formats. | Table-stakes | Bosch BVMS, Milestone, Genetec, Dahua DSS | Planned | English only today. Roadmap: v0.26, [26.1 Accessibility and localisation](#261-accessibility-and-localisation). |
| Keyboard shortcuts | Gives keys for pages, tiles, layouts and alarm handling. | Table-stakes | Milestone, Genetec, Manitou | v0.19 | F5: page keys, tile keys, layout keys and alarm keys, none of which fire while typing. |
| Command palette | Finds pages, cameras, views and actions by typing, from anywhere. | Emerging | None of the surveyed products | v0.19 | F5: Ctrl or Cmd+K. |
| Shortcut sheet | Lists every shortcut by area on one key. | Common | Milestone, Genetec | v0.19 | F5: the ? key. |
| Visible focus | Shows clearly which tile or row has keyboard focus, in reading order. | Table-stakes | - | v0.19 | F5. A WCAG 2.2 requirement (2.4.7 and 2.4.11) rather than a product feature (own knowledge). |
| CCTV keyboard and joystick | Works with control-room keyboards and joysticks for camera call-up and PTZ. | Table-stakes | Milestone, Genetec, Bosch BVMS, Senstar | Planned | Roadmap: v0.23, [23.3 Video wall and control-room hardware](#233-video-wall-and-control-room-hardware). |
| Camera numbers for call-up | Gives cameras numbers that operators type to show them on a tile or monitor. | Table-stakes | Milestone, Genetec, Bosch BVMS | Planned | Roadmap: v0.23, [23.3 Video wall and control-room hardware](#233-video-wall-and-control-room-hardware). |
| Custom shortcuts | Lets users change shortcut keys. | Common | Milestone, Hikvision HCP | Planned | Roadmap: v0.23, [23.3 Video wall and control-room hardware](#233-video-wall-and-control-room-hardware). |
| Not relying on colour alone | Shows priority and state by colour, icon and word together. | Common | - | v0.19 | F1 priority badge. A WCAG 2.2 requirement (1.4.1) rather than a product feature (own knowledge). |
| Waiting-time counters | Shows how long each alarm has waited and the oldest wait in the queue header. | Common | Immix, SureView, Manitou | v0.19 | F1. |
| Reduced motion | Stops flashing and animation when the system asks for reduced motion. | Common | - | Partial | Map icons stop flashing when the system asks for reduced motion; the rest of the app hasn't been checked. WCAG 2.2 success criterion 2.3.3 (own knowledge). The rest: v0.26, [26.1 Accessibility and localisation](#261-accessibility-and-localisation). |
| Touch operation | Works fully by touch on tablets and phones. | Common | Verkada, Rhombus | Have |  |
| Controls shown only when usable | Hides or disables controls the user's role or the camera can't use. | Common | Senstar | Have |  |
| Event dock | Keeps recent events in a panel beside the wall without covering video. | Common | exacqVision, Milestone | Have |  |
| Confirmation for critical outputs | Asks before opening a gate or sounding a siren, with an optional second person. | Common | - | Planned | Buttons and outputs fire straight away. Roadmap: v0.20, [20.2 Custom roles and approvals](#202-custom-roles-and-approvals). |
| Safe layout changes | Asks before closing a view and offers undo. | Common | - | Planned | Close view deletes a view at once, with no undo. Roadmap: v0.23, [23.4 Shared views and wall workflow](#234-shared-views-and-wall-workflow). |
| Sticky notes | Leaves notes on a camera or view for other operators. | Emerging | Milestone | Planned | Roadmap: v0.24, [24.5 Shifts, handover and operator welfare](#245-shifts-handover-and-operator-welfare). |
| Sounds and colours per alarm type | Gives each priority or type its own sound and colour. | Common | Senstar, Genetec, Hikvision HCP | Partial | Rule pop-ups can play a sound and F1 colours priorities; there is no sound per priority. The rest: v0.24, [24.3 Alarm handling details](#243-alarm-handling-details). |
| Screen-reader labels | Names every control for screen readers. | Common | - | Partial | Main controls have labels; the audit found hover-only tile controls hidden from screen readers and too small to use. The rest: v0.26, [26.1 Accessibility and localisation](#261-accessibility-and-localisation). |

## 3. Coverage summary

Counts of features in each domain by Amax status. "Covered after v0.19" is Have plus v0.19 as a share of the features Amax intends to offer (all features except Not planned).

| Domain | Features | Have | Partial | v0.19 | Planned | Not planned | Covered after v0.19 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| [Device management and discovery](#21-device-management-and-discovery) | 31 | 11 | 9 | 1 | 4 | 6 | 48% |
| [Live monitoring and video wall](#22-live-monitoring-and-video-wall) | 42 | 15 | 9 | 0 | 17 | 1 | 37% |
| [Recording and storage](#23-recording-and-storage) | 28 | 11 | 4 | 1 | 10 | 2 | 46% |
| [Playback, investigation and search](#24-playback-investigation-and-search) | 36 | 11 | 7 | 0 | 15 | 3 | 33% |
| [Evidence, export and case management](#25-evidence-export-and-case-management) | 26 | 3 | 3 | 6 | 12 | 2 | 38% |
| [Video analytics and AI](#26-video-analytics-and-ai) | 36 | 15 | 3 | 0 | 13 | 5 | 48% |
| [Alarm and event management](#27-alarm-and-event-management) | 31 | 12 | 2 | 9 | 8 | 0 | 68% |
| [PSIM integration, correlation and workflows](#28-psim-integration-correlation-and-workflows) | 35 | 8 | 2 | 1 | 16 | 8 | 33% |
| [Situational awareness, maps and GIS](#29-situational-awareness-maps-and-gis) | 16 | 8 | 1 | 0 | 6 | 1 | 53% |
| [Incident management, reporting and dashboards](#210-incident-management-reporting-and-dashboards) | 18 | 0 | 1 | 8 | 8 | 1 | 47% |
| [Users, security, privacy and compliance](#211-users-security-privacy-and-compliance) | 51 | 10 | 14 | 3 | 22 | 2 | 27% |
| [Scalability, federation, failover and health](#212-scalability-federation-failover-and-health) | 17 | 4 | 2 | 3 | 8 | 0 | 41% |
| [Remote, web and mobile access](#213-remote-web-and-mobile-access) | 16 | 6 | 0 | 0 | 6 | 4 | 50% |
| [APIs, SDKs and extensibility](#214-apis-sdks-and-extensibility) | 14 | 7 | 1 | 0 | 4 | 2 | 58% |
| [Administration, deployment and licensing](#215-administration-deployment-and-licensing) | 24 | 8 | 2 | 1 | 6 | 7 | 53% |
| [Operator ergonomics](#216-operator-ergonomics) | 21 | 4 | 3 | 6 | 8 | 0 | 48% |
| **Total** | **442** | **133** | **63** | **39** | **163** | **44** | **43%** |

By prevalence:

| Prevalence | Features | Have | Partial | v0.19 | Planned | Not planned |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Table-stakes | 156 | 71 | 27 | 14 | 40 | 4 |
| Common | 211 | 44 | 30 | 22 | 94 | 21 |
| Differentiator | 52 | 14 | 4 | 2 | 20 | 12 |
| Emerging | 23 | 4 | 2 | 1 | 9 | 7 |

67 table-stakes features are Partial or Planned, and the roadmap below deals with all of them by v0.26. The 4 table-stakes features marked Not planned (ARC customer and keyholder records; Plug-in SDK; Hardware appliances; Licences and editions) are table-stakes for products sold commercially, as appliances or to ARCs, which Amax is not.

## 4. Roadmap after v0.19

Every Planned feature in section 2 belongs to one roadmap item, and every Partial feature names the item that finishes it. The order follows four rules:

1. Fix what an enterprise buyer checks first: identity, roles and audit (v0.20).
2. Never lose footage: resilience before scale (v0.21 before v0.23).
3. Build on what exists: PSIM depth (v0.24) extends F1 to F4, and the AI work (v0.25) extends the on-site search models.
4. Items inside a release are independent of each other, so they can ship in any order, and one that slips moves to a point release without holding up the rest.

| Release | Theme | Items | Planned features delivered | Partial features completed |
| --- | --- | ---: | ---: | ---: |
| [v0.20](#v020-enterprise-identity-and-governance) | Enterprise identity and governance | 6 | 19 | 6 |
| [v0.21](#v021-resilience-and-storage) | Resilience and storage | 9 | 16 | 9 |
| [v0.22](#v022-investigation-and-evidence) | Investigation and evidence | 6 | 28 | 11 |
| [v0.23](#v023-scale-video-wall-and-web) | Scale, video wall and web | 10 | 33 | 10 |
| [v0.24](#v024-psim-depth) | PSIM depth | 9 | 35 | 10 |
| [v0.25](#v025-ai-and-analytics) | AI and analytics | 7 | 20 | 4 |
| [v0.26](#v026-accessibility-compliance-and-fleet-care) | Accessibility, compliance and fleet care | 3 | 12 | 13 |

### v0.20 Enterprise identity and governance

Enterprise IT teams will not approve a security system that keeps its own passwords, has three fixed roles and stays out of their monitoring. Identity also comes first because later work depends on it: export approval, federation and shared views all need custom roles.

#### 20.1 Directory and single sign-on

**Why.** Directory sign-in is table-stakes in every enterprise VMS surveyed. Without it, leavers keep access until an admin removes them by hand.

**Delivers:** Directory sign-in (Active Directory, LDAP); Single sign-on (OIDC, SAML); Automatic user provisioning (SCIM); Temporary users; Passkeys and smart cards.

**Closes gaps in:** [Users, security, privacy and compliance](#211-users-security-privacy-and-compliance).

#### 20.2 Custom roles and approvals

**Why.** Three fixed roles can't separate export from playback, or door control from PTZ. Four-eyes approval and confirmation of critical outputs protect evidence and stop mistakes at gates and sirens.

**Delivers:** Four-eyes approval for export; Custom roles from fine-grained rights; Step-up sign-in for sensitive actions; Confirmation for critical outputs.

**Completes:** Export permission apart from playback; Partitions for separate teams.

**Closes gaps in:** [Evidence, export and case management](#25-evidence-export-and-case-management); [Users, security, privacy and compliance](#211-users-security-privacy-and-compliance); [Operator ergonomics](#216-operator-ergonomics).

#### 20.3 Session and account policy

**Why.** A fixed 30-day session and a per-address lockout fall short of Cyber Essentials user access control and the BS 5979 dormant-account check.

**Delivers:** Two-factor required by role; Dormant account review.

**Completes:** Account lockout and password policy; Session policy.

**Closes gaps in:** [Users, security, privacy and compliance](#211-users-security-privacy-and-compliance).

#### 20.4 Integration identity and API contract

**Why.** Integrations borrow user tokens today. Scoped keys, rate limits and a published specification make them safe to run and easy to support.

**Delivers:** Published API specification; API keys and service accounts; Rate limits per key.

**Completes:** Paging on large lists.

**Closes gaps in:** [APIs, SDKs and extensibility](#214-apis-sdks-and-extensibility).

#### 20.5 SIEM, syslog and metrics

**Why.** IT and security operations need the VMS in their SIEM and monitoring. IEC 62443 and the evidence rules both expect an audit trail that can't be quietly edited.

**Delivers:** Tamper-evident audit log; Log forwarding to a SIEM; Metrics for monitoring tools.

**Closes gaps in:** [Users, security, privacy and compliance](#211-users-security-privacy-and-compliance); [Scalability, federation, failover and health](#212-scalability-federation-failover-and-health).

#### 20.6 Certificates, keys and signed installers

**Why.** Self-signed certificates and unsigned installers block deployment on managed estates and weaken Cyber Essentials and Secure by Default claims.

**Delivers:** Hardware key storage; Code-signed installers.

**Completes:** Trusted server certificates.

**Closes gaps in:** [Users, security, privacy and compliance](#211-users-security-privacy-and-compliance); [Administration, deployment and licensing](#215-administration-deployment-and-licensing).

**Domains fully covered after v0.20:** none yet; the items above reduce the gaps in the domains listed.

### v0.21 Resilience and storage

Losing footage is the worst failure a VMS can have. Today a network outage leaves a permanent gap, a failed server stops recording, and a disk that drops out goes unnoticed. This release closes those holes before the system grows.

#### 21.1 Failover and redundant recording

**Why.** Every enterprise VMS surveyed can keep recording when a server fails. Amax is a single server with SQLite.

**Delivers:** Failover recording server; Redundant recording; Standby server for configuration and alarms.

**Closes gaps in:** [Recording and storage](#23-recording-and-storage); [Scalability, federation, failover and health](#212-scalability-federation-failover-and-health).

#### 21.2 Edge recording and backfill

**Why.** ONVIF Profile G backfill turns network outages from permanent gaps into short delays, using SD cards the cameras already have.

**Delivers:** Edge recording and backfill (ONVIF Profile G); Recording to the camera's card when the server is lost.

**Closes gaps in:** [Recording and storage](#23-recording-and-storage).

#### 21.3 Storage pools, tiers and archive

**Why.** One recordings folder limits how long footage can be kept and how much a site can grow. Tiers and S3 archive keep long retention affordable.

**Delivers:** Storage pools and tiers; Per-camera storage priority; Object storage archive (S3).

**Completes:** Event and metadata retention.

**Closes gaps in:** [Recording and storage](#23-recording-and-storage).

#### 21.4 Encryption of recordings at rest

**Why.** A stolen recordings disk is a reportable personal data breach under UK GDPR. Encrypting footage at rest removes that risk.

**Delivers:** Encryption of recordings at rest.

**Closes gaps in:** [Recording and storage](#23-recording-and-storage).

#### 21.5 Recording integrity and supervision

**Why.** The audit found that manual recordings are swept away on motion-recording cameras and that a lost disk goes unnoticed. Gap detection, disk and resource checks and self-tests catch failures before an incident does.

**Delivers:** Recording gap detection; Server resource monitoring; Scheduled self-tests.

**Completes:** Device supervision events; Manual and rule-triggered recording; Storage health; Overload protection for analytics.

**Closes gaps in:** [Device management and discovery](#21-device-management-and-discovery); [Recording and storage](#23-recording-and-storage); [Scalability, federation, failover and health](#212-scalability-federation-failover-and-health).

#### 21.6 Guaranteed delivery

**Why.** Webhooks and email are sent once and forgotten. An outbox with retries and visible status means an alarm notification is never silently lost.

**Delivers:** Guaranteed notification delivery.

**Closes gaps in:** [Alarm and event management](#27-alarm-and-event-management).

#### 21.7 Scheduled off-site backups

**Why.** Manual backups in the data folder are lost with the server. Scheduled copies elsewhere make recovery routine.

**Delivers:** Scheduled off-site backups.

**Completes:** Configuration backup and restore.

**Closes gaps in:** [Administration, deployment and licensing](#215-administration-deployment-and-licensing).

#### 21.8 Remote access resilience

**Why.** Remote video fails on strict networks without TURN, and one relay is a single point of failure.

**Delivers:** TURN fallback; Relay redundancy.

**Closes gaps in:** [Remote, web and mobile access](#213-remote-web-and-mobile-access).

#### 21.9 ONVIF breadth

**Why.** Media2 encoder settings, HTTP Digest and Profile M metadata are needed for current H.265 cameras and for analytics from any conformant camera.

**Completes:** Generic ONVIF driver (Profiles S and T); Remote camera configuration; ONVIF Profile M metadata.

**Closes gaps in:** [Device management and discovery](#21-device-management-and-discovery); [Video analytics and AI](#26-video-analytics-and-ai).

**Domains fully covered after v0.21:** none yet; the items above reduce the gaps in the domains listed.

### v0.22 Investigation and evidence

Footage is only useful if investigators can find it quickly and hand it over in a form UK police and courts accept. F2 incidents (v0.19) give the case container; this release fills in the playback, search and export tools around it.

#### 22.1 Timeline and synchronised playback

**Why.** Variable speed, frame step, next-event jumps and playing a whole view together are table-stakes for investigators.

**Delivers:** Camera-to-camera links; Variable speed, reverse and frame step; Jump to the previous or next event; Gap skipping; Frame previews while scrubbing; Loop a range.

**Completes:** Day picker; Synchronised multi-camera playback; Door and data events on the timeline; Detection overlays in playback.

**Closes gaps in:** [Live monitoring and video wall](#22-live-monitoring-and-video-wall); [Playback, investigation and search](#24-playback-investigation-and-search); [Video analytics and AI](#26-video-analytics-and-ai).

#### 22.2 Search tools

**Why.** Motion search in an area drawn afterwards, frame grids and saved searches let investigators work without knowing the time in advance.

**Delivers:** Line-crossing search after the event; Frame grid search; Saved and shared searches.

**Completes:** Motion search in a drawn area; Search result actions.

**Closes gaps in:** [Playback, investigation and search](#24-playback-investigation-and-search).

#### 22.3 Signed evidence exports

**Why.** UK police and courts expect original quality, a working player and proof that the footage is unaltered. A hash in the audit log is a start; signed exports with a player finish it.

**Delivers:** User watermark on live video; Signing recordings as they are written; Signed export with a standalone player; Multi-camera storyboard export; Export in a case bundle; Timestamp and camera name burned into exports; Export watermark; Password-protected exports; Export list with status.

**Completes:** BS EN 62676 video surveillance systems; Export integrity for evidence.

**Closes gaps in:** [Live monitoring and video wall](#22-live-monitoring-and-video-wall); [Recording and storage](#23-recording-and-storage); [Evidence, export and case management](#25-evidence-export-and-case-management); [Users, security, privacy and compliance](#211-users-security-privacy-and-compliance).

#### 22.4 Redaction and privacy

**Why.** Subject access requests under UK GDPR need other people's images hidden before disclosure. Redaction and governed unmasking make that a normal task.

**Delivers:** Redaction before release; Live anonymisation of people; Permission to lift privacy masks.

**Completes:** Privacy masks kept in exports; Subject access request workflow.

**Closes gaps in:** [Evidence, export and case management](#25-evidence-export-and-case-management); [Users, security, privacy and compliance](#211-users-security-privacy-and-compliance).

#### 22.5 Evidence lock and case files

**Why.** Investigations need footage held beyond normal retention with a reason and an end date, and documents kept with the case.

**Delivers:** Bookmark tags and categories; File attachments in incidents; Case retention and disposal; Footage restrictions.

**Completes:** Evidence lock (legal hold).

**Closes gaps in:** [Recording and storage](#23-recording-and-storage); [Playback, investigation and search](#24-playback-investigation-and-search); [Evidence, export and case management](#25-evidence-export-and-case-management); [Users, security, privacy and compliance](#211-users-security-privacy-and-compliance).

#### 22.6 Capture from live

**Why.** Operators expect a snapshot, bookmark or clip from a live tile in one action.

**Delivers:** Snapshot from a live tile; Quick bookmark and clip from live; Still image export.

**Closes gaps in:** [Live monitoring and video wall](#22-live-monitoring-and-video-wall); [Evidence, export and case management](#25-evidence-export-and-case-management).

**Domains fully covered after v0.22** (no Partial or Planned features left): Recording and storage; Evidence, export and case management.

### v0.23 Scale, video wall and web

Federation, walls and a web client let Amax run larger and multi-site estates. They come after v0.20 and v0.21 because shared views need custom roles and central monitoring needs resilient recording.

#### 23.1 Federation and multi-site

**Why.** Multi-site organisations need one view of every site's cameras, alarms and health, with users managed once.

**Delivers:** Multi-site overview map; Federation; Central users across sites; Connection state for each server.

**Completes:** Several servers in one client.

**Closes gaps in:** [Situational awareness, maps and GIS](#29-situational-awareness-maps-and-gis); [Scalability, federation, failover and health](#212-scalability-federation-failover-and-health); [Remote, web and mobile access](#213-remote-web-and-mobile-access).

#### 23.2 Distributed servers

**Why.** Large sites need several recording and streaming servers run as one system.

**Delivers:** Recording servers under one management server; Load-balanced streaming; Sizing guidance.

**Closes gaps in:** [Scalability, federation, failover and health](#212-scalability-federation-failover-and-health); [Administration, deployment and licensing](#215-administration-deployment-and-licensing).

#### 23.3 Video wall and control-room hardware

**Why.** Control rooms push cameras to numbered wall monitors and drive them with CCTV keyboards and joysticks.

**Delivers:** Video wall control; Rule-driven wall presets; Multicast to wall decoders; Kiosk wall client; CCTV keyboard and joystick; Camera numbers for call-up; Custom shortcuts.

**Completes:** Hardware-accelerated decoding.

**Closes gaps in:** [Live monitoring and video wall](#22-live-monitoring-and-video-wall); [Operator ergonomics](#216-operator-ergonomics).

#### 23.4 Shared views and wall workflow

**Why.** Views kept on one device don't follow an operator to another desk. Shared views, sequences and safer layout editing fix daily friction.

**Delivers:** Shared and role-based views; Tile history; Favourite cameras; Client settings set centrally; Safe layout changes.

**Completes:** Named views restored at sign-in; Hotspot tile; Tours and view sequences; Extra monitor windows; Distraction-free wall; Self-healing tiles.

**Closes gaps in:** [Live monitoring and video wall](#22-live-monitoring-and-video-wall); [Administration, deployment and licensing](#215-administration-deployment-and-licensing); [Operator ergonomics](#216-operator-ergonomics).

#### 23.5 PTZ management

**Why.** Saving presets, patrols and a lock with priority are table-stakes for PTZ cameras in control rooms.

**Delivers:** PTZ preset management; PTZ patrols; PTZ priority and lock.

**Closes gaps in:** [Live monitoring and video wall](#22-live-monitoring-and-video-wall).

#### 23.6 Fisheye and tile overlays

**Why.** Fisheye cameras are hard to use without dewarping, and operators need time and stream details on tiles.

**Delivers:** Fisheye dewarping; Stream diagnostics overlay.

**Completes:** Tile name, time and state overlays.

**Closes gaps in:** [Live monitoring and video wall](#22-live-monitoring-and-video-wall).

#### 23.7 Device onboarding

**Why.** CSV import and plain RTSP sources make large roll-outs and non-ONVIF devices practical.

**Delivers:** Device import from a spreadsheet; Plain RTSP and other non-ONVIF sources.

**Closes gaps in:** [Device management and discovery](#21-device-management-and-discovery).

#### 23.8 Map hierarchy and GIS

**Why.** Site, building and floor drill-down, outdoor maps and device control from the map are expected by control rooms and PSIM buyers.

**Delivers:** Map hierarchy; GIS outdoor maps; Alarm on the map; Incident markers on the map.

**Completes:** Control devices from the map.

**Closes gaps in:** [Situational awareness, maps and GIS](#29-situational-awareness-maps-and-gis).

#### 23.9 Web client

**Why.** A browser client reaches managers and guards who can't install software.

**Delivers:** Web client.

**Closes gaps in:** [Remote, web and mobile access](#213-remote-web-and-mobile-access).

#### 23.10 Mobile push and transcoding

**Why.** Phones need alarms pushed when the app is closed and video that works on poor connections.

**Delivers:** Push notifications; Transcoding for slow links.

**Closes gaps in:** [Remote, web and mobile access](#213-remote-web-and-mobile-access).

**Domains fully covered after v0.23** (no Partial or Planned features left): Scalability, federation, failover and health; Remote, web and mobile access.

### v0.24 PSIM depth

F1 to F4 (v0.19) give Amax a real alarm core: priority, lifecycle, incidents, KPIs and health. This release adds what control rooms and BS 8418 / BS EN 50518 monitoring expect on top of it: procedures, correlation, test mode, dispatch, shift handover and more site systems.

#### 24.1 Step-by-step procedures

**Why.** Branching procedures with recorded answers are the core of PSIM. Today the response plan is free text.

**Delivers:** Step-by-step procedures; Actions inside procedures; Site contacts and call lists; Incident types and custom fields.

**Closes gaps in:** [PSIM integration, correlation and workflows](#28-psim-integration-correlation-and-workflows); [Incident management, reporting and dashboards](#210-incident-management-reporting-and-dashboards).

#### 24.2 Correlation, flood control and test mode

**Why.** Correlation and flood control keep the queue readable during bursts. Test mode is required for BS 8418 sites.

**Delivers:** Multi-event correlation; Suppression and maintenance mode; Automatic incidents from correlated alarms.

**Completes:** Flood control and repeat counts.

**Closes gaps in:** [Alarm and event management](#27-alarm-and-event-management); [PSIM integration, correlation and workflows](#28-psim-integration-correlation-and-workflows).

#### 24.3 Alarm handling details

**Why.** Linked alarm clips, persistent sound, acknowledgement conditions and door tiles make alarm handling faster and harder to get wrong.

**Delivers:** Alarm clip saved with the alarm; Sound until acknowledged; Acknowledge conditions; Actions on acknowledgement.

**Completes:** Door and device tiles; Sounds and colours per alarm type.

**Closes gaps in:** [Live monitoring and video wall](#22-live-monitoring-and-video-wall); [Alarm and event management](#27-alarm-and-event-management); [Operator ergonomics](#216-operator-ergonomics).

#### 24.4 Dispatch, guard tours and load sharing

**Why.** Control rooms send responders and share alarms between operators; guard tours prove patrols happened.

**Delivers:** Dispatch and responder tracking; Guard tours; Operator availability and load sharing; Responder positions on the map.

**Completes:** Escalation to another user or group.

**Closes gaps in:** [Alarm and event management](#27-alarm-and-event-management); [PSIM integration, correlation and workflows](#28-psim-integration-correlation-and-workflows); [Situational awareness, maps and GIS](#29-situational-awareness-maps-and-gis).

#### 24.5 Shifts, handover and operator welfare

**Why.** Shift handover, the EN 50518 operator safety check and SIA licence records support staffed control rooms.

**Delivers:** Shift handover; Operator safety check; Daily activity and shift reports; Operator licence records; Sticky notes.

**Closes gaps in:** [PSIM integration, correlation and workflows](#28-psim-integration-correlation-and-workflows); [Incident management, reporting and dashboards](#210-incident-management-reporting-and-dashboards); [Users, security, privacy and compliance](#211-users-security-privacy-and-compliance); [Operator ergonomics](#216-operator-ergonomics).

#### 24.6 Access control depth and threat levels

**Why.** Cardholder photos, lockdown and threat levels are what PSIM buyers expect from an access integration.

**Delivers:** Cardholder photo check; Lockdown and threat levels; Camera blocking.

**Completes:** Avigilon ACM integration.

**Closes gaps in:** [PSIM integration, correlation and workflows](#28-psim-integration-correlation-and-workflows); [Users, security, privacy and compliance](#211-users-security-privacy-and-compliance).

#### 24.7 Protocols and site systems

**Why.** SIA DC-09, Modbus, BACnet, OPC UA, MQTT 5 with client certificates, intercom calls and talk-down bring the rest of the site's systems and the ARC into Amax.

**Delivers:** Two-way audio and talk-down; Arm and disarm intruder panels; Alarm receiver (SIA DC-09, Contact ID); Alarms out to an ARC; Building systems (Modbus, BACnet, OPC UA); Intercom call handling.

**Completes:** Camera inputs and outputs; IoT and environmental sensors; Perimeter detection systems.

**Closes gaps in:** [Device management and discovery](#21-device-management-and-discovery); [Live monitoring and video wall](#22-live-monitoring-and-video-wall); [PSIM integration, correlation and workflows](#28-psim-integration-correlation-and-workflows).

#### 24.8 SMS, voice and paging

**Why.** Out-of-hours responders need alarms by SMS, voice or an on-call service, not only by email or chat.

**Delivers:** SMS, voice and paging alerts.

**Closes gaps in:** [Alarm and event management](#27-alarm-and-event-management).

#### 24.9 Compliance KPIs and scheduled reports

**Why.** BS EN 50518 and BS 8418 set response-time targets over a rolling 12 months, and BS 5979 asks for monthly KPIs. F3 (v0.19) measures the times; this item reports them against the targets.

**Delivers:** Response-time compliance (EN 50518, BS 8418); Scheduled reports; PDF reports; Live supervisor dashboard; Response and resolution timers on incidents.

**Completes:** Door and access activity report; BS EN 50518 and BS 9518 alarm handling.

**Closes gaps in:** [Incident management, reporting and dashboards](#210-incident-management-reporting-and-dashboards); [Users, security, privacy and compliance](#211-users-security-privacy-and-compliance).

**Domains fully covered after v0.24** (no Partial or Planned features left): Live monitoring and video wall; Alarm and event management; PSIM integration, correlation and workflows; Situational awareness, maps and GIS.

### v0.25 AI and analytics

Amax already runs object detection and free-text search on site. This release adds what buyers now compare first, licence plate recognition, and uses the on-site models for summaries, natural-language alerts and cross-camera tracking, with no video leaving the site.

#### 25.1 Licence plate recognition

**Why.** Plate recognition is table-stakes for car parks, logistics yards and site entrances, and buyers compare it first.

**Delivers:** Licence plate recognition; Plate lists and alerts; Vehicle make, model and colour.

**Completes:** Plate search.

**Closes gaps in:** [Playback, investigation and search](#24-playback-investigation-and-search); [Video analytics and AI](#26-video-analytics-and-ai).

#### 25.2 On-site vision-language model

**Why.** A vision-language model on the server can describe clips, check alarms and match typed alert descriptions, with no video leaving the site.

**Delivers:** Search within clip summaries; Natural-language alerts; Alarm and clip summaries; Fall and climbing detection.

**Completes:** AI check of alarms before an operator sees them.

**Closes gaps in:** [Playback, investigation and search](#24-playback-investigation-and-search); [Video analytics and AI](#26-video-analytics-and-ai).

#### 25.3 Cross-camera tracking

**Why.** Click-to-track and journey views turn look-alike search into a route across the site, as Verkada, Avigilon and Coram already offer.

**Delivers:** Click to track across cameras; Journey view on a floor plan; Movement trails; Entry, exit, first and last seen.

**Closes gaps in:** [Playback, investigation and search](#24-playback-investigation-and-search).

#### 25.4 Search refinements

**Why.** Searching from an uploaded photo and grouping results by camera and confidence make large result sets usable.

**Delivers:** Search by uploaded photo.

**Completes:** Result grouping and confidence.

**Closes gaps in:** [Playback, investigation and search](#24-playback-investigation-and-search).

#### 25.5 Counting and occupancy

**Why.** People counting, occupancy, heatmaps, removed objects and tailgating are common analytics that the existing detector can support.

**Delivers:** Removed object; Tailgating at doors; People counting; Occupancy monitoring; Heatmaps.

**Closes gaps in:** [Video analytics and AI](#26-video-analytics-and-ai).

#### 25.6 Image health

**Why.** BS 8418 asks for reference images per camera and preset. Comparing live pictures against them finds moved, blurred or dark cameras.

**Delivers:** Image health against reference images.

**Completes:** BS 8418 remotely monitored systems.

**Closes gaps in:** [Video analytics and AI](#26-video-analytics-and-ai); [Users, security, privacy and compliance](#211-users-security-privacy-and-compliance).

#### 25.7 AI governance and assistant connector

**Why.** AI search must be auditable to show it is proportionate. A read-only MCP connector lets an approved assistant answer questions without an in-app chatbot.

**Delivers:** AI use audit; Read-only AI assistant connector (MCP).

**Closes gaps in:** [Video analytics and AI](#26-video-analytics-and-ai); [APIs, SDKs and extensibility](#214-apis-sdks-and-extensibility).

**Domains fully covered after v0.25** (no Partial or Planned features left): Playback, investigation and search; Video analytics and AI; APIs, SDKs and extensibility.

### v0.26 Accessibility, compliance and fleet care

F5 (v0.19) makes the client fully usable by keyboard. This release completes WCAG 2.2 AA and EN 301 549 conformance, adds the privacy and security records the UK and EU rules expect, and makes large camera fleets easier to look after. Accessibility faults found in testing are fixed in every release; this one finishes the conformance work and publishes the statement.

#### 26.1 Accessibility and localisation

**Why.** WCAG 2.2 AA and EN 301 549 conformance with a published statement, high-contrast and large-text themes, other languages and in-product help.

**Delivers:** In-product help; High-contrast and large-text theme; Localisation.

**Completes:** WCAG 2.2 AA and EN 301 549; Reduced motion; Screen-reader labels.

**Closes gaps in:** [Users, security, privacy and compliance](#211-users-security-privacy-and-compliance); [Administration, deployment and licensing](#215-administration-deployment-and-licensing); [Operator ergonomics](#216-operator-ergonomics).

#### 26.2 Privacy and security compliance

**Why.** Purpose and DPIA records, an audio switch, an NDAA camera check, a hardening guide, advisories and an SBOM support UK GDPR, the Surveillance Camera Code, Secure by Default and the EU Cyber Resilience Act.

**Delivers:** Hardening guide and posture score; Security advisories and SBOM; Per-camera audio recording switch; Purpose and DPIA record; NDAA section 889 camera check.

**Completes:** UK GDPR and ICO CCTV guidance; Surveillance Camera Code of Practice (12 principles); NCSC Secure by Default; IEC 62443 alignment.

**Closes gaps in:** [Users, security, privacy and compliance](#211-users-security-privacy-and-compliance).

#### 26.3 Fleet care

**Why.** Firmware upgrades, password rotation, device certificates and copied settings make hundreds of cameras manageable.

**Delivers:** Bulk firmware upgrade; Set up factory-new cameras; Health and inventory report; Support bundle.

**Completes:** Copy settings to many cameras; Firmware inventory; Bulk camera password rotation; Device certificate management; Cyber Essentials support; Updates.

**Closes gaps in:** [Device management and discovery](#21-device-management-and-discovery); [Incident management, reporting and dashboards](#210-incident-management-reporting-and-dashboards); [Users, security, privacy and compliance](#211-users-security-privacy-and-compliance); [Administration, deployment and licensing](#215-administration-deployment-and-licensing).

**Domains fully covered after v0.26** (no Partial or Planned features left): Device management and discovery; Incident management, reporting and dashboards; Users, security, privacy and compliance; Administration, deployment and licensing; Operator ergonomics.

## 5. Sources

The dossiers cite 420 distinct pages. The 342 that are product documentation, vendor pages or standards guidance are listed here, grouped by organisation. A further 78 trade-press, review and forum pages were used only to corroborate dates and claims and are not listed.

### Standards and guidance added from own knowledge

These are cited by title. They were not in the dossiers, so the rows that rely on them are marked "(own knowledge)".

- Information Commissioner's Office: guidance on video surveillance, including CCTV, under UK GDPR and the Data Protection Act 2018.
- Home Office: Surveillance Camera Code of Practice (12 guiding principles), issued under the Protection of Freedoms Act 2012.
- BS EN 62676 series: Video surveillance systems for use in security applications.
- BS 8418: Installation and remote monitoring of detector-activated CCTV systems. Code of practice.
- BS EN 50518: Monitoring and alarm receiving centre. BS 9518: Processing of alarm signals by an alarm-receiving centre.
- BS 5979: Remote centres receiving signals from alarm systems. Code of practice.
- BS 5839-1: Fire detection and fire alarm systems for buildings.
- US National Defense Authorization Act for Fiscal Year 2019, section 889, and the UK Cabinet Office statement of November 2022 on surveillance cameras at sensitive government sites.
- NCSC: Cyber Essentials requirements for IT infrastructure; Secure by Default principles; Software Security Code of Practice.
- IEC 62443-4-1 (secure product development lifecycle) and IEC 62443-4-2 (technical security requirements for components).
- NPCC and Home Office guidance on the retrieval of video evidence and digital imaging procedures for police use.
- W3C Web Content Accessibility Guidelines (WCAG) 2.2; ETSI EN 301 549, Accessibility requirements for ICT products and services.
- Regulation (EU) 2024/2847, the Cyber Resilience Act; Regulation (EU) 2024/1689, the AI Act.
- EEMUA Publication 191, Alarm systems: a guide to design, management and procurement; ANSI/ISA-18.2, Management of alarm systems.
- Security Industry Authority: licensing for public space surveillance (CCTV) operators.

### Standards and guidance cited in the dossiers

- <https://members.nsi.org.uk/?p=33853> (NSI Technical Bulletin 0018, BS 8418:2010 summary)
- <https://members.nsi.org.uk/?p=33867> (NSI Technical Bulletin 0029, BS 8418:2015 changes)
- <https://members.nsi.org.uk/?p=34300> (BS 8418:2015+A1:2017 remote-device amendment notice)
- <https://members.nsi.org.uk/?p=33816> (NSI Technical Bulletin 0050, BS EN 50518:2019 summary)
- <https://members.nsi.org.uk/?p=33843> (NSI Technical Bulletin 0006, BS 5979:2007)
- <https://knowledge.bsigroup.com/products/monitoring-and-alarm-receiving-centre-1/standard>
- <https://knowledge.bsigroup.com/products/installation-and-remote-monitoring-of-detector-activated-cctv-systems-code-of-practice>
- <https://www.fmj.co.uk/?p=136121> (BS 8418:2021 and police response)
- <https://www.leics.police.uk/SysSiteAssets/foi-media/leicestershire/policies/npcc-requirements-for-police-response-to-security-systems-20181.pdf>

### Genetec (Security Center, Mission Control, Clearance, Security Center SaaS)

- <https://www.genetec.com/product-releases/security-center-5-13> (Security Center 5.13 summary)
- <https://techdocs.genetec.com/r/en-US/Security-Center-Release-Notes-5.13.1.0>
- <https://www.genetec.com/product-releases/security-center-5-14>
- <https://www.genetec.com/product-releases/security-center-5-14-1>
- <https://www.genetec.com/product-releases/security-center-5-14-2>
- <https://techdocs.genetec.com/r/en-US/Security-Center-User-Guide-5.12/UI-component-overview>
- <https://techdocs.genetec.com/r/en-US/Security-Center-User-Guide-5.12/About-tiles>
- <https://techdocs.genetec.com/r/en-US/Security-Center-User-Guide-5.12/How-alarms-are-displayed-in-the-Security-Desk-canvas>
- <https://techdocs.genetec.com/r/en-US/Security-Center-User-Guide-5.12/Responding-to-alarms>
- <https://techdocs.genetec.com/r/en-US/Security-Center-User-Guide-5.12/Overview-of-the-Monitoring-task>
- <https://techdocs.genetec.com/r/en-US/Security-Center-User-Guide-5.12/Differences-between-Monitoring-and-Maps-tasks>
- <https://techdocs.genetec.com/r/en-US/Security-Center-User-Guide-5.12/About-dashboards>
- <https://techdocs.genetec.com/r/en-US/Security-Center-User-Guide-5.12/Editing-and-creating-tile-patterns>
- <https://techdocs.genetec.com/r/en-US/Security-Center-Administrator-Guide-5.13/Archiver-failover>
- <https://techdocs.genetec.com/r/en-US/Security-Center-Administrator-Guide-5.12/Setting-up-redundant-archiving>
- <https://techdocs.genetec.com/r/en-US/Security-Center-Administrator-Guide-5.12/Assigning-archiving-priorities-for-standby-servers>
- <https://techdocs.genetec.com/r/en-US/Security-Center-Administrator-Guide-5.14/Directory-failover-and-load-balancing>
- <https://techdocs.genetec.com/r/en-US/Security-Center-Administrator-Guide-5.12/Requirements-for-large-Federation-systems>
- <https://techdocs.genetec.com/r/en-US/Security-Center-Administrator-Guide-5.12/About-federated-entities>
- <https://resources.genetec.com/i/1028726/6> (Federation brochure, 2,500 sites claim)
- <https://techdocs.genetec.com/r/en-US/Security-Center-Administrator-Guide-5.13/What-is-fusion-stream-encryption>
- <https://techdocs.genetec.com/r/en-US/Security-Center-Administrator-Guide-5.13/Retrieving-video-recordings-from-units>
- <https://techdocs.genetec.com/r/en-US/Security-Center-Administrator-Guide-5.12/About-Cloud-Storage>
- <https://techdocs.genetec.com/r/en-US/Security-Center-Administrator-Guide-5.12/How-the-Security-score-widget-works>
- <https://techdocs.genetec.com/r/en-US/Security-Center-User-Guide-5.12/Exporting-video-in-G64x-format>
- <https://techdocs.genetec.com/r/en-US/Security-Desk-Getting-Started-Guide-5.14/Video-export-formats>
- <https://techdocs.genetec.com/r/en-US/Security-Center-User-Guide-5.12/Creating-incident-packages>
- <https://techdocs.genetec.com/r/en-US/Security-Center-User-Guide-5.12/Overview-of-the-Motion-search-task>
- <https://techdocs.genetec.com/r/en-US/Security-Center-User-Guide-5.11/On-tile-video-controls>
- <https://techdocs.genetec.com/r/en-US/Security-Center-Administrator-Guide-5.12/About-threat-levels>
- <https://techdocs.genetec.com/r/en-US/Security-Center-Administrator-Guide-5.13/Threat-level-scenario-Gunman>
- <https://techdocs.genetec.com/r/en-US/Security-Center-Administrator-Guide-5.12/Supported-map-objects>
- <https://techdocs.genetec.com/r/en-US/Security-Center-User-Guide-5.12/How-to-work-with-maps-in-Security-Center>
- <https://techdocs.genetec.com/r/en-US/Security-Center-Administrator-Guide-5.12/About-the-Unit-enrollment-tool>
- <https://techdocs.genetec.com/r/en-US/Security-Center-User-Guide-5.11/Configuring-joysticks>
- <https://techdocs.genetec.com/r/en-US/Security-Center-User-Guide-5.12/Switching-tasks-on-a-remote-monitor-using-your-keyboard>
- <https://techdocs.genetec.com/r/en-US/Security-Center-User-Guide-5.12/Overview-of-the-Remote-task>
- <https://techdocs.genetec.com/r/en-US/Security-Center-Administrator-Guide-5.13/Creating-event-to-actions>
- <https://resources.genetec.com/security-center-automation-tutorials/introducing-automation-in-security-center-5-13-1-2>
- <https://techdocs.genetec.com/r/en-US/Security-Center-Automation-User-Guide-5.13>
- <https://techdocs.genetec.com/r/en-US/Genetec-Mission-ControlTM-Administrator-Guide-3.2.0.0/Configuring-incident-types-for-Mission-Control>
- <https://techdocs.genetec.com/r/en-US/Genetec-Mission-ControlTM-Administrator-Guide-3.2.0.0/Configuring-dynamic-SOPs-for-Mission-Control>
- <https://techdocs.genetec.com/r/en-US/Genetec-Mission-ControlTM-Administrator-Guide-3.2.0.0/Mission-Control-incident-Automation-tab>
- <https://techdocs.genetec.com/r/en-US/Genetec-Mission-ControlTM-Deployment-Guide-3.1.3.0/Glossary-for-Mission-Control>
- <https://techdocs.genetec.com/r/en-US/Genetec-Mission-ControlTM-Administrator-Guide-3.1.3.0/Configuring-advanced-dispatch-for-Mission-Control-incidents>
- <https://genetec.com/products/operations/clearance> (Clearance)
- <https://www.genetec.com/product-releases/manage-evidence-faster-in-clearance> (Clearance)
- <https://www.genetec.com/a/privacy-protector>
- <https://techdocs.genetec.com/r/en-US/KiwiVisionTM-User-Guide-for-Security-Center-5.12.0.0/About-the-KiwiVision-Camera-Integrity-Monitor-module>
- <https://techdocs.genetec.com/r/en-US/KiwiVisionTM-User-Guide-for-Security-Center-5.12.0.0/Privacy-ProtectorTM-security-concepts-FAQ>
- <https://techdocs.genetec.com/r/en-US/Security-Center-Administrator-Guide-5.12/User-configuration-tabs>
- <https://techdocs.genetec.com/access/sources/dita/map?dita:id=teh1700339312581&ft:locale=en-US> (Genetec Web App User Guide TOC)
- <https://sc-webapp-help.genetec.com/en/EN/GWA/R_GWA_MapsProcessOverview.html>
- <https://www.genetec.com/press-center/press-releases/2025/02/genetec-introduces-cloudlink-210-industrys-first-multi-workload-cloud-managed-appliance>
- <https://apps.apple.com/us/app/genetec-mobile/id1434077217>
- <https://www.spot.ai/blog/genetec-review-2026> (competitor commentary)
- <https://www.acresecurity.com/blog/genetec-alternatives> (competitor commentary)
- <https://www.genetec.com/binaries/content/assets/genetec/press-releases/pr_eng_genetec-advances-investigation-speed-and-efficiency-with-built-for-enterprise-capabilities-in-security-center-saas_final.pdf>
- <https://www.genetec.com/press-center/press-releases/2025/09/genetec-delivers-faster-smarter-investigations-in-security-center-saas>
- <https://help.securitycentersaas.genetec.cloud/EN/HowFirmwareAndSoftwareUpdatesWork.html>
- <https://www.genetec.com/product-releases/security-center-saas-winter-roundup>
- <https://techdocs.genetec.com/r/en-US/Genetec-Mission-ControlTM-Administrator-Guide-3.1.3.0/Automation-workflow-design-for-Bomb-threat-incidents>
- <https://techdocs.genetec.com/r/en-US/Genetec-Mission-ControlTM-Administrator-Guide-3.2.0.0/How-do-collaborative-incidents-work-in-Mission-Control>
- <https://techdocs.genetec.com/r/en-US/Genetec-Mission-ControlTM-Administrator-Guide-3.1.3.0/Gas-leak-incidents>
- <https://techdocs.genetec.com/r/en-US/Genetec-Mission-ControlTM-Administrator-Guide-3.2.0.0/Incident-type-configuration-overview>
- <https://techdocs.genetec.com/r/en-US/Genetec-Mission-ControlTM-Administrator-Guide-3.1.3.0/Recipient-management-based-on-incident-location>
- <https://techdocs.genetec.com/r/en-US/Genetec-Mission-ControlTM-Administrator-Guide-3.2.0.0/Access-denied-incident-management>
- <https://techdocs.genetec.com/r/en-US/Genetec-Mission-ControlTM-Administrator-Guide-3.1.3.0/Goal-oriented-incident-configuration>
- <https://techdocs.genetec.com/r/en-US/Genetec-Mission-ControlTM-Administrator-Guide-3.0.6.0/Genetec-Mission-ControlTM-incident-Recipients-tab>
- <https://techdocs.genetec.com/r/en-US/Genetec-Mission-ControlTM-User-Guide-3.3.3.0>
- <https://techdocs.genetec.com/r/en-US/Genetec-Mission-ControlTM-User-Guide-3.3.3.0/Overview-of-the-Incident-monitoring-task>
- <https://techdocs.genetec.com/r/en-US/Genetec-Mission-ControlTM-User-Guide-3.3.3.0/Incident-details-in-the-incident-details-pane>
- <https://techdocs.genetec.com/r/en-US/Genetec-Mission-ControlTM-User-Guide-3.3.3.0/About-incident-ownership>
- <https://techdocs.genetec.com/r/en-US/Genetec-Mission-ControlTM-User-Guide-3.3.3.0/Map-features-for-Mission-Control>
- <https://techdocs.genetec.com/r/en-US/Genetec-Mission-ControlTM-User-Guide-3.3.3.0/Setting-up-incident-reminders-in-Mission-Control>
- <https://techdocs.genetec.com/r/en-US/Genetec-Mission-ControlTM-User-Guide-3.3.3.0/Following-standard-operating-procedures-for-incidents>
- <https://genetec.com/binaries/content/assets/genetec/training/en-mc-opt-001-course-outline.pdf>
- <https://www.genetec.com/product-releases/whats-new-in-mission-control-3-1>

### Milestone Systems (XProtect, Arcules, BriefCam, AI Bridge, Hafnia)

- <https://www.milestonesys.com/press-releases/comprehensive-updates-xprotect-briefcam-arcules/> (XProtect 2025 R2)
- <https://www.milestonesys.com/press-releases/press-release-r3-2025/> (XProtect 2025 R3)
- <https://www.milestonesys.com/press-releases/2026-r1-and-arcules-updates.md> (XProtect 2026 R1)
- <https://www.milestonesys.com/press-releases/xprotect-release-2026-r2/> (XProtect 2026 R2)
- <https://www.milestonesys.com/articles/xprotect-video-summarization-arcules-updates-and-more/>
- <https://www.milestonesys.com/recorded-webinars/recent-releases-product-roadmap.md>
- <https://doc.milestonesys.com/sc/pdf/2025r2/en-US/MilestoneXProtectSmartClient_UserManual_en-US.pdf> (Smart Client 2025 R2 user manual: What's new, timeline,  actions, alarms, smart map, video restrictions, keyboard shortcuts)
- <https://doc.milestonesys.com/2020R2/en-US/standard_features/sf_sc/sf_common/sc_featureoverview.htm>
- <https://doc.milestonesys.com/2025R1/en-US/standard_features/sf_sc/sf_investigate/current/sc_searchinginsc.htm>
- <https://www.milestonesys.com/articles/finding-video-evidence-in-XProtect.md>
- <https://doc.milestonesys.com/2025R1/en-US/standard_features/sf_sc/sf_viewing/sc_viewviewindependofmaintime.htm>
- <https://doc.milestonesys.com/latest/en-US/feature_flags/ff_managealarms/sc_workingwithalarms.htm>
- <https://doc.milestonesys.com/2024R2/en-US/feature_flags/ff_wall/sc_workingwithwalle.htm>
- <https://doc.milestonesys.com/latest/en-US/feature_flags/ff_wall/mc_configurewall.htm>
- <https://doc.milestonesys.com/2025R1/en-US/feature_flags/ff_incman/incman_sc_usage.htm>
- <https://doc.milestonesys.com/latest/en-US/feature_flags/ff_incman/incman_mc_incpropertiesexplained.htm>
- <https://doc.milestonesys.com/2024R1/en-US/standard_features/sf_sc/sf_player/scplayer_digitalsignatures.htm>
- <https://doc.milestonesys.com/2024R1/en-US/standard_features/sf_sc/sf_operation/sc_exportingevidence.htm>
- <https://doc.milestonesys.com/latest/en-US/wp_interconnect/milestone_interconnect_in_1.htm>
- <https://doc.milestonesys.com/latest/en-US/wp_fedarch/milestone_federated_architecture.htm>
- <https://doc.milestonesys.com/latest/en-US/standard_features/apigateway/overview/api_gway_introduction.htm>
- <https://doc.milestonesys.com/addons/pdf/2025r2/en-US/MilestoneXProtectAPIGateway_AdministratorManual_en-US.pdf>
- <https://www.milestonesys.com/support/for-developers/sdk/>
- <https://doc.milestonesys.com/latest/en-US/standard_features/sf_sc/sf_funda/sc_addonproductsraprev.htm> (Rapid REVIEW)
- <https://www.milestonesys.com/press-releases/kite/>
- <https://www.milestonesys.com/globalassets/materials/sections/arcus/arcus_eng_web.pdf> (Arcus, historical)
- <https://doc.milestonesys.com/2024R1/en-US/standard_features/sf_mc/sf_ui/mc_failoverservers_servers.htm>
- <https://doc.milestonesys.com/latest/en-US/wp_storage_arch/storage_architecture.htm>
- <https://doc.milestonesys.com/2024R1/en-US/standard_features/sf_mc/sf_mcnodes/sf_3devices/mc_giveuserspermissiontoliftprivacymasks_devices.htm>
- <https://doc.milestonesys.com/latest/en-US/feature_flags/ff_extendedprivacymasking/sc_workingwithprivacymasking.htm>
- <https://doc.milestonesys.com/2025R1/en-US/standard_features/sf_mc/sf_ui/mc_overallsecuritytabroles.htm>
- <https://doc.milestonesys.com/wp/pdf/en-US/ExternalIdentityProvider_2023-10.pdf>
- <https://doc.milestonesys.com/latest/en-US/feature_flags/ff_twostepverification/mobs_requirementsforuserstwostepverificationsetup.htm>
- <https://doc.milestonesys.com/latest/en-us/standard_features/sf_mc/sf_mcnodes/sf_5rulesandevents/mc_rulesandeventsexplained_rulesandevents.htm>
- <https://doc.milestonesys.com/latest/en-US/standard_features/sf_mc/sf_mcnodes/sf_2serversandhardware/mc_addhardware.htm>
- <https://www.milestonesys.com/support/help-and-documentation/system-requirements/xprotect-smart-client-2025-r3/>
- <https://www.milestonesys.com/press-releases/milestone-launches-vision-language-model/>
- <https://developer.nvidia.com/blog/building-ai-bridge-to-expand-vision-ai-adoption-to-every-industry>
- <https://doc.milestonesys.com/2024r2/fr-FR/standard_features/sf_webc/webc_preparevideoexporta.htm> (Web Client export)
- <https://forum.milestonesys.com/t/massive-login-overloads-management-server/8863>
- <https://milestonesys.com/technology-partner-finder/actuate/real-time-ai-threat-detection>
- <https://www.milestonesys.com/products/xprotect-video-summarization/>
- <https://www.milestonesys.com/press-releases/ai-built-for-security-operations/>
- <https://www.milestonesys.com/press-releases/2026-r1-and-arcules-updates/>
- <https://doc.milestonesys.com/AIB/Help/latest/en-US/feature_flags/ff_aibridge/aib_common_overview_arch.htm>
- <https://milestonesys.com/technology-partner-finder/advancis-software--services-gmbh/winguard-psim>
- <https://www.milestonesys.com/technology-partner-finder/sureview-systems/sureview-response>

### Motorola Solutions (Avigilon Unity, Avigilon Alta, Pelco)

- <https://www.avigilon.com/unity-video>
- <https://avigilon.com/acc> (Unity Video edition comparison table)
- <https://www.avigilon.com/products/acc/new-in-acc>
- <https://www.avigilon.com/vms/on-premise/system-requirements>
- <https://www.jdsecurity.com.au/blog/avigilon-unity-8-1-release/> (Unity 8.1)
- <https://www.motorolasolutions.com/content/dam/msi/docs/Focus_Of_Attention_ENG.pdf> (FoA colour legend)
- <https://www.jdsecurity.com.au/wp-content/uploads/2026/06/avigilon-appearance-search-datasheet.pdf>
- <https://help.avigilon.com/design4analytics/en-us/uad/unusual-activity-detection.htm> (host not reachable for fetch)
- <https://daywireless.com/avigilon/unusual-activity-detection.htm>
- <https://agathalai.github.io/ACC/HTML_ACC_CLIENT_ENTERPRISE/Content/ACCClient/Appendix/keyboard_commands_wkeys.htm> (ACC Client keyboard commands, third-party mirror)
- <https://manuals.plus/avigilon/h6a-dynamic-privacy-masks-setup-manual> (dynamic privacy masks)
- <https://www.motorolasolutions.com/newsroom/press-releases/inform-unifies-real-time-incident-response-security-operations.html>
- <https://events.avigilon.com/unity-video-8.7-visual-alerts>
- <https://www.motorolasolutions.com/newsroom/press-releases/motorola-solutions-expands-avigilon-enterprise-security-suite.html>
- <https://www.avigilon.com/cloud-connector-ecosystem>
- <https://www.avigilon.com/fs/documents/Avigilon-Unity-Integration-guide-with-LenelS2-OnGuard-alarm-integration.pdf>
- <https://agathalai.github.io/ACC/HTML_ACC_CLIENT_ENTERPRISE/Content/ACCClient/Setup/Camera_Settings/Compress-ImageRate_Smart.htm> (HDSM SmartCodec)
- <https://www.avigilon.com/fs/documents/avigilon-pro-camera-web-interface-user-guide-en.pdf> (Idle Scene Mode settings)
- <https://www.manualsdir.com/manuals/366363/avigilon-view.html?page=77> (Teach by Example)
- <https://avigilon.com/vms/cloud>
- <https://get.avigilon.com/vms-video-management-software>
- <https://beta-aware.docs.alta.avigilon.com/Releases/archive-beta/video/76b/rn-video765b.htm>
- <https://beta-aware.docs.alta.avigilon.com/Releases/archive-beta/video/78b/rn-video786b.htm>
- <https://www.motorolasolutions.com/newsroom/press-releases/motorola-solutions-at-isc-west-2026.html>
- <https://www.avigilon.com/products/ai-video-analytics/focus-of-attention>
- <https://www.avigilon.com/fs/documents/Immix-CS-Overview_9.26.22.pdf>
- <https://www.pelco.com/fs/documents/pelco-calipsa-integration-manual-immix-en.pdf>

### Axis Communications (Camera Station Pro and Edge, Case Insight)

- <https://www.axis.com/ftp/pub_soft/cam_srv/cam_station_pro/latest/relnote.txt>
- <https://help.axis.com/what-is-new-in-axis-camera-station-pro>
- <https://help.axis.com/en-us/axis-camera-station-pro>
- <https://whitepapers.axis.com/en/freetext-search-in-acs-pro>
- <https://help.axis.com/axis-camera-station-edge-feature-guide>
- <https://newsroom.axis.com/blog/edge-storage-sd-cards>
- <https://www.axis.com/products/axis-camera-station-pro>
- <https://www.axis.com/products/axis-case-insight>
- <https://help.caseinsight.axis.com/EN/User/resources/EN.AXIS%20Case%20Insight%20User%20Guide.pdf>

### Hanwha Vision (WAVE)

- <https://www.hanwhavision.com/us/products/product-details/Wisenet-WAVE>
- <https://www.hanwhavision.com/us/wisenet-wave-vms-release-notes>
- <https://support.hanwhavision.com/hc/en-001/articles/47257314480147-WAVE-How-to-Use-the-Failover-Feature>
- <https://support.hanwhavision.com/hc/en-001/articles/47257008211987-HealthPro-General-What-can-I-monitor-and-manage-with-HealthPro>
- <https://support.hanwhavision.com/hc/en-001/articles/47257087414291-How-secure-is-WAVE>
- <https://cdn.shopify.com/s/files/1/0273/7297/8236/files/Wisenet_Wave_Brochure.pdf>

### Network Optix (Nx Witness)

- <https://www.networkoptix.com/landing/gen-6-enterprise>
- <https://www.networkoptix.com/blog/new-and-improved-event-rules-overview>
- <https://www.networkoptix.com/blog/2025/01/09/foundational-changes-in-gen-6>
- <https://resources.vmsproxy.com/nx_vms_help/notifications_panel.html>
- <https://resources.vmsproxy.com/nx_vms_help/pan-temporal_timeline.html>
- <https://resources.vmsproxy.com/nx_vms_help/video_wall_management.html>
- <https://resources.vmsproxy.com/nx_vms_help/soft_triggers.html>
- <https://s3.amazonaws.com/resources.vmsproxy.com/nx_4.1_help/performing_smart_search.htm>
- <https://support.networkoptix.com/hc/en-us/articles/32895540770711-Monitor-System-health>
- <https://networkoptix.com/files/help/default/2/3/viewing_and_checking_the_validity_of_exported_vide.htm>
- <https://www.networkoptix.com/blog/vivotek-deep-search-plugin-now-available-for-nx-witness>
- <https://www.networkoptix.com/blog/nx-global-newsletter-2026-network-optix-june>
- <https://networkoptix.com/landing/nx-go>

### Bosch and Keenfinity (BVMS)

- <https://a.storyblok.com/f/292130204896374/461cc9d9fa/bvms_plus_13-1_data_sheet_enus_172685071627.pdf>
- <https://a.storyblok.com/f/292130204896374/fabe540ab2/bvms_prof_13-1_data_sheet_enus_172697501963.pdf>
- <https://knowledge.keenfinity-group.com/video-systems/article/which-feature-was-introduced-in-which-bvms-version>
- <https://knowledge.keenfinity-group.com/video-systems/article/release-notes-videoview-cloud-service>
- <https://blog.midches.com/blog/faster-investigations-with-metadata-driven-search-bvms-13.x-and-onward>
- <https://www.manualslib.com/manual/572928/Bosch-Vms.html?page=20>
- <https://manualmachine.com/bosch/bvms/17904785-operation-manual>
- <https://cdn.commerce.boschsecurity.com/public/documents/BVMS_12.3_Data_sheet_enUS_128328067339.pdf>
- <https://boschsecurity.com/sg/en/news/product-news/bvms-12-1>

### Hikvision (HikCentral Professional)

- <https://www.hikvision.com/en/newsroom/latest-news/2025/hikvision-launches-hikcentral-professional-v3-0-with-an-upgraded-clustering-architecture>
- <https://www.hikvision.com/hk/support/download/software/hikcentral-professional-v3-0-0>
- <https://www.hikvision.com/ph/newsroom/latest-news/2025/hikvision-transforms-hik-connect-6-and-hikcentral-professional-with-acuseek-ai-powered-video-search>
- <https://www.hikvision.com/en/newsroom/hiksnap/how-text-search-works-on-hikcentral-professional>
- <https://enpinfo.hikvision.com/hkwsen/unzip/20260202182557_39965_doc/HikCentral%20Professional%20V3.1.0%20Control%20Client_User%20Manual_V3.1.0_20260202.pdf>
- <https://www.viakom.cz/fileshare/products/manual/hik-prf/hikcentral%20professional%20v3.0.0%20control%20client_user%20manual_v3.0.0_20250328(29784).pdf>
- <https://www.hikvision.com/uk/products/software/HikCentral/hikcentral-professional-arc-solution>
- <https://www.hikvision.com/content/dam/hikvision/uk/marketing-portal/product-infographic/HikCentral-ARC-2.0-Infographic.pdf>
- <https://tpp.hikvision.com/Solution/SolutionDetail?Id=17&v=en>
- <https://tpp.hikvision.com/Solution/SolutionDetail?Id=205>

### Dahua (DSS)

- <https://www.dahuatech.com/about-dahua/news-events/news/product-launches/dahua-unveils-dss-v8.8:-a-full-series-evolution-with-all-new-dss-ultimate>
- <https://www.dahuatech.com/au/newsEvents/pressRelease/10168>
- <https://www.tssgroup.cz/buxus/docs/datasheety/Dahua%20DSS-Professional%20en%20datasheet%20V8.8.0.pdf>

### Hexagon (Qognify VMS, Situator, HxGN dC3, Octave Coda)

- <https://hexagon.com/company/newsroom/press-releases/2025/hexagon-unveils-new-portfolio-of-physical-security-solutions>
- <https://hexagon.com/company/newsroom/press-releases/2025/hexagon-launches-ai-enhanced-cloud-based-video-management-system>
- <https://partner-downloads.qognify.com/fileadmin/01DL/7.4.1/Manual/UsersGuide_EN.pdf>
- <https://www.octave.com/products/public-safety-physical-security/coda>
- <https://www.octave.com/coda-orchestrator>
- <https://hexagon.com/company/newsroom/press-releases/2025/octave-unveiledhexagon-reveals-name-for-potential-2026-company-spin-off>
- <https://www.qognify.com/solution/enterprise-incident-management/>
- <https://buildings.honeywell.com/us/en/brands/our-brands/lenels2/security-solutions/third-party-integration/oaap-partners/qognify-situator>
- <https://hexagon.com/products/hxgn-inservice>
- <https://bynder.hexagon.com/m/7a1cb3338143352c/original/Hexagon_SIG_HxGN_InService_product_sheet_EN_A4.pdf>

### Digifort

- <https://resources.seadan.com.au/resources/products/DGF-EN5108-V7/attachments/DGF-EN5108-V7_brochure_1.pdf>
- <https://buildings.honeywell.com/us/en/brands/our-brands/lenels2/security-solutions/third-party-integration/oaap-partners/digifort-smart-connect>
- <https://www.dipolnet.com/feature_comparison_table_of_digifort_software_versions_-_architecture_and_main_features_bib724_2.htm>

### exacqVision

- <https://buildstaging.exacq.com/products/promo/25H1>
- <https://direct.exacq.com/products/promo/26.0>
- <https://exacq.com/news.html>

### March Networks

- <https://www.marchnetworks.com/news/march-networks-makes-generative-ai-smart-search-commercially-available-at-isc-west-2025/>
- <https://marchnetworks.com/products/vms/command-client>

### Salient (CompleteView)

- <https://www.salientsys.com/salient-releases-completeview-v8-0-with-enhanced-search-for-faster-forensic-video-investigation/>
- <https://www.salientsys.com/products/latest-release/>
- <https://www.salientsys.com/salient-exchange-march-2025/>

### Verkada

- <https://verkada.com/blog/ai-powered-search>
- <https://verkada.com/blog/september-2024-launches>
- <https://www.verkada.com/uk/blog/ai-search-on-command-mobile-app/>
- <https://verkada.com/security-cameras/?=aihubpro>
- <https://www.verkada.com/blog/introducing-ai-powered-unified-timeline/>
- <https://www.verkada.com/de/updates/unified-timeline-improvements-september-2026/>
- <https://www.verkada.com/ca/blog/introducing-ai-powered-alerts/>
- <https://www.verkada.com/updates/introducing-operator-view/>
- <https://www.verkada.com/blog/product-updates-february-2026/>
- <https://www.verkada.com/blog/open-platform-updates-september-2026/>
- <https://www.verkada.com/updates/october-2025-product-updates/>
- <https://verkada.com/alarms/professional-monitoring>
- <https://www.verkada.com/blog/new-alarm-license-tiers>
- <https://verkada.com/blog/alarms-international-expansion>
- <https://www.verkada.com/guard-efficiency/>
- <https://help.verkada.com/en/articles/5715106-getting-started-with-verkada-guest>
- <https://verkada.com/blog/incident-management-in-command>
- <https://verkada.com/blog/scaling-natural-language-video-search-inside-verkadas-breakthrough>
- <https://help.verkada.com/en/articles/8371396-okta-scim-integration>
- <https://help.verkada.com/command/security/identity-providers/microsoft-entra-id>
- <https://help.verkada.com/verkada-cameras/sharing-video/share-a-cameras-live-stream>
- <https://help.verkada.com/en/articles/1561265-embed-a-camera-live-stream-in-a-website>
- <https://verkada.com/blog/verkada-contacts-multi-recipient-sharing>
- <https://help.verkada.com/verkada-cameras/configuration/view-and-edit-camera-settings/schedule-camera-firmware-updates>
- <https://help.verkada.com/en/articles/1143758-device-firmware-updates-integrity>
- <https://help.verkada.com/command/organization-settings/add-a-device-to-your-command-organization>
- <https://www.verkada.com/au/privacy/>
- <https://www.verkada.com/blog/a-closer-look-at-person-of-interest-only-face-search/>
- <https://help.verkada.com/en/articles/6326326-manage-your-licenses>
- <https://help.verkada.com/verkada-cameras/analytics/people-and-vehicle-motion-search>
- <https://help.verkada.com/en/articles/1132358-archive-recorded-video-footage>
- <https://www.verkada.com/updates/expedite-investigations-with-the-redesigned-history-player/>
- <https://help.verkada.com/en/articles/10592133-history-player-search-and-unified-timeline>
- <https://help.verkada.com/verkada-cameras/analytics/people-analytics/occupancy-trends>
- <https://verkada.com/blog/introducing-heatmaps-bounding-boxes>
- <https://help.verkada.com/verkada-cameras/analytics/create-camera-event-alerts/license-plate-of-interest-alerts>
- <https://help.verkada.com/verkada-cameras/analytics/vehicle-analytics/license-plate-recognition-overview-faq>
- <https://www.verkada.com/blog/ai-powered-activity-detection/>
- <https://www.verkada.com/blog/introducing-fighting-detection/>
- <https://www.verkada.com/ca/solutions/slip-and-fall/>
- <https://www.verkada.com/uk/blog/empowering-security-teams-on-the-go-with-govcloud-support-ai-voice-search/>

### Eagle Eye Networks and Brivo

- <https://www.een.com/video-search/>
- <https://developer.eagleeyenetworks.com/docs/video-search>
- <https://www.een.com/ja/blog/eagle-eye-networks-introduces-smart-video-search/>
- <https://www.brivo.com/?p=27397005>
- <https://www.een.com/product/cloud-vms-features/>
- <https://www.een.com/blog/eagle-eye-updates-the-architecture-of-proactive-safety/>
- <https://www.een.com/wp-content/uploads/2025/10/EE-AN092-Best-Practices-for-Eagle-Eye-Gun-Detection.pdf>
- <https://www.een.com/wp-content/uploads/2025/05/Eagle-Eye-License-Plate-Recognition-Data-Sheet.pdf>
- <https://www.een.com/product/cloud-vms-architecture/>
- <https://www.een.com/product/cm-features/>
- <https://www.een.com/wp-content/uploads/2022/06/EE-AN001-History-Browser-20220602.pdf>
- <https://support.een.com/portal/en/kb/articles/ee-an023-smart-video-search-in-the-enhanced-web-interface-of-the-eagle-eye-cloud-vms>
- <https://een.com/wp-content/uploads/2024/06/EE-AN028-Eagle-Eye-Embedded-History-Browser-and-Video-Downloads-20240628.pdf>

### Rhombus

- <https://support.rhombussystems.com/hc/en-us/articles/34763286490253-AI-Search>
- <https://support.rhombussystems.com/hc/en-us/articles/35084824057997-Rhombus-Relay>
- <https://rhombus.com/blog/rhombus-third-party-camera-integration-guide/>
- <https://rhombus.com/cameras/relay-connector/lite/>
- <https://rhombus.com/blog/console-updates-july-2026/>
- <https://rhombus.com/blog/alarm-monitoring-v3-flexible-powerful-built-to-scale/>
- <https://rhombus.com/blog/customize-your-dashboard-video-walls-more-june-update/>
- <https://downloads.rhombus.com/builds/RhombusVideoWall/windows/RhombusVideoWall-UserGuide.pdf>
- <https://support.rhombussystems.com/hc/en-us/articles/6007123997581-Interacting-with-the-Timeline>
- <https://apidocs.rhombussystems.com/docs/create-video-events>

### Spot AI

- <https://www.spot.ai/compare/review/axis-communications-review>
- <https://www.spot.ai/blog/spot-ai-introduces-first-video-ai-agents-for-the-physical-world-as-it-nears-100-million-in-funding-to-date>
- <https://www.spot.ai/iris>

### Ambient.ai

- <https://ambient.ai/blog/introducing-ambient-pulsar-agentic-physical-security>
- <https://www.ambient.ai/blog/ambient-access-intelligence-doors-with-issues-doors-unsecured>
- <https://info.ambient.ai/hubfs/One%20Pager%202025/Data%20Sheet/Ambient%20Access%20Intelligence%20-%20data%20sheet.pdf>
- <https://info.ambient.ai/hubfs/White%20Papers/WhitePaper-Cleared-Is-Not-Secured.pdf>

### Coram

- <https://www.coram.ai/platform>
- <https://www.coram.ai/weapon-detection>
- <https://help.coram.ai/en/articles/13545414-product-release-notes-january-2026>
- <https://help.coram.ai/en/articles/16803494-product-release-notes-august-2026>
- <https://help.coram.ai/en/articles/12444083-product-release-notes-september-2025>
- <https://help.coram.ai/en/articles/11907426-product-release-notes-july-2025>

### Lumana

- <https://lumana.ai/products/vms>

### Cisco Meraki

- <https://documentation.meraki.com/MV/Processing_Video/Sharing_Video>

### Johnson Controls (C-CURE IQ)

- <https://www.swhouse.com/Products/ccure-iq>
- <https://docs.johnsoncontrols.com/softwarehouse/api/khub/documents/_YHa8XW9SlSVC_Z8Fir8zw/content> (C•CURE IQ Security Client datasheet, 2023)
- <https://docs.johnsoncontrols.com/softwarehouse/api/khub/documents/OPUWhQVO8h4nBQFcthsfgQ/content> (C•CURE IQ brochure, 2026: Incident Workflows, Response Intelligence)
- <https://docs.johnsoncontrols.com/softwarehouse/api/khub/documents/cipXn66ILACPaC7NZrMlyQ/content> (C•CURE IQ brochure: geospatial, Security Intelligence)
- <https://docs.johnsoncontrols.com/softwarehouse/api/khub/documents/57UDBd6UBdKVVIWz~WhVvQ/content> (C•CURE IQ datasheet: Alarm/Spatial Intelligence, bubble Event Viewer)
- <https://accesscontrol.8bishopsgate.com/ccure/assets/help/CCUREIQHelp_en/ean1742815714783.html>

### LenelS2 (OnGuard)

- <https://buildings.honeywell.com/ca/en/products/by-category/access-control/software/onguard-monitor-browser-client>
- <https://buildings.honeywell.com/us/en/brands/our-brands/lenels2/security-solutions/third-party-integration/oaap-partners/valor-command-and-control>
- <https://buildings.honeywell.com/us/en/brands/our-brands/lenels2/security-solutions/third-party-integration/oaap-partners/hakimo-alarm-monitoring>
- <https://lenels2.com/en/media/OnGuard_Monitor_Datasheet_8_3_100124_tcm841-145170.pdf>

### Gallagher (Command Centre)

- <https://products.security.gallagher.com/security/au/en_AU/products/software/advanced-alarm-management/p/C12973>
- <https://security.gallagher.com/solutions/command-centre>
- <https://help.security.gallagher.com/smb/test-and-active/alarm-management>
- <https://help.security.gallagher.com/smb/smb-app/activity-and-incident-management/managing-alarm-incidents>

### AMAG (Symmetry)

- <https://amag.com/amag-technology-releases-symmetry-incident-management-and-expands-product-line/>

### Advancis (WinGuard)

- <https://advancis.net/products/winguard/?lang=en>

### Everbridge (Visual Command Center)

- <https://www.everbridge.com/wp-content/uploads/DS-VisualCommandCenter-Oct-2019-WEB.pdf>
- <https://www.everbridge.com/newsroom/article/everbridge-launches-visual-command-center-version-6-help-organizations-gain-common-operating-picture-risk/>

### Senstar (Symphony)

- <https://senstar.com/wp-content/uploads/Senstar_Symphony_Common_Operating_Platform_-TechSpecs_EN.pdf>
- <https://senstar.com/wp-content/uploads/Symphony_Datasheet_EN.pdf>
- <https://senstar.com/es/security-digest/integrating-perimeter-security-with-the-symphony-vms/>
- <https://senstar.com/wp-content/uploads/Appnote_NM_Symphony_Integration.pdf>

### SureView (Response)

- <https://buildings.honeywell.com/us/en/products/by-category/access-control/integrations/alarms-sureview-response>

### evalink (talos)

- <https://evalink.io/>

### Patriot

- <https://www.patriotsystems.com/>
- <https://www.permaconn.com/patriot-systems>

### Manitou (Bold Group)

- <https://www.boldgroup.com/manitou/>
- <https://dyzz9obi78pm5.cloudfront.net/app/image/id/66bfbfd4c1ff303df30df015/n/manitou-qr-alarm-handling-handling-an-alarm.pdf> (Manitou "Handling an Alarm")
- <https://dyzz9obi78pm5.cloudfront.net/app/image/id/66c3593e28b46b9d89051daf/n/manitou-qr-data-entry-action-pattern-commands.pdf> (Manitou "Action Pattern Commands")
- <https://manitou-knowledge-base.knowledgeowl.com/help/alarm-handling-training-guide>

### Other product documentation

- <https://securityandalarminternalkb.knowledgeowl.com/help/1403>

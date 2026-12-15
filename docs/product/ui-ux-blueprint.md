# Amax VMS UI and UX blueprint

This blueprint sets out how the Amax VMS client should look and behave as an operator product for video management (VMS) and physical security information management (PSIM). It is written for the Flutter client in `client/` as it stands at v0.18.4, and for the v0.19.0 features F1 to F6 (alarm priority and lifecycle, Incidents, Reports, Health, keyboard and command palette, audit).

How to read it:

- **Today** describes what the client does now, with file references, so each recommendation can be traced to code.
- **Target** describes what the client should do.
- "Must" means the product is unsafe or unfit for a control room without it. "Should" means operators of mature VMS and PSIM products expect it. "May" means optional.
- Figures from standards that are paywalled were taken from published summaries. Each such case is marked "(secondary source)". Treat them as design targets, not as compliance claims.
- Shortcut keys are written for Windows and Linux. On macOS, read Ctrl as Cmd unless the text says otherwise. Alt is the Option key.

Contents:

1. [Design principles](#1-design-principles)
2. [Users and jobs](#2-users-and-jobs)
3. [Information architecture](#3-information-architecture)
4. [Page blueprints](#4-page-blueprints)
5. [Alarm presentation system](#5-alarm-presentation-system)
6. [Design system](#6-design-system)
7. [Interaction patterns](#7-interaction-patterns)
8. [Accessibility checklist for Flutter](#8-accessibility-checklist-for-flutter)
9. [Microcopy guide](#9-microcopy-guide)
10. [Gap list](#10-gap-list)
11. [Sources](#11-sources)

---

## 1. Design principles

There are 29 principles in four groups. Each has four parts:

- **Rule**: what to do.
- **Source**: where the rule comes from.
- **In Amax**: what it means for Amax screens.
- **Check**: a test that can be measured or automated, so a reviewer can say yes or no.

### A. Attention and alarms

**P1. Colour means abnormal.**

- **Rule.** Draw normal states in neutral greys and plain text. Saturated colour is only for abnormal states, alarms and the operator's own selection.
- **Source.** ISA-101.01 high-performance HMI practice (secondary source). ASM Consortium, "Why gray backgrounds". HSE CHIS6 notes that at Milford Haven the alarms were poorly prioritised and the control room displays "did not help the operators to understand what was happening".
- **In Amax.** Today a camera that is online shows a green dot (`StateColors.normal`). Recording uses the same red as an alarm (`StateColors.recording` = `alarm`). The Normal priority stripe in the event dock uses brand navy (`priorityColor` in `screens/event_prefs.dart`). Target:
  - "Online" and "recording as planned" are neutral.
  - "Offline" and "Not recording" are abnormal and get the High colour or the offline grey with an icon.
  - Red is only for Critical alarms and critical health problems.
  - Green appears only in the "All working" indicator and in "recovered" messages.
- **Check.** Take a screenshot of Live, Focus and Health on a healthy system with no alarms. Apart from the green dot of "All working", it contains no pixels from any status hue. A lint rule allows status tokens only inside status components.

**P2. Never code by colour alone.**

- **Rule.** Code every status in at least three ways: colour, shape (icon) and a word. Position counts as a fourth.
- **Source.** WCAG 2.2 SC 1.4.1 Use of colour. NUREG-0700 Rev. 3 (coding guidance). ISA-101 (secondary source).
- **In Amax.** The F1 `PriorityBadge` carries colour, a distinct icon and a word. Today the event dock stripe and the Focus status cards rely on colour.
- **Check.** In a greyscale screenshot every status can still be told apart. Every status widget exposes its word through `Semantics`.

**P3. Ration the priorities: about 80/15/5.**

- **Rule.** Over a month, about 80% of alarms should be Low, 15% Normal, and 5% High or Critical. Critical alone should be no more than about 1%, kept for threats to life (fire, panic, call point).
- **Source.** EEMUA 191 as quoted by HSE CHIS6: "eg 5% high priority, 15% medium, and 80% low", with "about three priorities". ISA-18.2. Amax adds Critical as a small life-safety tier above EEMUA's three levels.
- **In Amax.** F1 makes priority a server setting per kind. F3 reports `by_priority`.
- **Check.** Reports shows the 30-day split against the 80/15/5 target. It warns when High plus Critical exceeds 10% or Low falls below 60%.

**P4. Keep the alarm rate humane, and detect floods.**

- **Rule.** For each operator position, aim for about 1 alarm per 10 minutes on average and no more than about 2. After a major upset, show no more than 10 alarms in the first 10 minutes. A flood starts when more than 10 alarms arrive in 10 minutes and ends when fewer than 5 arrive in 10 minutes.
- **Source.** HSE CHIS6 quoting EEMUA 191: "no more than one every ten minutes; and no more than ten displayed in the first ten minutes following a major plant upset". ISA-18.2 practice for flood thresholds (secondary sources: exida, ISA InTech, Emerson).
- **In Amax.** An alarm receiving centre (ARC) is staffed for throughput, so read the target as the unplanned load per position, not as a cap on the business. F3 provides `alarm_rate` as an average and a peak per 10 minutes. Flood mode is defined in section 5.5.
- **Check.** Reports plots the average and peak rate per 10 minutes, with reference lines at 1, 2 and 10. Flood mode starts and ends at the thresholds above, and a test with a fake clock proves it.

**P5. Every alarm needs a response.**

- **Rule.** If nobody needs to act, it is an event, not an alarm. Events go in the event log and search, not in the queue.
- **Source.** EEMUA 191 and ISA-18.2 both define an alarm as something that needs an operator response.
- **In Amax.** "Events I see" (the dock) and the alarm queue must stay separate concepts. F1 outcomes (dispositions) reveal nuisance alarms.
- **Check.** Over 30 days, any kind where 50% or more of resolved alarms are `false_*` or `duplicate` appears in Reports as "Often a false alarm", with links to tune the rule, lower the priority or snooze the source.

**P6. Answer what, where, how long and what next.**

- **Rule.** Every alarm and incident row answers four questions: what happened, where, how long it has been waiting, and what happens next (who has it and what to do).
- **Source.** Endsley (1995), situation awareness: perception, comprehension, projection.
- **In Amax.** An alarm row shows these fields:
  - kind, as a word and an icon;
  - camera, site or area;
  - start time and "Waiting 4 min";
  - owner and state, such as "Sam has this" or "Snoozed until 14:30".
- **Check.** A widget test proves all four fields are present at every density and breakpoint. On phones they may wrap but must not be dropped.

**P7. Bring the event to the operator.**

- **Rule.** When something happens, its video comes to the operator. Never make the operator hunt across tiles to find it.
- **Source.** CCTV monitoring research:
  - Howard et al. (2011): detection fell from about 84% with 9 screens to 64% with 16 (secondary source: SINTEF literature survey).
  - Wallace et al. (1997): performance falls as scenes are added.
- **Patterns.** Avigilon Focus of Attention, the Axis dynamic hotspot, and the Bosch BVMS Alarm Image window.
- **In Amax.**
  - The alarm detail shows live video and pre-alarm playback side by side.
  - Live can reserve an "Event tile" (section 4.1).
  - Focus is an exception overview.
- **Check.** No clicks are needed while the operator is on Live or Alarms: video of the alarm camera is on screen within 2 seconds of the server event, for Critical and High. On other pages it takes one click.

**P8. Never steal focus.**

- **Rule.** New alarms never take keyboard focus and never block input. The only modal surfaces are ones the operator opened.
- **Source.** WCAG 2.2 SC 3.2.1 and 3.2.2 (no change of context on focus or input) and SC 2.2.4 Interruptions (AAA). Nielsen's heuristic 3, user control and freedom.
- **In Amax.** Today `_onAlarmPopup` in `screens/shell.dart` pushes a modal `AlarmPopupDialog` with `barrierDismissible: false`. It must become the non-modal alarm pane (section 5.4).
- **Check.** In a widget test, type into a text field while 10 alarms arrive. No keystroke is lost and focus stays in the field.

**P9. Sound means act now.**

- **Rule.** Only alarms that need prompt action make a sound. Each priority has its own sound, with no more than four sounds in total. Every sound has a visual equivalent and a way to silence it.
- **Source.**
  - NUREG-0700 Rev. 3, section 1.3.11: no more than four simple signals; one meaning per signal; non-critical signals can be turned off.
  - IEC 60601-1-8, which gives priority-coded medical alarm sounds, as a precedent.
  - WCAG 2.2 SC 1.4.2.
- **In Amax.** Today `_onAlert` plays `SystemSound.alert`, throttled to once every 3 seconds, for everything. Section 5.6 replaces it.
- **Check.** A sound log is kept for the shift. Every sound in it matches a visible alarm of Normal priority or above. No sound ever plays without a visible alarm.

### B. Structure and navigation

**P10. Four levels, no more than three steps.**

- **Rule.** Organise screens as four levels: overview (L1), area (L2), detail (L3) and diagnosis (L4). Any L3 screen is one action from L1 or L2. Any L4 screen is no more than three actions from anywhere.
- **Source.** ISA-101 display hierarchy (secondary source). ASM guidelines 5.1 to 5.3: keep navigation simple and flat, and reach primary displays without a menu directory.
- **In Amax.** Section 3.2 maps the levels to pages.
- **Check.** The path table in section 3.2 is covered by integration tests. For example, "alarm, then playback at alarm time" takes two actions.

**P11. Recognition over recall.**

- **Rule.** Show options; don't make people remember them.
- **Source.** Nielsen's heuristic 6.
- **In Amax.**
  - The command palette shows each action's name and its shortcut.
  - Camera pickers show the name, group and a thumbnail.
  - Logical camera numbers are optional and always shown next to the name.
- **Check.** Every keyboard action also has a visible control: a button, menu item or palette entry. The palette finds actions by name and by common synonyms, such as "ack", "unlock" and "export".

**P12. Progressive disclosure.**

- **Rule.** Show the common case first. Put the rest one step away, and never only behind hover.
- **Source.** Nielsen Norman Group, progressive disclosure.
- **In Amax.**
  - Tiles show the name and status. Controls appear on selection, focus or hover.
  - Settings show essential fields, with "More options" below.
  - Today `HoverOnly` (`ui/widgets.dart`) hides controls by setting opacity 0 and `IgnorePointer`. The controls are still focusable and cannot be reached by touch (core-15).
- **Check.** A default screen shows no more than 7 primary actions. Every hidden control can be reached by keyboard and by touch.

**P13. Be consistent.**

- **Rule.**
  - One word per concept.
  - One icon per concept.
  - One severity ramp for alarms, health and faults.
  - Actions in the same place on every page.
- **Source.** Nielsen's heuristic 4. Shneiderman's rule 1.
- **In Amax.** Today the sign-in screen is titled "Sign in" but its button says "Log in", and the menu says "Log out" (`connect.dart`, `main.dart`). `faultColor` is a separate amber from the priority colours.
- **Check.** A copy lint against the word list in section 9.2. A single icon map in `ui/` with no inline `Icons.*` for status concepts.

**P14. Shape each surface to the role.**

- **Rule.** Show each person what they can do. Hide what they can never do, and explain what they cannot do right now.
- **Source.** ISO 9241-110, suitability for the task.
- **In Amax.**
  - Roles are viewer, operator and admin, plus per-user `camera_access`.
  - F1 says to hide actions the role can't use.
  - Admin items move into the Settings (gear) menu (section 3.1).
- **Check.** Per-role widget tests: a viewer never sees Acknowledge, and no visible control returns HTTP 403 for that role.

**P15. Keep the operator's place.**

- **Rule.** Changing page, opening detail, reconnecting or a server dropping out must not lose any of these:
  - the wall
  - the selection
  - the scroll position
  - the playback time
- **Source.** Nielsen's heuristic 3. ASM navigation guidance.
- **In Amax.**
  - Today leaving Live tears down the wall (core-14).
  - A fleet server that is down prunes its cameras from saved views (core-1).
  - Close view deletes the view with no undo (core-13).
- **Check.** Go from Live to Alarms and back. Tiles resume within 1 second, and the layout, selected tile and view are unchanged. Stop one fleet server: its tiles show "Server unreachable" and are not removed.

### C. Interaction

**P16. Keyboard first, pointer complete.**

- **Rule.** Every operator task can be done with the keyboard alone, with a pointer alone, and by touch.
- **Rule.** Single-key shortcuts fire only when their list or wall has focus. They can be turned off.
- **Source.** WCAG 2.2 SC 2.1.1, 2.1.4 Character key shortcuts, and 2.4.7. Milestone and Genetec keyboard and joystick conventions.
- **In Amax.** F5 adds the palette and keys. Section 7.4 gives the full map.
- **Check.** A scripted keyboard-only run of "acknowledge, resolve, add to incident, export" passes. A setting, Account > Keyboard > "Single-key shortcuts", turns letters off and leaves Ctrl and Alt shortcuts on.

**P17. Size targets for the job (Fitts).**

- **Rule.**
  - Desktop targets in Standard density are at least 40 × 40 px.
  - Touch targets are at least 48 × 48 dp.
  - Nothing is ever below 24 × 24 px.
  - Frequent and dangerous actions are not neighbours.
- **Source.** Fitts (1954). WCAG 2.2 SC 2.5.8 Target size (minimum). Material 3.
- **In Amax.** Today hover buttons on tiles are 30 px (core-15).
- **Check.** Flutter's `androidTapTargetGuideline` passes in Touch density. A custom 40 px guideline test passes in Standard density.

**P18. Few choices at once (Hick–Hyman).**

- **Rule.** A decision point offers no more than 7 outcomes, most likely first. Longer lists get search.
- **Source.** Hick (1952) and Hyman (1953).
- **In Amax.** F1 ships 6 default outcomes and allows up to 30.
- **Check.** The Resolve dialog shows no more than 7 outcomes. Any beyond that sit under "More outcomes", with search.

**P19. Undo, don't ask.**

- **Rule.** Reversible actions happen at once and offer Undo for at least 10 seconds. "Are you sure?" is only for actions that cannot be undone.
- **Source.** Nielsen's heuristics 3 and 5. Shneiderman's rule 6, permit easy reversal.
- **In Amax.** Today the Acknowledge dialog asks "Acknowledge this alarm?" (`_AckDialog` in `screens/alarms.dart`). Target: acknowledge at once, with the note field inline in the detail pane. Section 7.8 lists the treatment for every action.
- **Check.** A test lists every reversible action and asserts it opens no confirmation dialog and shows Undo.

**P20. Confirm physical actions.**

- **Rule.** Any action that changes the physical world needs an explicit confirmation. This covers unlocking a door, opening a barrier, firing a relay or output, sounding a siren, and arming or disarming.
- **Rule.** The confirmation names the device and the effect, puts initial focus on Cancel, and logs who confirmed. A site may also require a second person for chosen outputs.
- **Source.** NUREG-0700 Rev. 3 soft-control guidance, which asks for confirmation of critical actions. PSIM practice: HikCentral arming control and Genetec Mission Control procedures.
- **In Amax.** Door unlock already confirms (`'Unlock ${d.name}?'` in `screens/doors.dart`). Action buttons and relays do not.
- **Check.** A widget test fails if any call to an output, door or relay endpoint is reachable without `PhysicalActionDialog`. No single-key shortcut triggers a physical action.

**P21. Prevent errors.**

- **Rule.** Make wrong input impossible or obvious before it is sent.
- **Source.** Nielsen's heuristic 5. Shneiderman's rule 5.
- **In Amax.**
  - Time ranges cannot end before they start.
  - The forward picker lists only users who can see the camera, matching F1's server rule.
  - Export shows an estimated size and duration.
  - Bulk acknowledge shows how many alarms of each priority it covers.
- **Check.** No form in the client can send a request that the server rejects with HTTP 400 for a reason the client could have checked.

**P22. Errors say what happened and what to do.**

- **Rule.** Every error message has three parts:
  - what happened, in plain words;
  - why, if it is known;
  - the next step.
- **Source.** Nielsen's heuristic 9. GOV.UK Design System, error messages.
- **In Amax.** Today an expired session (HTTP 401) shows "Not allowed" on every tile (core-16). It should show one banner: "Your session has ended. Sign in again."
- **Check.** HTTP 401, HTTP 403, offline, timeout and server error each have their own message and action (section 9.4).

**P23. Close the loop.**

- **Rule.** When a task finishes, say what happened and move to the next task.
- **Source.** Shneiderman's rule 4, design dialogs to yield closure.
- **In Amax.** After Resolve:
  - a toast says "Resolved: False alarm. Undo";
  - selection moves to the next waiting alarm with the highest priority;
  - a screen reader announces it.
- **Check.** A widget test covers the selection move and the announcement.

### D. Feedback and environment

**P24. System status is always visible.**

- **Rule.** Every page and breakpoint shows three things: whether the client is connected, whether the system is healthy, and how many alarms are waiting.
- **Source.** Nielsen's heuristic 1.
- **In Amax.** The top bar shows the alarm pill, the Health indicator (F4) and the Live chip. On phones these move into the app bar. Each tile shows one of these states:
  - Connecting
  - No video
  - Offline since 02:10
  - Not recording
  - Playback 14:03
- **Check.** A screenshot test at each breakpoint finds all three indicators.

**P25. Fast enough to trust.**

- **Rule.** Timing targets:

  | Event | Target |
  |---|---|
  | Response to input | Within 0.1 s |
  | A page | Within 1 s |
  | Anything over 10 s | Shows progress with Cancel |
  | Alarm shown after the server event | Within 2 s |
  | Display call-up | About 1 s on average, never over 3 s |

- **Source.**
  - Nielsen (1993), response-time limits.
  - ASM guideline 5.5, display call-up.
  - Bosch BVMS data sheet: event under 1 s, alarm shown under 2 s.
- **In Amax.** Today the whole shell sits under `ListenableBuilder(board)` and rebuilds every page on each change (core-3).
- **Check.**
  - A benchmark: 64 tiles at 20 events per second, with p95 frame build and raster time under 16 ms.
  - A timing test measures from event to alarm row.

**P26. Make time explicit.**

- **Rule.**
  - Queues use relative times ("Waiting 4 min").
  - Evidence uses absolute times with the date and time zone.
  - Recorded video shows the recording's own timestamp.
- **Source.** Evidential practice: the Home Office CCTV Operational Requirements Manual, and BS EN 62676-4 on time accuracy. Amax's Camera clocks feature.
- **In Amax.** The playback overlay, incident report and CSV exports carry the time-zone offset.
- **Check.** Golden tests show "13 Dec 2026 14:02:31 GMT" in the playback overlay and an ISO 8601 offset in CSV.

**P27. Ergonomics for a dark room.**

- **Rule.** Offer a Control room theme:
  - low overall luminance;
  - no large bright areas;
  - body text between 10:1 and 15:1 contrast, with no pure white;
  - alarm colours that stay legible without glare.
- **Rule.** Advise sites to light rooms properly rather than run them dark.
- **Source.**
  - ISO 11064-6:2005 (control centre environment).
  - EN 12464-1 via the Glamox control room guide: about 300 lux for surveillance stations, dimmable (secondary source).
  - The ASM "Why gray backgrounds" paper: dark rooms reduce alertness on long shifts; light grey displays suit well-lit rooms.
- **In Amax.** Section 6.2 adds the theme. Light remains the default for offices.
- **Check.** In the Control room theme:
  - No surface covering more than 10% of the window has a relative luminance above 0.03.
  - Primary text contrast is between 10:1 and 15:1.
  - Secondary text contrast is at least 5.5:1.

**P28. Motion with meaning.**

- **Rule.**
  - Animate only to show a change of state or place.
  - Animations last 100 to 300 ms.
  - Nothing flashes more than 3 times a second.
  - Only the Critical strip icon pulses, at 1 Hz, and not when reduced motion is on.
- **Source.** WCAG 2.2 SC 2.3.1, 2.3.3 and 2.2.2. NUREG-0700 Rev. 3, section 1.3.10: no more than two flash rates, and only small areas flash.
- **In Amax.** Today `disableAnimations` is honoured only in `maps.dart`.
- **Check.**
  - A test sets `disableAnimations` and asserts that no `AnimationController` runs.
  - A lint flags animation periods under 333 ms.

**P29. Accessible by default: WCAG 2.2 AA.**

- **Rule.** Every screen meets WCAG 2.2 AA where it applies to a native app.
- **Source.** WCAG 2.2.
- **In Amax.** Section 8.
- **Check.** The section 8 checklist runs in CI with Flutter's accessibility guideline matchers. A manual screen-reader pass is done each release.

---

## 2. Users and jobs

Amax has three roles today: viewer, operator and admin, each with per-user camera access. The table maps the six kinds of user onto those roles.

### 2.1 Who uses Amax

| User | Where they work | Amax role | Main devices | Pages they live in |
|---|---|---|---|---|
| **Operator** (site control room or ARC) | A desk with 2 to 6 monitors in a dimmed room. Shifts are 8 to 12 hours. Uses a headset and phone. | operator | Desktop with keyboard, mouse and optionally a CCTV joystick | Alarms, Live, Focus, Doors, Maps |
| **Supervisor** | The same room, or on call | operator today, admin for some tasks (gap G38) | Desktop and phone | Alarms (all operators), Reports, Health, Incidents |
| **Investigator** | Office, after the event | operator (viewer cannot export) | Desktop | Search, Playback, Incidents |
| **Administrator or installer** | On site or remote. Often a third-party installer. | admin | Laptop, sometimes a tablet on site | First-run setup, Settings, Health, Audit log |
| **Mobile responder** (patrol, keyholder, manager) | Walking the site, or at home at night | operator or viewer | Phone | Alarms, Live (single camera), Doors |
| **Viewer** (reception, management, police liaison) | Office or front desk | viewer | Desktop or tablet | Live, Playback |

### 2.2 Jobs to be done

| User | Job | What success looks like | What the UI must give them |
|---|---|---|---|
| Operator | Notice an alarm and acknowledge it in priority order | Critical alarms acknowledged within 30 s in 80% of cases and within 60 s in 98.5%. Others within 90 s and 180 s. These are the BS EN 50518 ARC targets, used here as defaults (secondary source: NSI). | A sorted queue, sound by priority, a critical strip, one-key acknowledge, waiting timers |
| Operator | Check whether an alarm is real | A decision within a minute, with pre-alarm video | Live and pre-alarm playback in the alarm detail, linked cameras, the map location |
| Operator | Follow the procedure and record the outcome | Every resolved alarm has an outcome and a note where needed | Inline note, Resolve with outcome (F1), procedure text (gap G43) |
| Operator | Respond: call, dispatch, unlock, talk down | The right action on the right device, logged | Door and output actions with confirmation, two-way audio, contacts |
| Operator | Hand over at shift change | The next operator knows what is open | Shift handover summary (gap G42), Incidents list, In hand list |
| Operator | Watch cameras when nothing is happening | Attention is kept on what matters | Focus overview, Event tile, a limited tile count (P7) |
| Supervisor | See load and step in | No alarm waits past its escalation time | Escalation (F1), waiting by operator, Forward, Reports (F3) |
| Supervisor | Review quality | False-alarm rate falls; nuisance sources are fixed | Reports by outcome, kind and camera (F3), the nuisance list (P5) |
| Investigator | Find footage of an event | Found in minutes, not hours | Search by time, camera, object and attribute; timeline markers; thumbnails |
| Investigator | Build an evidence pack | An export that can be verified, with a chain of custody | Incidents (F2), export with SHA-256, Check an exported clip, Audit (F6) |
| Administrator | Install and set up a site | Cameras recording within an hour of first boot | First-run setup, device discovery, recording defaults, Health |
| Administrator | Keep the system healthy | Problems found before users notice | Health (F4), `health.*` events into rules, backup status |
| Administrator | Control access | Least privilege, with an audit trail | Users, camera access, two-factor sign-in, Audit log (F6) |
| Mobile responder | Get told, see, act | Confirm the alarm on the phone in under 30 s | Push notification, alarm card with clip, one-tap claim, door unlock with confirmation |
| Viewer | Watch a few cameras | Opens straight to their view | A remembered view, no admin noise, clear "you can't do this" messages |

### 2.3 Design consequences

- **Operators come first.** Where an operator's needs conflict with anyone else's, the operator wins on operator screens. Admin convenience never adds noise to the Alarms or Live pages.
- **The supervisor is a missing role.** Supervisors need to see and reassign other operators' alarms and read Reports without full admin rights. Until a supervisor role exists (gap G38), these abilities depend on admin.
- **Installers are occasional users.** Settings must be learnable with no training. Use plain words, task-shaped Setup tiles and a search field (gap G46).
- **Phones are for responding, not monitoring.** The phone layout optimises for claim, look and act, not for walls of tiles.

---

## 3. Information architecture

### 3.1 Navigation model

**Top-level pages.** Seven pages, in a fixed order. Each page keeps its slot number even when it is hidden, so `Alt+6` always means Doors. F5 specifies "nav order"; this blueprint asks for **stable slots**, so muscle memory survives a site that has no access control.

| Slot | Page | Shortcut | Shown when | Level | Phone |
|---|---|---|---|---|---|
| 1 | Live | `Alt+1` | Always | L2 | Bottom bar |
| 2 | Focus | `Alt+2` | Always | L1 | More |
| 3 | Alarms | `Alt+3` | Role is operator or admin, or viewer with alarms visible | L2 | Bottom bar |
| 4 | Incidents (new, F2) | `Alt+4` | Role is operator or admin | L3 and L4 | Bottom bar |
| 5 | Search | `Alt+5` | A search source exists (today's `_Page.search` rule) | L4 | More |
| 6 | Doors | `Alt+6` | An access system is configured | L2 | Bottom bar (replaced by Search if there are no doors) |
| 7 | Maps | `Alt+7` | At least one map exists | L2 | More |

Today `enum _Page { live, focus, alarms, search, doors, maps }` in `screens/shell.dart` has no Incidents. Search, Doors and Maps appear only when their sources exist. Incidents goes between Alarms and Search, as F2 specifies.

**macOS.** F5 allows `Ctrl+digit` for pages on macOS. That clashes with `Ctrl/Cmd+1..4`, which sets the Live layout. Use `Option+digit` for pages on every platform. Shortcuts are ignored while a text field has focus, so the characters Option types in text are not affected.

**Top bar, right-hand side.** The order is fixed and the same on every page.

```
[ ◆ 1  ▲ 2  ● 3  waiting ]  [ ● All working ]  [ Live ]  [ ⚙ ]  [ SM ]
  alarm pill (by priority)    health (F4)        link     menu   account
```

| Item | Content | Action |
|---|---|---|
| Alarm pill | Waiting counts per priority, each with its own icon. The pill is neutral when nothing is waiting. It takes the colour of the highest waiting priority. | Opens Alarms with the "Waiting" filter |
| Health indicator (F4) | A dot and a word: "All working", "2 warnings" or "1 critical" | Opens Health |
| Live chip | "Live", "Reconnecting…" or "Offline 2 min" | Menu with "Reconnect now". Replaces today's separate Refresh button. |
| Settings (gear) menu | System items, listed below | |
| Account menu (initials) | Personal items, listed below | |

Today one account `PopupMenu` mixes personal and system items. Split it as follows.

| Settings (gear) menu: about the system | Account menu: about me and this computer |
|---|---|
| Reports (F3, operator and admin) | Appearance: System, Light, Dark, Control room (new) |
| Health (F4) | Density: Touch, Standard, Compact (new) |
| Audit log (F6, admin) | Live video engine |
| Server settings (admin) | Save data |
| Check an exported clip | Show analytics outlines |
| Servers (fleet) | Events I see |
| Open view in new window | Sounds and quiet mode (new, section 5.6) |
| | Keyboard shortcuts (`?`) and "Single-key shortcuts" switch |
| | Change my password, Two-factor sign-in |
| | Sign out |

**Settings structure.** Today Settings has a Setup tiles page and 12 tabs. Group the tabs by task and add search (gap G46):

| Group | Tabs |
|---|---|
| Setup | Setup tiles (today's landing page) |
| Cameras and recording | Devices, Recording schedules, Camera clocks |
| Alarms and rules | Alarm handling (F1), Event defaults, Rules |
| People | Users, Email groups |
| Connections | Integrations, Webhooks |
| System | System, Backup, Audit log (F6) |

### 3.2 Display hierarchy (ISA-101 levels)

| Level | Purpose | Amax screens | Reached from | Steps |
|---|---|---|---|---|
| **L1 Overview** | "Is anything wrong, and where?" at a glance, all sites | Focus, Health, top-bar alarm pill and Health indicator | Always visible (top bar), or `Alt+2` | 0 to 1 |
| **L2 Area** | One site, area or wall: what is happening here | Live wall, Maps, Doors list, Alarms queue | L1 tile or pill, page shortcut | 1 |
| **L3 Detail** | One object and everything about it | Camera page (live, PTZ), alarm detail, door detail, incident detail | Selecting in L2; palette "Open camera …" | 1 from L2 |
| **L4 Diagnosis and investigation** | History, evidence, configuration | Playback and timeline, Search, Audit log, device settings, server log | L3 action ("Play recording", "Search near this time") | 1 from L3 |
| Analysis (outside the hierarchy) | Trends over days and weeks | Reports | Gear menu, Alarms toolbar | |

**Required paths.** Integration tests should cover each of these (P10).

| From | To | Actions |
|---|---|---|
| A new Critical alarm, any page | Alarm detail with live video | 1 (strip "Open") |
| Alarm detail | Playback at alarm start minus 10 s | 1 ("Play recording", `P`) |
| Playback selection | Incident with the clip attached | 2 ("Add to incident", pick) |
| Health problem "Camera offline" | That camera's settings | 1 ("Open camera") |
| Focus card | Camera page | 1 |
| Map device | Camera, door or alarm detail | 1 |
| Search result | Playback at that moment | 1 |

**Linked views ("yoking").** When an alarm is selected, the alarm detail, video pane and map pane all follow it. This is ASM guideline 5.6, and also how Genetec Mission Control and HikCentral Alarm Center work. When a camera is selected on a map, the selected Live tile may follow if the operator turns on "Follow map selection".

### 3.3 Breakpoints

Align with the Material 3 window size classes. Today the shell switches at 600 px (top bar instead of bottom navigation) and 900 px ("wide").

| Class | Width | Navigation | Alarms | Live | Other pages |
|---|---|---|---|---|---|
| Compact (phone) | under 600 | Bottom `NavigationBar`, 5 slots: Live, Alarms, Incidents, Doors or Search, More | List, then detail as a full page | One camera, or a 2 × 2 grid; swipe between cameras | Single pane; filters in a sheet |
| Medium (small tablet, narrow window) | 600 to 839 | Top bar with tabs; overflow into "More" | List, then detail in a side sheet | Grid up to 3 × 3; camera list in a drawer | Single pane |
| Expanded (tablet, laptop) | 840 to 1199 | Top bar with all tabs | Two panes: queue and detail (video in detail) | Camera list and grid; event dock as a drawer | List and detail |
| Large (desktop) | 1200 to 1599 | Top bar | Three panes: queue, detail and video/map | Camera list, grid, event dock | List and detail, with a filter rail |
| Extra-large (control-room monitor) | 1600 and over | Top bar | Three panes, with the history column wider | All panels; grids up to 8 × 8 | As Large, with more columns |

**Height.** Below 480 px (a phone in landscape, or a short secondary window), hide the event dock and collapse the page header into the top bar. Video keeps the space.

**Secondary windows.** Monitor windows (`windows/`) have no navigation. Each one shows a slim header with:

- the window's role (for example "Wall 2" or "Alarm monitor");
- the alarm pill;
- the Live chip.

Only the window set as the alarm monitor plays sounds (gap G15).

---

## 4. Page blueprints

Every page uses the same template. The keyboard lines list the keys that matter most; section 7.4 has the full map. The "States" tables cover four states: empty, loading, error and offline. "Offline" means this client has lost its connection to the server. A camera or device that is offline is a content state, not a page state.

Wireframes are schematic. The glyphs stand in for the icons in section 6.9: `◆` Critical, `▲` High, `●` Normal, `○` Low, `⦸` offline, `⬤` motion and `▼` bookmark. Upper case in wireframes marks a badge; the product itself uses sentence case.

Some shared rules apply to every page:

- **Loading.** Use skeletons that keep the real layout. Do not use a spinner in the middle of a blank page. Show a spinner only for a single action, and only after 300 ms.
- **Offline.** Keep the last known data on screen and mark it stale. Show "Offline since 14:05. Showing what we had then." in a banner under the top bar, with "Reconnect now". Actions that need the server are disabled, and their tooltip gives the reason.
- **Error.** Show the error inside the region that failed, not in a page-wide dialog. Use the error pattern from section 9.4.

### 4.1 Live wall

**Purpose.** Watch live video from many cameras, react to what is seen, and jump to recordings. This is L2.

**Today.** The page has:

- a camera list grouped by group;
- wall tabs;
- an event monitor with Recent and Waiting tabs;
- Spotlight;
- layouts from 1 × 1 to 4 × 4;
- drag from the list to a tile;
- F11 full screen.

Leaving the page tears down the wall (core-14).

**Layout (Large).**

```
+--------------------------------------------------------------------------------------------+
| AMAX  Live Focus Alarms Incidents Search Doors Maps   [◆1 ▲2 waiting][● All working][Live][⚙][SM]|
+--------------------------------------------------------------------------------------------+
| ◆ CRITICAL  Fire alarm · Warehouse call point 3 · waiting 0:42      [Open]  [I'm on it]    |  critical strip
+-------------------+----------------------------------------------------+-------------------+
| Cameras    [/   ] | View: Night shift ▾   [1][4][9][16]  [Event tile] [⤢] [⧉] | Events          |
| ▾ Site A  (12)    | +------------+------------+------------+------------+ | Waiting | Recent|
|   1 Gate          | |1 Gate      |2 Yard      |3 Dock 3    |4 Office    | |-----------------|
|   2 Yard          | |            |            |  ⦸ Offline |            | | ▲ HIGH          |
|   3 Dock 3   ⦸    | |            |   ⬤ motion |  since 02:10|           | | Door forced     |
|   4 Office        | +------------+------------+------------+------------+ | Dock 2 · 3 min  |
| ▸ Site B  (8)     | |5 Lobby     |6 Car park  |7 Loading   |8 EVENT     | |-----------------|
|                   | |            | ▲ Not rec. |            | Dock 2 0:18| | ● NORMAL        |
|                   | |            |            |            | [pin][x]   | | Line crossing   |
|                   | +------------+------------+------------+------------+ | Gate · 6 min    |
+-------------------+----------------------------------------------------+-------------------+
```

Regions:

1. **Camera list.** Search with `/`, groups, and the logical number before each name. Status icons appear only for abnormal states.
2. **Wall toolbar.** View picker, layout buttons, Event tile toggle, full screen, and open in a new window.
3. **Wall.** The selected tile has a 2 px focus-colour outline. The tile overlay is described in section 6.10.3.
4. **Event dock.** Waiting and Recent. Rows use the event row component.

**Primary actions.**

- Put a camera in a tile: drag, double-click the list (fills the selected tile), or `/` then the number and `Enter`.
- Open the selected tile full size (`Enter`).
- Open recordings for the selected tile (`R`).
- Instant replay of the last 30 s, in the tile (`Shift+R`).
- Bookmark now (`B`).
- Change layout (`Ctrl+1..4`).
- Switch view.
- Full screen (`F11`).

**States.**

| State | What the operator sees |
|---|---|
| Empty (no cameras on the server) | Operator: "No cameras yet. Ask an administrator to add cameras." Admin: "No cameras yet." with [Add cameras] and [Find cameras on the network]. |
| Empty (view has free tiles) | Neutral tile with "Drag a camera here, or press / to find one." No border colour. |
| Loading | Each tile shows the camera name and "Connecting…", with a thin progress bar. Tiles keep their size. |
| Error (one tile) | Words, not an icon alone: "No video: the camera is not sending a stream" [Retry]; "Not allowed: you don't have access to this camera"; "Server unreachable: Site B" [Details]. |
| Offline (client) | Tiles freeze on the last frame, dimmed 40%, with "Offline since 14:05" on each tile. The banner under the top bar carries [Reconnect now]. Tiles resume without changing the view. |

**Keyboard.**

| Keys | Action |
|---|---|
| Arrow keys | Move the selected tile |
| `1`–`9` | Select tile N |
| `Enter` | Open full size |
| `F11` | Full screen |
| `Ctrl+1..4` | Layouts |
| `R` | Recordings |
| `/` | Camera search |
| `Delete` | Remove camera from tile, with undo |
| `Shift+R` | Replay 30 s |
| `B` | Bookmark |
| `F6` | Cycle regions: list, wall, dock |

**Borrowed patterns.**

- **Axis dynamic hotspot.** The Event tile is a reserved tile block that fills with cameras as their alarms trigger. Each tile has a countdown and pin and close buttons. A re-trigger is marked with a single border pulse, not continuous flashing.
- **Milestone and Avigilon call-up.** Calling up a camera by number from the keyboard. This needs logical camera numbers (gap G47).
- **Milestone.** Independent playback per tile: the tile header turns the "playback" colour, with "Sync to this time" to return the whole wall.
- **Nx.** Double-click fills the first free tile.

**Anti-patterns.**

- Red borders on tiles for motion. Motion is normal activity; use a small blue glyph.
- More than 16 tiles that the operator is expected to watch actively. Howard et al. (2011) found detection fell to about 64% at 16 screens. Larger grids are for wall display and recognition, not for active watching.
- Controls that appear only on hover.
- Tearing down video when the operator switches pages.
- Removing a camera from a saved view because its server is unreachable.

### 4.2 Focus

**Purpose.** The exception overview across all cameras and sites: what needs attention now. This is L1.

**Today.** `screens/focus.dart` shows a `Wrap` grid of status cards (`StatusGrid`, `_CountCard`, `_AttentionList`, `_Preview`). The client README calls it a "honeycomb". The hover preview opens with no delay (core-17).

**Layout (Large).**

```
+----------------------------------------------------------------------------------------+
| Focus     All sites ▾    Sort: Needs attention first ▾    [Cards | List]   48 cameras   |
+----------------------------------------------------------------------------------------+
| Needs attention (4)                                                                    |
| +----------------+ +----------------+ +----------------+ +----------------+            |
| |◆ CRITICAL      | |▲ HIGH          | |⦸ OFFLINE       | |▲ NOT RECORDING |            |
| |Warehouse CP3   | |Dock 2 · forced | |Dock 3          | |Car park        |            |
| |0:42 waiting    | |3 min · Sam     | |since 02:10     | |since 11:20     |            |
| +----------------+ +----------------+ +----------------+ +----------------+            |
|                                                                                        |
| Quiet (44)                                         (neutral cards, name only)          |
| [Gate] [Yard] [Office] [Lobby] [Loading] [Canteen] [Fence N] [Fence S] ...            |
+--------------------------------------------------------+-------------------------------+
|                                                        | Preview: Dock 2 (live)        |
|                                                        | opens after 500 ms dwell,     |
|                                                        | or Space on the focused card  |
+--------------------------------------------------------+-------------------------------+
```

**Primary actions.** Open the camera, open the alarm, preview (500 ms hover dwell, or `Space`), filter by site, and switch between cards and list.

**States.**

| State | What the operator sees |
|---|---|
| Empty (no cameras) | Same text as Live. |
| Empty (nothing needs attention) | The "Needs attention" region reads: "Nothing needs attention. 48 cameras online and recording." It stays neutral; there is no big green banner (P1). |
| Loading | Skeleton cards in the grid. |
| Error | "Couldn't load camera status. [Try again]" in the grid region. |
| Offline | The grid is kept but dimmed, with "Status as of 14:05". |

**Keyboard.**

| Keys | Action |
|---|---|
| Arrow keys | Move between cards |
| `Enter` | Open |
| `Space` | Preview |
| `/` | Filter |
| `Alt+2` | Go to Focus |

**Borrowed patterns.**

- **Avigilon Focus of Attention.** Cameras are grouped to mirror the site tree and coded by event state, with a hover preview. Keep the grid; drop the hexagons. A rectangular grid is easier to scan, sort and navigate by keyboard. Fix the README wording (gap G52).
- **ISA-101 overview.** Abnormal items are pulled to the top. Normal items stay grey and small.

**Anti-patterns.**

- Colouring every card by its normal state (green "online").
- A preview that opens instantly on pointer travel (core-17).
- Animated hexagon layouts that reflow when a status changes, so cards move under the pointer. Cards may only move when the operator sorts, or after a 2 s settle.

### 4.3 Alarms: queue and detail

**Purpose.** Handle alarms in priority order: see, own, verify, act, record and close. This is L2 (queue) and L3 (detail).

**Today.**

- Tabs: "To acknowledge (N)" and "History".
- Buttons: "I'm on it", "Take it over", "Let it go", "Acknowledge", "Play recording" and "Open camera".
- Acknowledging opens a confirmation dialog with an optional note.

F1 adds:

- priority;
- Resolve with an outcome;
- Snooze;
- Forward;
- escalation;
- bulk acknowledge (up to 200);
- a header strip with counts per priority and the oldest waiting time.

**Layout (Large, three panes).**

```
+--------------------------------------------------------------------------------------------+
| Alarms   [Waiting 7] [In hand 2] [Snoozed 1] [History]     Priority ≥ [Any ▾]  [Reports] [⋯]|
| ◆ Critical 1 · ▲ High 2 · ● Normal 3 · ○ Low 1          Oldest waiting 6 min               |
+------------------------------+-------------------------------------+-----------------------+
| ◆ CRITICAL                   | ◆ CRITICAL  Fire alarm              | [Live] [Pre-alarm]    |
| [ ] Fire alarm         0:42  | Warehouse · Call point 3            | +-------------------+ |
|     Warehouse CP3   Waiting  | Started 14:02:11 GMT · waiting 0:42 | |                   | |
| ▲ HIGH                       | You have this                       | |   video           | |
| [ ] Door forced       3 min  |                                     | |                   | |
|     Dock 2      Sam has this | What to do                          | +-------------------+ |
| [ ] Not recording     4 min  | 1. Check Warehouse cameras 1-3.     | Linked: Dock 1 Dock 3 |
|     Car park     Escalated×1 | 2. Call the fire service if ...     | +-------------------+ |
| ● NORMAL                     |                                     | | map: Warehouse  ◆ | |
| [ ] Line crossing     6 min  | Note [____________________________] | +-------------------+ |
|     Gate                     | [Acknowledge A] [Resolve R]         |                       |
| ...                          | [Snooze S] [Forward F] [Add to incident I] [⋯]              |
|                              | History                             |                       |
| [Select all] 0 selected      | 14:02 Started · 14:02 Sam: I'm on it|                       |
+------------------------------+-------------------------------------+-----------------------+
```

Regions:

1. **Header.** State tabs and the per-priority counts (F1), with a filter. Reports is a toolbar button (F3).
2. **Queue.** Grouped under priority section headers. Within a priority, oldest first. The selected row has a 2 px focus outline and a tonal fill.
3. **Detail.**
   - Title, location, times and owner.
   - "What to do": the procedure text (gap G43).
   - An inline note field.
   - Actions.
   - History, every lifecycle entry with its icon and who made it (F1).
4. **Evidence pane.**
   - Live and pre-alarm playback, with the pre-alarm starting 10 s before the alarm.
   - Linked cameras.
   - Map with the alarm pin.

At Expanded width the evidence moves into the top of the detail pane. At Compact width, see the Phone page in section 4.13.

**Primary actions.**

| Action | Rule |
|---|---|
| Claim (`C`) | Claims the alarm, or lets it go if already claimed |
| Acknowledge (`A`) | Immediate, with undo (gap G36). Uses the inline note if one was typed. |
| Resolve (`R`) | Dialog with the outcome list and a note (F1) |
| Snooze (`S`) | Menu: 5, 15 or 60 min, or Custom |
| Forward (`F`) | Picker that lists only eligible users |
| Add to incident (`I`) | F2 |
| Play recording (`P`) | |
| Open camera (`O`) | |
| Bulk actions | `Space` selects. `Shift+A` acknowledges the selection, after a summary step (section 7.2). |

**States.**

| State | What the operator sees |
|---|---|
| Empty (Waiting) | "Nothing waiting. New alarms appear here, and High and Critical alarms also make a sound." This is neutral. |
| Empty (Snoozed) | "Nothing snoozed. Snoozed alarms come back by themselves when the time is up." |
| Empty (History, with filters) | "No alarms match these filters." [Clear filters] |
| Loading | Skeleton rows under each priority header. The header counts read "…". |
| Error | "Couldn't load alarms. The list may be out of date." [Try again]. The last list is kept. |
| Offline | Banner. The queue is kept and marked "as of 14:05". Acknowledge, Resolve and the other actions are disabled with the tooltip "Needs a connection to the server". New alarms cannot arrive, so the alarm pill shows "?" in place of the counts. |

**Keyboard.**

| Keys | Action | Source |
|---|---|---|
| `J` / `K` or `↓` / `↑` | Move through the queue | F5 |
| `A` | Acknowledge | F5 |
| `R` | Resolve | F5 |
| `S` | Snooze | F5 |
| `C` | Claim | F5 |
| `P` | Play recording | F5 |
| `Space` | Select | F5 |
| `Enter` | Open | Proposed |
| `F` | Forward | Proposed |
| `I` | Add to incident | Proposed |
| `N` | Note | Proposed |
| `O` | Open camera | Proposed |
| `Shift+A` | Bulk acknowledge | Proposed |
| `Ctrl+A` | Select all visible | Proposed |
| `Esc` | Clear selection | Proposed |

**Borrowed patterns.**

- **Bosch BVMS.**
  - Higher priority on top; at equal priority, the oldest first.
  - Ownership on accept: an alarm someone has accepted shows "Sam has this" to everyone else.
  - Display priority: a new alarm replaces the evidence pane only if its priority is higher than the one being viewed. Otherwise it waits in the queue.
- **HikCentral Alarm Center.**
  - The master-detail list, with related video and map panes under or beside it.
  - Batch acknowledge with a remark.
  - "Timed out" as a first-class view. Amax shows it as the "Escalated ×N" chip and filter.
  - Saved filters.
- **Genetec Mission Control.**
  - A details pane in a fixed order: overview, procedure, activity log, related items, actions.
  - Changing state from the pane.

**Anti-patterns.**

- A modal pop-up that blocks the queue.
- A confirmation dialog for Acknowledge.
- Rows that blink.
- Sorting by newest first in the waiting queue: it hides the oldest Critical alarm.
- Automatically acknowledging alarms when the condition clears.
- Changing priority on escalation. F1 correctly keeps priority fixed.

### 4.4 Incidents

**Purpose.** Group alarms, clips, bookmarks, exports and notes about one real-world event. Carry it to an outcome and a report. This is L3 and L4. New in v0.19 (F2).

**Layout (Large).**

```
+--------------------------------------------------------------------------------------------+
| Incidents   [Open 3] [Closed]        [Search incidents     ]          [New incident  N]     |
+-------------------------------+------------------------------------------------------------+
| ▲ HIGH  Break-in at Dock 2    | ▲ HIGH   Break-in at Dock 2              Open  [Edit  E]   |
| Sam · 5 items · 14:20         | Owner: Sam · Opened 14:03 GMT by Sam · Updated 14:25       |
| ● NORMAL  Lost child, Mall    | Summary: Two people forced the east door ...               |
| Alex · 2 items · 11:05        |------------------------------------------------------------|
| ○ LOW  Graffiti, car park     | Timeline                                                   |
| Sam · 1 item · yesterday      | 14:02  ◆ Alarm   Door forced · Dock 2   Resolved: Genuine  [Play] |
|                               | 14:03  ▼ Bookmark  Two people at door              [Play]  |
|                               | 14:10  ✎ Note   Police called, ref CAD 1234 (Sam)          |
|                               | 14:25  ⇩ Export  dock2-1402.mp4  SHA-256 9f2c…e1  [Copy]  |
|                               |------------------------------------------------------------|
|                               | [Add note] [Add clip] [Download report] [Close incident]  |
+-------------------------------+------------------------------------------------------------+
```

**Primary actions.**

- New incident (`N`).
- Add note.
- Add clip (opens playback to choose the start and end).
- Edit the title, priority, owner and summary.
- Download report (HTML, from F2).
- Close incident. This needs an outcome of 1 to 2000 characters (F2).
- Reopen.
- "Add to incident" from alarms, playback and search results.

**States.**

| State | What the operator sees |
|---|---|
| Empty (Open) | "No open incidents. Start one from an alarm, a clip or a search result, or choose New incident." |
| Empty (Closed) | "No closed incidents yet." |
| Empty (search) | "No incidents match '[text]'." [Clear search] |
| Loading | Skeleton list and detail. |
| Error | Shown in the failing pane. Edits that fail keep the typed text, with "Couldn't save. [Try again]". |
| Offline | Read-only, with a banner. Notes typed while offline are not queued; the note box is disabled with an explanation. Queuing evidence edits without a server timestamp would weaken the record. |

**Keyboard.**

| Keys | Action |
|---|---|
| `N` | New incident |
| `J` / `K` | Move through the list |
| `Enter` | Open |
| `E` | Edit |
| `M` | Add note |
| `Ctrl+Enter` | Save the note |
| `Esc` | Cancel the edit |

**Borrowed patterns.**

- **Genetec Mission Control.** The incident workflow:
  - States: New, In progress, On hold, Resolved. Amax keeps Open and Closed for v0.19, and may add On hold later.
  - An owner, with an explicit "Take ownership".
  - A Latest activity log that can be filtered by comments and system actions.
  - Related incidents.
  - "Change state" at the bottom of the pane.
- **Milestone XProtect Incident Manager.** Incident properties and a project-style list.

**Anti-patterns.**

- Incidents that can be closed without an outcome.
- Edits that rewrite history. The timeline is append-only, and an edit shows "edited 14:30 by Sam".
- Evidence that loses its hash once it is in a report.

### 4.5 Search

**Purpose.** Find recorded moments by time, camera, event, person or vehicle attributes, or data, and play them. This is L4.

**Today.** `screens/search.dart` has three tabs: Events, People and vehicles, and Data. The scope is All cameras or one camera, and Every system or one server. Bookmarks and alarms are merged into one list, newest first. A "Teach it" flow lets the operator define new visual matches, such as "hi-vis vest". Results open playback.

**Layout (Large).**

```
+--------------------------------------------------------------------------------------------+
| Search   [Events] [People and vehicles] [Data]                                             |
| [Find…  "red car"                ]  Cameras: All ▾   Time: Last 24 h ▾   Systems: All ▾  [Search] |
+--------------------------------------------+-----------------------------------------------+
| 23 results · grouped by camera ▾ · newest ▾ | Preview: Gate · 13 Dec 14:02:31 GMT          |
| ▾ Gate (9)                                  | +-------------------------------------------+ |
|   [thumb] 14:02:31  Car, red   92%          | |                                           | |
|   [thumb] 13:47:10  Car, red   88%          | |              clip                         | |
| ▸ Car park (14)                             | +-------------------------------------------+ |
|                                             | [Play in playback] [Add to incident] [Bookmark]|
| Timeline of results                         |                                               |
| 00:00 ▏ ▏▏  ▏      ▏▏▏▏      ▏ ▏  24:00     |                                               |
+--------------------------------------------+-----------------------------------------------+
```

**Primary actions.** Search, refine filters, preview, play in playback, add to incident (F2), bookmark, and export from playback.

**States.**

| State | What the operator sees |
|---|---|
| Empty (before searching) | Example searches as chips: "Alarms last night", "Bookmarks this week", "Person in hi-vis". This is recognition over recall (P11). |
| Empty (no results) | "Nothing found for 'red car' on all cameras in the last 24 hours." Then suggestions, each as a button: [Search 7 days] [All systems] [Clear filters]. |
| Loading | Results stream in as they arrive, with "Searching 3 of 5 systems…" and [Stop]. |
| Error (partial) | "Site B didn't answer. Results from 4 of 5 systems." [Retry Site B] |
| Offline | The search button is disabled with "Needs a connection to the server". The last results are kept. |

**Keyboard.**

| Keys | Action |
|---|---|
| `/` | Focus the query |
| `Enter` | Search |
| `↓` / `↑` | Move through results |
| `Space` | Preview |
| `Enter` (on a result) | Play |
| `I` | Add to incident |
| `B` | Bookmark |
| `Esc` | Stop the search |

**Borrowed patterns.**

- Results grouped by camera or by time (Eagle Eye API, HikCentral). A results strip on the timeline (Avigilon, HikCentral).
- Milestone's single Search tab with an action bar for results.

**Anti-patterns.**

- Separate search modules per analytic.
- Showing confidence as colour only.
- Silent partial results when a server is down.

### 4.6 Camera page, playback and timeline

**Purpose.** One camera in depth: live with PTZ, recordings, export and bookmarks. This is L3 (live) and L4 (playback).

**Today.**

- **Playback** (`screens/playback.dart`): 24 h, 6 h and 1 h zoom; Set start and Set end; Export clip with SHA-256; bookmarks.
- **Camera page:** PTZ, where Enter and Space work in `ui/ptz.dart`.

**Layout (Large).**

```
+--------------------------------------------------------------------------------------------+
| ← Dock 2 · Playback   13 Dec 2026 14:02:31.4 GMT  ▸ 1×         [Live L] [Bookmark B] [Export]|
| +----------------------------------------------------------------------------------------+ |
| |                                                                                        | |
| |                                    video                                               | |
| |                                                         [PTZ] (live only)              | |
| +----------------------------------------------------------------------------------------+ |
| [|◂] [◂◂] [ ▶ ] [▸▸] [▸|]  Speed 1× ▾   Start [14:01:50] End [14:03:20]  [Add to incident]   |
|                                                                                            |
|  13:30         13:45         14:00     ┃      14:15         14:30     [24 h][6 h][1 h][10 m]|
|  This camera  ███████████░░░░███████▓▓▓█┃██████████████████░░██████    ◆      ▼            |
|  Whole view   █████████████████▒▒▒██████┃████████████████████████████                       |
|  Legend  █ recorded  ▓ motion  ░ no recording  ◆ alarm  ▼ bookmark  [ ] selection  [?]       |
+--------------------------------------------------------------------------------------------+
```

**Timeline rules.**

- **Two tracks.** The top track is the selected camera. The bottom track is all cameras in the current view (Milestone's convention). On a single-camera page the bottom track is hidden.
- **Colours.** Recorded video is neutral dark grey, not green. Motion is the info blue. A gap is a hatched pattern, not just empty space, so it is distinguishable without colour. Alarm markers use the priority icon and colour. Bookmarks are a `▼` marker. The selection is a bracketed band with handles.
- **Legend.** Always reachable by `?` on the timeline and a visible "Legend" button (Milestone). Never colour alone (P2).
- **Playhead.** A 2 px line with the time above it, in tabular figures. The time includes the zone (P26).
- **Zoom.** The wheel zooms around the cursor, and `Ctrl`+wheel scrolls (Nx). Buttons offer 24 h, 6 h, 1 h and 10 min. Keep the playhead in view when zooming.
- **Dragging.** Dragging the timeline scrubs and pauses (Axis). Releasing resumes the previous play state. Dragging across the track with `Shift` held selects a range.
- **No recording at the playhead.** Show the last earlier frame, dimmed, with "No recording at 14:05. Last frame 14:03:58" (Milestone).

**Primary actions.**

- Play and pause.
- Step frame by frame.
- Speed: 1/8× to 16×. Live-like 1× is the default.
- Set start and end with `[` and `]` (Nx).
- Export, with progress and a Cancel button (gap G37). Export writes a SHA-256 hash.
- Bookmark.
- Add to incident.
- Go live (`L`).
- PTZ: hold arrows, zoom, presets (section 7.5).

**States.**

| State | What the operator sees |
|---|---|
| Empty (no recordings) | "No recordings for Dock 2 yet. Recording starts when the schedule allows. [Recording schedules]" (admin only for the link). |
| Empty (range has no video) | Hatched track, with "No recording 13:00 to 14:00". [Jump to next recording] |
| Loading | The timeline bars load first; the video shows the camera name and "Loading 14:02…". |
| Error | "Couldn't play from 14:02: the recording is unavailable on the server." [Try again] [Report problem in Health] |
| Offline | Playback stops on the last frame, with a banner. A finished export is still verified locally. |

**Keyboard (proposed; F5 covers only Live and Alarms).**

| Keys | Action |
|---|---|
| `Space` | Play or pause |
| `←` / `→` | Back or forward 5 s |
| `Shift+←` / `Shift+→` | One frame, while paused |
| `Ctrl+←` / `Ctrl+→` | Previous or next event |
| `↑` / `↓` | Faster or slower |
| `[` / `]` | Set start and end |
| `Ctrl+E` | Export |
| `B` | Bookmark |
| `+` / `−` | Zoom the timeline |
| `L` | Live |
| `Home` / `End` | Start of day or latest recording |

**Borrowed patterns.**

- The Milestone two-track timeline and its legend.
- Nx conventions:
  - green for recorded, grey for none, blue for bookmarks, red for motion search results;
  - wheel zoom around the cursor;
  - `[` and `]` for in and out;
  - a speed control that snaps.
- Amax keeps Nx's interaction, but moves "recorded" to neutral grey to follow P1.

**Anti-patterns.**

- A timeline whose time differs from the video timestamp. Show the recording's own timestamp.
- Exports that cannot be cancelled.
- Red for "recorded", the same red as alarms.
- Hiding the date when zoomed in.

### 4.7 Doors

**Purpose.** See door and access point states, and act on them: unlock, lock and acknowledge door alarms. This is L2 (list) and L3 (door detail).

**Today.** `screens/doors.dart` lists doors with states. Unlock asks "Unlock [door]?". Action buttons and relays have no confirmation.

**Layout (Large).**

```
+--------------------------------------------------------------------------------------------+
| Doors   [All] [Needs attention 2] [Locked] [Unlocked]     [Find a door   ]   Site: All ▾    |
+---------------------------------------------+----------------------------------------------+
| ▲ Dock 2 east door      Forced open  3 min  | Dock 2 east door                              |
| ▲ Fire exit 4           Held open    6 min  | Forced open since 14:02:11 · Alarm ▲ HIGH     |
|   Main entrance         Locked              | Camera: Dock 2  [live thumbnail]              |
|   Reception             Unlocked (schedule) | Last events: 14:02 Forced · 13:58 Card 4471 Sam|
|   Server room           Locked              |                                              |
|                                             | [Unlock…] [Lock…] [Open alarm] [Play 14:02]   |
+---------------------------------------------+----------------------------------------------+
```

States are words: "Locked", "Unlocked (schedule)", "Unlocked by Sam until 14:10", "Held open", "Forced open" and "Offline". Only abnormal states get colour and an icon.

**Primary actions.**

- **Unlock and Lock.** Both use `PhysicalActionDialog`:
  - Title: "Unlock Dock 2 east door?"
  - Body: "It unlocks for 5 seconds. This is logged against your name."
  - Initial focus: Cancel.
  - Confirm button: "Unlock door".
- **Open alarm.**
- **Play recording at the event.**
- **Pulse output or relay.** Also through `PhysicalActionDialog` (gap G11).

**States.**

| State | What the operator sees |
|---|---|
| Empty | "No doors yet. Doors appear when an access control system is connected." Admins also see [Connect an access system]. |
| Loading | Skeleton rows. |
| Error | "Couldn't reach the access system 'Paxton'. Door states may be out of date." [Open integration] |
| Offline | Door states greyed and labelled "as of 14:05". Unlock and Lock are disabled: "Needs a connection to the server". |

**Keyboard.**

| Keys | Action |
|---|---|
| `J` / `K` | Move through the list |
| `Enter` | Open |
| `/` | Find |
| Palette: "Unlock Dock 2 east door…" | Opens the confirmation |

There are deliberately no single-key shortcuts for unlock or lock (P20).

**Borrowed patterns.**

- Door states as typed events with a source: communication lost or restored, forced, held, power, tamper. This is how PSIM handles them (Manitou, Gallagher).
- The camera linked to the door is shown in the detail.

**Anti-patterns.**

- Unlocking with one click.
- Using "Open" to mean both "unlocked" and "physically open". Use "Unlocked" and "Open" (door position) as separate words.

### 4.8 Maps

**Purpose.** See where things are and what is wrong there; open devices from the map. This is L2.

**Today.** `screens/maps.dart` has floor plans with cameras and points, editing (Select, Line, Arrow, Area) and "Delete map?". It honours `disableAnimations`. Maps are missing in full screen (core-12).

**Layout (Large).**

```
+--------------------------------------------------------------------------------------------+
| Maps   Site A ▸ Warehouse ▸ Ground floor ▾                [Find on map  ] [Edit map] [⤢]   |
+------------------+-------------------------------------------------------------------------+
| Maps             |    +-------------------------------------------------------------+     |
| ▾ Site A         |    |      ◉ Gate          ◆ CP3 (Critical, pulsing ring)          |     |
|   Warehouse  ◆   |    |                                                              |     |
|   Office         |    |   ◉ Dock 1   ▲ Dock 2 (forced)    ⦸ Dock 3 (offline)         |     |
| ▸ Site B         |    |                                                              |     |
|                  |    +-------------------------------------------------------------+     |
|                  |   Selected: Dock 2 · [Live] [Open alarm] [Play 14:02]   [+][−] [Fit] |
+------------------+-------------------------------------------------------------------------+
```

**Rules.**

- **Neutral devices.** Device icons are neutral when normal and get status coding only when abnormal (P1).
- **Roll-up.** A parent map shows the highest abnormal state of its children: "Warehouse ◆" in the tree and on any parent plan (gap G51).
- **Clusters.** On dense maps, cluster nearby devices with a count. A cluster takes the worst state inside it.
- **Selection.** Selecting a device opens a small detail card. It does not navigate away (P15).

**Primary actions.** Change map, find a device, select a device and open it, zoom and pan, and edit (admin).

**States.**

| State | What the operator sees |
|---|---|
| Empty | "No maps yet." Admins see [New map] and the hint "Upload a floor plan and place cameras on it." |
| Loading | The plan image loads with a neutral placeholder; device icons appear when their status arrives. |
| Error | "Couldn't load the plan image for Ground floor." [Try again] |
| Offline | The plan stays. Device states are greyed and labelled "as of 14:05". |

**Keyboard.**

| Keys | Action |
|---|---|
| `+` / `−` | Zoom |
| Arrow keys | Pan, when the map has focus |
| `Tab` | Move between devices, in reading order |
| `Enter` | Open |
| `Esc` | Up one level in the map tree |
| `/` | Find on map |

**Borrowed patterns.**

- Genetec Mission Control: the map and list are coupled, and selecting a list row centres the map.
- Genetec Web App maps.

**Anti-patterns.**

- Maps where every icon is coloured.
- Pulsing on anything below Critical.
- A map in full screen with no alarm indication (core-12).

### 4.9 Reports

**Purpose.** Show how well alarms are handled, and where the noise comes from. This is the analysis display. New in v0.19 (F3).

**Layout (Large).**

```
+--------------------------------------------------------------------------------------------+
| Reports   Range: [24 h] [7 days] [30 days] [Custom]   Cameras: All ▾          [Download CSV] |
+--------------------------------------------------------------------------------------------+
| Alarms      | False-alarm rate | Median time to acknowledge | Escalated | Peak per 10 min     |
| 1,204       | 38%              | 41 s                       | 12        | 14  (flood ×2)      |
| ↑ 8% vs prev| site target 30%  | Critical: 92% within 30 s  | ↓ 3       | target 10 or fewer  |
+--------------------------------------------------------------------------------------------+
| Alarms by day, by priority (stacked, labelled)        | By hour of day                     |
| ▇▇▇▅ ▇▇▅▃ ...  Critical ◆ / High ▲ / Normal ● / Low ○ | ▁▂▃▅▇▅▃▂▁                          |
+--------------------------------------------------------+-----------------------------------+
| Priority split: Low 74% · Normal 19% · High 6% · Critical 1%   (target 80 / 15 / 5)        |
| Often a false alarm: Fence N (line crossing) 81% false · Car park (motion) 66% false  [Tune]|
| Top cameras · Outcomes · Operators                                                         |
+--------------------------------------------------------------------------------------------+
```

**Primary actions.** Change the range or filter, download CSV (F3), open a camera's alarms, and tune a noisy source (this opens its rule or alarm handling settings).

**States.**

| State | What the operator sees |
|---|---|
| Empty | "No alarms in this range." This is good news; say so plainly. |
| Loading | KPI tiles show "…" in tabular-figure width, so the layout does not jump. |
| Error | Inside the tile or chart region. "Truncated" is shown when the server caps the data at 200,000 rows (F3): "Showing the first 200,000 alarms. Narrow the range for exact figures." |
| Offline | The last report is kept, labelled with its time. |

**Keyboard.**

| Keys | Action |
|---|---|
| `Tab` through tiles and charts | Move between them |
| Arrow keys within a chart | Read bars; each bar has a semantic label such as "Monday, 212 alarms, 3 Critical" |
| `Ctrl+S` | Download CSV |

**Borrowed patterns.** EEMUA and ISA-18.2 KPI practice: rate per 10 minutes, priority split, top 10 noisy sources, and standing and stale alarms.

**Anti-patterns.**

- Charts that need colour to read: add labels or patterns (F3 already asks for this).
- KPIs with no target or comparison.
- Pie charts with more than 4 slices.

### 4.10 Health

**Purpose.** Answer two questions: is the system working, and if not, what is broken and what should I do? This is L1. New in v0.19 (F4).

**Layout (Large).**

```
+--------------------------------------------------------------------------------------------+
| Health   ◆ 1 critical · ▲ 2 warnings          Checked 14:05:12 GMT, every 30 s   [Check now] |
+--------------------------------------------------------------------------------------------+
| Problems                                                                                   |
| ◆ CRITICAL  Storage: recordings will be overwritten in 2 days (target 30)  since 09:14  [Open storage] |
| ▲ WARNING   Camera offline: Dock 3                                       since 02:10  [Open camera]  |
| ▲ WARNING   Fire panel is silent: no message for 26 h                    since 12 Dec [Open integration] |
+--------------------------------------------------------------------------------------------+
| Cameras        | Recording      | Storage           | Integrations | Access systems | Server        |
| 48 of 50       | 47 of 48       | 2 days held       | 3 of 4       | 1 of 1         | Running       |
| online         | as planned     | target 30 days    | connected    | connected      | Cert ok to Mar|
| [View]         | [View]         | [View]            | [View]       | [View]         | Backup 03:00  |
+--------------------------------------------------------------------------------------------+
```

**Rules.**

- Problems come first, sorted by severity and then by how long they have lasted (F4).
- Summary cards are neutral when fine. A card is coded only when it contains a problem.
- Each problem has an action wherever one exists (F4).
- "Silent" integrations are a warning (F4). This covers the gap in supervising silent panels (psim-19).
- Health and alarms use the same severity ramp (section 6.3): critical is the Critical colour and icon, and warning is the High colour and icon.

**Top-bar indicator.** A dot and a word: "All working", "2 warnings" or "1 critical" (F4).

- **"All working".** The dot is green. This is the one place green appears (P1).
- **Warnings or critical.** The indicator uses the badge style of the highest severity.

**States.**

| State | What the operator sees |
|---|---|
| Empty (no problems) | "All working. 50 cameras, 4 integrations and the server were checked at 14:05:12." The summary cards are still shown. |
| Loading | Skeleton problems list and cards. |
| Error | "Couldn't check health. This is a problem in itself: the server may be overloaded." [Try again]. The top-bar indicator shows "Health unknown" with the offline glyph. |
| Offline | "Health unknown: no connection to the server since 14:05." This is never "All working". |

**Keyboard.**

| Keys | Action |
|---|---|
| `J` / `K` | Move through problems |
| `Enter` | Run the problem's action |
| `Ctrl+R` | Check now |

**Borrowed patterns.**

- HikCentral Health Overview: exceptions by type, with drill-down.
- Manitou supervision of communication loss.
- BVMS device monitor.

**Anti-patterns.**

- A dashboard of green ticks.
- "Unknown" shown as "OK".
- A problem with no next step.
- Health problems that make sounds. Health problems are not alarms, unless a rule turns `health.problem` into one.

### 4.11 Settings and admin

**Purpose.** Configure the system: cameras, recording, alarms and rules, people, connections and system settings. This covers L4 configuration and the Audit log.

**Today.** `screens/settings.dart` has a Setup tiles page and 12 tabs: System, Devices, Recording schedules, Camera clocks, Users, Event defaults, Rules, Email groups, Integrations, Webhooks, Backup and Audit log. F1 adds Alarm handling. F6 adds audit filters, CSV export and auditing of video access.

**Layout (Large).**

```
+--------------------------------------------------------------------------------------------+
| ← Settings                                   [Search settings   "retention"       ]        |
+-----------------------+--------------------------------------------------------------------+
| Setup                 | Alarm handling                                                     |
| Cameras and recording |  Priority per kind                                                 |
|   Devices             |   Fire, smoke, heat, call point, panic ........ [Critical ▾]       |
|   Recording schedules |   Door forced, intruder, tamper ............... [High ▾]           |
|   Camera clocks       |   Line crossing, rule ......................... [Normal ▾]         |
| Alarms and rules      |   Motion ...................................... [Low ▾]            |
| ▸ Alarm handling      |  Escalate if waiting  Critical [2] High [5] Normal [15] Low [off] min |
|   Event defaults      |  Outcomes  [Genuine] [False: weather, animals…] [+ Add]  ≤7 shown   |
|   Rules               |  [x] Ask for an outcome when resolving                             |
| People …              |                                                                    |
| Connections …         |  Priority split last 30 days: Low 74% · Normal 19% · High 6% · Critical 1% |
| System …              |                                         [Discard]  [Save changes]  |
+-----------------------+--------------------------------------------------------------------+
```

**Audit log (F6).**

- A filter bar: who, action type, text and date range.
- Infinite scroll with keyset paging.
- An icon for each action family.
- Download CSV.
- Each row shows the time with its zone, the user, the action in words ("Sam unlocked Dock 2 east door"), the target, and the source address.

**Primary actions.**

- Save changes. One Save per page, sticky at the bottom.
- Discard.
- Search settings (gap G46).
- Restore a backup. This needs a strong confirmation: typing the server name.
- Export the audit log.

**States.**

| State | What the operator sees |
|---|---|
| Empty (a list such as Rules or Webhooks) | Explain what the item does and offer the first action: "No rules yet. Rules do something when an event happens, such as emailing a group when a door is forced. [New rule]" |
| Loading | Skeleton form. Fields are not editable until their values arrive. |
| Error (save) | The form keeps its edits. An error summary at the top links to each field; each field shows its own error (section 7.9). |
| Offline | The form is read-only, with "Changes need a connection to the server". Unsaved edits are kept in memory and the operator is warned before leaving. |
| Unsaved changes | Leaving the page asks: "Discard changes to Alarm handling?" [Keep editing] [Discard]. This is a real loss of work, so it confirms. |

**Keyboard.**

| Keys | Action |
|---|---|
| `Ctrl+F` or `/` | Search settings |
| `Ctrl+S` | Save |
| `Esc` | Close a dialog or sheet |
| `Tab` order | Follows reading order |

**Borrowed patterns.**

- Milestone Management Client: grouping by task.
- Genetec Config Tool: search across entities.
- Settings search with deep links to the field.

**Anti-patterns.**

- Saving each field separately without saying so.
- Settings that need a client restart without warning (a known HikCentral pain point).
- Admin-only toggles mixed into the operator's account menu.

### 4.12 First-run setup

**Purpose.** Take a new server from first boot to recording cameras, with no manual. This is used once.

**Today.** `screens/first_run.dart` asks for an administrator account, then where to keep video (with "Another folder" typed in full), then cameras ("Scan an address range, or add by address", camera login, "Add N cameras").

**Layout (Medium and above, centred, at most 720 px wide).**

```
+----------------------------------------------------------------+
| Set up your server                               Step 2 of 4   |
| ● Administrator  ● Where to keep video  ○ Cameras  ○ Check     |
+----------------------------------------------------------------+
| Where to keep video                                            |
| (•) /var/lib/amax  ·  1.8 TB free  ·  about 21 days for 20 cameras at 4 Mbit/s |
| ( ) Another folder  [ /mnt/video                      ]        |
|     A folder on the server, typed in full                      |
|                                                                |
| [Back]                                             [Next]      |
+----------------------------------------------------------------+
```

**Steps.**

1. **Administrator account.** Password rules are shown before typing, not as errors afterwards.
2. **Where to keep video.** Show the free space and an estimate of how many days that holds.
3. **Cameras.** Scan or add by address. Show a live thumbnail for each camera found. Ask for one shared camera login, with per-camera exceptions.
4. **Check (new).** A Health check showing:
   - each camera "Recording" or the reason it is not;
   - time sync;
   - storage;
   - a reminder to set up Backup.

   Finishing opens Live with the cameras in a view.

**States.**

| State | What the operator sees |
|---|---|
| Empty (scan found nothing) | "No cameras found on 192.168.1.0/24. Check that the cameras are powered and on this network, or add one by its address." |
| Loading | A scan shows progress: "Checked 120 of 254 addresses, 6 cameras found" [Stop]. |
| Error | Per camera: "Wrong login for 192.168.1.23. [Change login]". Other cameras carry on. |
| Offline | "Lost the connection to the server. Your progress is saved on the server up to step 2." |

**Keyboard.** `Enter` moves to the next step when the form is valid, and `Esc` goes back. Focus goes to the first field of each step.

**Borrowed patterns.**

- Axis Camera Station: install, discover, record.
- Nx: cameras appear with live thumbnails as soon as they are found.

**Anti-patterns.**

- Asking for options that can wait, such as rules or integrations.
- Ending setup without showing whether anything is recording.

### 4.13 Phone

**Purpose.** Respond on the move: get told, see, claim and act. This is not a monitoring wall.

**Layout (Compact).**

```
+------------------------------+      +------------------------------+
| Alarms         ◆1 ▲2   [⋯]  |      | ← ◆ CRITICAL  Fire alarm     |
| [Waiting] [Mine] [Snoozed]   |      | Warehouse · Call point 3     |
+------------------------------+      | Started 14:02 · waiting 0:42 |
| ◆ CRITICAL  Fire alarm       |      | +--------------------------+ |
| Warehouse CP3 · 0:42         |      | |   live / pre-alarm clip  | |
| [I'm on it]          [Open]  |      | +--------------------------+ |
+------------------------------+      | You have this                |
| ▲ HIGH  Door forced          |      | Note [____________________]  |
| Dock 2 · 3 min · Sam         |      | [Acknowledge]  [Resolve]     |
+------------------------------+      | [Snooze] [Forward] [⋯]       |
| ● NORMAL  Line crossing      |      | History ▸                    |
| Gate · 6 min                 |      +------------------------------+
+------------------------------+
| Live  Alarms  Incidents  Doors  More |
+------------------------------+
```

**Rules.**

- **Navigation.** The bottom bar has five slots: Live, Alarms, Incidents, Doors (or Search when there are no doors), and More. More holds Focus, Maps, Search, Reports, Health and Settings.
- **Live.** Shows one camera by default, swipe to the next. A 2 × 2 grid is optional. Tapping a tile opens the camera full screen with PTZ.
- **Touch.** Touch density applies everywhere: 48 dp targets. Bottom-sheet actions sit within thumb reach.
- **Notifications.** Push notifications carry the priority word, kind, place and waiting time. Tapping one opens the alarm detail. Critical notifications use the platform's time-sensitive or critical channel only if the site turns it on.
- **Physical actions.** The confirmation is a bottom sheet with Cancel on the left, and "Unlock door" on the right in the danger style. Nothing triggers on swipe.

**States.**

| State | What the operator sees |
|---|---|
| Empty | As on desktop, shorter: "Nothing waiting." |
| Loading | Skeleton cards. |
| Error | An inline card with [Try again]. |
| Offline | A banner at the top, "Offline: alarms may be out of date". Actions are disabled. |

**Keyboard.** Hardware keyboards on tablets get the desktop keys. On phones, rely on screen-reader actions: each alarm card exposes "Claim", "Acknowledge" and "Open" as custom semantic actions.

**Borrowed patterns.**

- Genetec Mobile.
- Milestone Mobile: alarm list and push.
- Nx Mobile: camera swipe.

**Anti-patterns.**

- A 4 × 4 grid on a phone.
- Swipe-to-acknowledge. Gestures are too easy to trigger in a pocket.
- Physical actions without confirmation.

---

## 5. Alarm presentation system

This section is the single reference for how an alarm looks, sounds and behaves. F1 provides the data model: priority 1 to 4, the states, escalation and outcomes. This section defines how they are presented.

### 5.1 Priority levels

| | **Critical (4)** | **High (3)** | **Normal (2)** | **Low (1)** |
|---|---|---|---|---|
| Meaning | Threat to life, or a confirmed attack in progress. Act now. | A likely security breach or loss of protection. Act within minutes. | Something to check. Act within the shift's normal pace. | Information that still needs a look. Act when free. |
| Default kinds (from `eventPriority` today) | fire, smoke, heat, call point, panic, manual | tamper, door forced, intruder, sprinkler, input, rule | everything else, such as line crossing and analytics | motion |
| Label | "Critical" | "High" | "Normal" | "Low" |
| Icon (Material Symbols) | `crisis_alert` (target shape) | `priority_high` (exclamation mark) | `info` outline (circle) | `low_priority` (down chevron list) |
| Badge style | Filled in the Critical colour, with contrasting text | Tonal fill with a 1 px border in the High colour | Outline only, with text in the Normal colour | Text and icon only, in the Low colour, with no container |
| Colour token | `status.critical` | `status.high` | `status.normal` | `status.low` |
| Sound | Critical tone, repeats every 5 s until someone claims or acknowledges it | High tone, repeats every 30 s until someone selects or claims it | Normal tone, once | None |
| On arrival | Critical strip on every page, and the non-modal alarm pane opens on the alarm monitor. Assertive screen-reader announcement. OS notification if the window is not focused. | Moves to the top of the queue. An alarm notice appears in the alarm pane area and collapses into the pill after 10 s. Polite announcement. | Queue and pill count. Polite announcement when the Alarms page is open. | Queue only. |
| Escalation default (F1) | 2 min | 5 min | 15 min | Off |
| Share of alarms (P3) | about 1% or less | High and Critical together about 5% | about 15% | about 80% |
| Response target (default) | 80% within 30 s, 98.5% within 60 s (BS EN 50518 top-priority alarms such as hold-up and fire; secondary source: NSI) | 80% within 90 s, 98.5% within 180 s (BS EN 50518 other alarms; BS 8418 sets the same times for starting image evaluation) | Set per site; none by default | None |

**Notes.**

- **Colour words.** The colours are named by role, not by hue, so a site can retheme them. The defaults are red for Critical, orange for High, yellow for Normal and grey for Low. Brand navy is never a status colour; today it is used for Normal (`priorityColor`).
- **Faults.** One severity ramp serves alarms, health and faults. A health "critical" uses the Critical token and icon. A health "warning" uses the High token and icon. `faultColor` (#9A5B00 light, #FFB74D dark) is merged into `status.high`.
- **Default kinds.** The kind-to-priority defaults are a starting point. Section 1, P3, gives the target split. Reports shows the actual split. Alarm handling settings show the split next to the dropdowns.

### 5.2 Choosing a priority

Help administrators in Settings > Alarm handling with a two-question matrix, shown as help text beside the dropdowns. This follows EEMUA 191 and ISA-18.2 practice: priority comes from the consequence and the time available to respond.

| | **Must act within 1 min** | **Within 15 min** | **Within the shift** |
|---|---|---|---|
| **Harm to people** | Critical | High | Normal |
| **Loss or damage to property** | High | High | Normal |
| **Loss of protection** (camera or door offline, not recording) | High | Normal | Low |
| **Information** | Normal | Low | Low (or make it an event, not an alarm, P5) |

### 5.3 Alarm states and their encoding

The states come from F1. Their ISA-18.2 equivalents are given where they exist.

| State | Meaning | ISA-18.2 equivalent | Row encoding | Where it appears | Sound |
|---|---|---|---|---|---|
| **Waiting** | Active and nobody has it | Unacknowledged (active) | Priority badge. Bold title. "Waiting 4 min" timer in tabular figures. Left edge bar in the priority colour, 4 px. | Waiting tab, pill count | Per priority (5.1) |
| **Ended, still waiting** | The condition has cleared but nobody has acknowledged it | Return to normal, unacknowledged | As Waiting, with the title in regular weight and the chip "Ended 14:05" | Waiting tab | No repeat: the sound stops when the condition ends, except for Critical |
| **In hand** | Someone has claimed it | (Amax-specific) | Avatar initials, with "Sam has this" or "You have this". The timer continues. | In hand tab. Also in the Waiting tab, under its priority, for others to see. | Repeats stop |
| **Forwarded** | Sent to a named user, and claimed for them | (Amax-specific) | "Forwarded to you by Sam" chip, with the forward arrow icon | Recipient's In hand tab, plus a toast for the recipient | Normal tone once for the recipient |
| **Snoozed** | Hidden from Waiting until a time | Shelved | Snooze icon, with "Snoozed until 14:30 by Sam" | Snoozed tab | None |
| **Back from snooze** | The snooze has expired | Unshelved | As Waiting, with the chip "Back from snooze" for 10 min | Waiting tab | Per priority |
| **Escalated** | Waited past its escalation time | (alarm-management practice; priority does not change) | The chip "Escalated ×2". The priority badge does not change. | All tabs, plus the "Escalated" filter | The escalation sound plays once, for supervisors only, if set |
| **Acknowledged** | Someone has confirmed they have seen it | Acknowledged | Regular weight, with a tick icon and "Acknowledged 14:03 by Sam". No left bar. | History, and In hand until resolved | None |
| **Resolved** | Closed with an outcome | (Amax-specific closure) | An outcome chip, such as "False alarm: weather, animals or light". Muted text. | History | None |

**Encoding rules.**

- **No blinking.** Nothing in a row blinks or pulses. The only pulse in the product is the Critical strip icon, at 1 Hz, and it stops with reduced motion (P28).
- **Weight carries state.** Text weight shows need for action: bold means it needs someone; regular means someone has it or it is done.
- **The bar means waiting.** The left edge bar appears only on rows that are Waiting. It is the one colour field in a row, besides the badge.
- **Times.** Every state shows its time. Waiting time counts up. Snooze shows its end time.

### 5.4 Presentation rules

1. **Sort order.** Sort by priority (highest first), then by start time (oldest first), as in BVMS. F1 already sorts by priority and then time.
2. **Section headers.** Each priority group has a header with a count: "◆ Critical 1". Headers stick while scrolling.
3. **Display priority.** The evidence pane and the alarm pane show the alarm the operator selected. A new alarm takes over the evidence pane only if two things are true: the operator has not touched the pane in the last 10 s, and the new alarm's priority is higher than the one shown. This follows BVMS display priority.
4. **Ownership.** Claiming ("I'm on it", `C`) shows the owner to everyone, as in BVMS. Others can "Take it over", which asks for confirmation only if the owner is active (has acted in the last 2 min): "Sam is working on this. Take it over?"
5. **The alarm pane.** This replaces `AlarmPopupDialog`.
   - It is a non-modal side pane, 400 px wide, on the right of the alarm monitor window.
   - It shows the highest-priority waiting alarm with live and pre-alarm video, and the actions Claim, Open and Acknowledge.
   - It never takes focus. `F8` moves focus into it, and `Esc` returns focus to where it was.
   - It closes when nothing above Normal is waiting, or when the operator closes it. If closed, it reopens on the next Critical.
6. **The Critical strip.**
   - A 40 px strip under the top bar on every page and window.
   - It shows the oldest waiting Critical alarm's kind, place and waiting time, with [Open] and [I'm on it].
   - With more than one Critical: "3 Critical alarms waiting. Oldest: Fire alarm, Warehouse, 1:12" [Open queue].
   - It disappears when no Critical alarm is waiting.
   - It reserves layout space; it never overlays content, so it can never hide focus (WCAG 2.4.11).
7. **After an action.** After Acknowledge or Resolve, select the next waiting alarm at the same or a higher priority. Announce: "Resolved. Next: High, Door forced, Dock 2."
8. **Typing.** If a text field has focus, arriving alarms update counts but never move the selection or the scroll position (P8).

### 5.5 Flood handling

**Detection.** Flood mode is per operator's view, counting the alarms visible to that user:

- It starts when more than 10 alarms arrive within 10 minutes.
- It ends when fewer than 5 arrive within 10 minutes, after at least 5 minutes in flood mode.

These are the ISA-18.2 and EEMUA practice thresholds (section 1, P4).

**In flood mode:**

| Aspect | Normal mode | Flood mode |
|---|---|---|
| Banner | None | "Alarm flood: 46 alarms in the last 10 minutes. Repeats are grouped and only Critical alarms pop up." [Show all] [Why?] |
| Grouping | Each alarm is its own row | Repeats of the same camera and kind are grouped into one row with "×12" and the first and last times. The group's priority is its highest member's. A "Repeating" chip appears once a source has 3 or more alarms in 10 minutes, even outside flood mode. |
| Pop-ups | Per section 5.1 | Critical only. High alarms no longer show a notice. |
| Sound | Per alarm | At most one sound per priority every 10 s. Critical still repeats every 5 s. |
| Bulk actions | Available | Offered on each group: "Acknowledge 12 alarms from Fence N (line crossing)". A note is required. |
| Suggestions | None | "Fence N has sent 31 alarms in 10 minutes. [Snooze this source for 30 min]" (with a reason) |
| Supervisor | None | `alarm.flood_started` notifies supervisors (gap G25). |

**After a flood.** Show a summary card: "Flood from 14:02 to 14:31: 118 alarms, 3 sources. Top source: Fence N (line crossing), 74." [Review in Reports]

### 5.6 Sound policy

1. **Sounds.** There are no more than four sounds: Critical, High, Normal and Forwarded to you. NUREG-0700 allows up to four simple signals.
   - Each sound differs in rhythm, not only pitch, so it works for people with hearing loss in one frequency range and through cheap speakers.
   - The Critical tone is a fast three-pulse pattern. The High tone is a two-pulse pattern. The Normal tone is a single soft chime. IEC 60601-1-8 is the precedent for this priority-by-rhythm coding.
   - The sounds replace `SystemSound.play(SystemSoundType.alert)`, which sounds different on each OS and may be silent on Linux.
2. **One at a time.** At most one sound plays at a time. The highest priority wins.
3. **Repeats.** Critical repeats every 5 s until claimed or acknowledged. High repeats every 30 s until selected or claimed. Normal plays once. Low is silent.
4. **Silence.** `Ctrl+Shift+M`, or the speaker button in the alarm pill, silences current sounds for 60 s. Critical sounds return after 60 s if the alarm is still waiting. This follows NUREG-0700's global silence guidance and its rule that non-critical signals can be turned off.
5. **Quiet mode.** Account > Sounds offers quiet mode for up to 15 minutes, for example during a phone call. It stops High and Normal sounds. It never stops Critical sounds. The alarm pill shows "Quiet until 14:20" while it is on.
6. **Which window plays.** Only the window set as the alarm monitor plays sounds (gap G15). A phone plays sounds only through its push notifications.
7. **Visual twin.** Every sound has a visual twin: a waiting alarm in the queue, the strip or the pane. The alarm pill keeps a "Last sounds" list of the last 20 sounds with their reasons, which serves as captions for audio alerts (section 8).
8. **Volume.** Volume is set per computer in Account > Sounds, with a test button for each sound. The default level should be clearly audible over room noise. NUREG-0700 suggests about 10 dB(A) above ambient. A sound must never be quieter than the OS alert sound.
9. **No music.** No speech or melodies. Spoken alarms may be offered later as an opt-in accessibility feature.

### 5.7 Escalation

- **When.** Escalation follows F1: per-priority minutes, at most once per interval, without changing priority.
- **The operator sees** the "Escalated ×N" chip and an "Escalated" filter.
- **Supervisors** get the `alarm.escalated` event through rules, by email or chat, and in a Supervisor view filter: "Waiting more than escalation time".
- **Wording.** The supervisor sees "Waiting 6 min, escalated". It is never "overdue" or "missed", which blame the operator.

---

## 6. Design system

### 6.1 Token structure

Today colours live in `StateColors` (`ui/theme.dart`), with the roles alarm, motion, offline, normal and recording, plus `faultColor`, `AmaxBrand` and `priorityColor` in `screens/event_prefs.dart`. Replace them with one `ThemeExtension<AmaxTokens>` that has three layers:

1. **Reference values.** Raw hex values, private to `theme.dart`.
2. **System roles.** Material 3 `ColorScheme` roles: surface, onSurface, primary and so on.
3. **Status roles.** In `AmaxTokens`: `critical`, `onCritical`, `criticalContainer`, `onCriticalContainer`, the same four for `high`, `normal` and `low`, then `ok`, `info` (motion and activity), `offline`, `focus` and `selected`.

Widgets use only layers 2 and 3. The old names map like this:

| Old name | New name |
|---|---|
| `alarm` | `critical` |
| `motion` | `info` |
| `offline` | `offline` |
| `normal` | `ok` |
| `recording` | removed: recording as planned is neutral, and "Not recording" uses `high` |

### 6.2 Base surfaces

There are three themes. Light and Dark exist today. Control room is new: neutral near-black with no blue tint, for dimmed rooms (P27).

| Role | Light | Dark | Control room |
|---|---|---|---|
| `surface` (page background) | #F4F6FA | #0B1628 | #0E1114 |
| `surfaceContainerLow` (cards, panes) | #FFFFFF | #111F34 | #161A1F |
| `surfaceContainer` (toolbars, headers) | #EDF1F7 | #1A2B45 | #1C2127 |
| `surfaceContainerHigh` (menus, selected rows) | #E4E9F1 | #22344F | #232930 |
| `onSurface` (primary text) | #0F1E33 (15.5:1) | #E6ECF5 (15.3:1) | #D5DCE4 (13.7:1 on surface, 12.6:1 on cards) |
| `onSurfaceVariant` (secondary text) | #4A586C (6.7:1) | #A9B6C8 (8.0:1 on cards) | #9AA5B1 (7.0:1 on cards) |
| `outline` (input borders, at least 3:1) | #7D8A9C (3.2:1 on surface; today #A3B1C5 at 2.2:1 fails) | #5F7596 (3.5:1 on cards; today #516582 at 2.8:1 fails) | #6B7682 (3.8:1 on cards) |
| `outlineVariant` (dividers, decorative) | #D3DAE4 | #22344F | #262C33 |
| `primary` (buttons, links) | #003E79 brand navy (9.9:1) | #9CC3EE (9.0:1 on cards) | #8FB8E8 (8.5:1 on cards) |
| `onPrimary` | #FFFFFF (10.7:1) | #0B1628 (9.9:1) | #0E1114 (9.2:1) |
| `focus` (focus ring, 2 px) | #2F7FD8 (3.8:1, non-text) | #9CC3EE | #8FB8E8 |
| Video letterbox | #000000 | #000000 | #000000 |

Contrast ratios were computed with the WCAG 2.x formula against the surface named in brackets, or `surface` if none is named. Body text in the Control room theme sits between 12:1 and 14:1, and there is no pure white (P27). `outlineVariant` is decorative only; never use it as the sole boundary of a control.

### 6.3 Status colours

Text and icon values have at least 4.5:1 contrast against both `surface` and `surfaceContainerLow`. The ratio shown is the lower of the two.

| Role | Light | Dark | Control room | Used for |
|---|---|---|---|---|
| `critical` (text, icon) | #C62828 (5.2:1) | #EF7A7A (6.1:1) | #FF6E66 (6.4:1) | Critical priority, critical health |
| `critical` fill, with text on it | #C62828 with #FFFFFF (5.6:1) | #EF7A7A with #3B0A06 (6.3:1) | #FF6E66 with #2A0705 (6.8:1) | Critical badge, Critical strip icon |
| `high` (text, icon) | #B54708 (5.0:1) | #FFB066 (9.2:1) | #F5A04A (8.3:1) | High priority, health warning, "Not recording" |
| `highContainer`, with text on it | #FFE0C7 with #7A3300 (7.3:1); needs a 1 px #B54708 border, because the fill is only 1.25:1 on white | #4A2A0C with #FFC58F (8.4:1) | #3B2610 with #F5A04A (6.8:1) | High badge |
| `normal` (text, icon) | #7A5C00 (5.8:1) | #F2CF5B (10.9:1) | #DDBF4E (9.7:1) | Normal priority |
| `normalContainer`, with text on it | #FFF1C2 with #5C4500 (8.1:1) | #3D3310 with #F2CF5B (8.3:1) | #332C12 with #DDBF4E (7.7:1) | Optional Normal fill, such as a selected chip |
| `low` (text, icon) | #5A6678 (5.4:1) | #9AA9BF (6.9:1) | #8E99A4 (6.0:1) | Low priority |
| `info` (motion, activity) | #1565C0 (5.3:1) | #7DB3F0 (7.6:1) | #6FA8DC (6.9:1) | Motion glyph, timeline motion band, info toasts |
| `ok` | #2E7D32 (4.7:1) | #81C784 (8.2:1) | #6CC28B (8.1:1) | "All working" dot, "Recovered" messages only |
| `offline` | #5F666D (5.4:1; today #6B7178 is a marginal 4.6:1) | #9AA0A6 (6.3:1) | #8E99A4 (6.0:1), always with the `⦸` icon | Offline device, unknown state |

**Rules.**

1. **Same hue order everywhere.** Critical is red, High orange, Normal yellow, Low grey. A site may change values in a theme file, but not the order.
2. **One fill per row.** Only Critical uses a strong fill. High uses a tonal fill with a border. Normal and Low use no fill. This keeps fill area in proportion to urgency, so 80% of rows carry almost no colour (P3).
3. **Offline and Low look alike.** In the Control room theme they share a value. They are told apart by icon and word: `⦸` and "Offline" against the Low chevron and "Low".
4. **Video overlays.** Text over video sits on a scrim of 60% black: white on that scrim is at least 5.7:1, even over white video. Status badges over video always use their filled form.

### 6.4 Spacing

The scale has a 4 px base: 2, 4, 8, 12, 16, 24, 32, 48, 64.

| Use | Standard | Compact | Touch |
|---|---|---|---|
| Gap between tiles | 4 | 2 | 4 |
| Padding inside a card | 16 | 12 | 16 |
| Gap between sections | 24 | 16 | 24 |
| Row padding, horizontal | 16 | 12 | 16 |
| Space between icon and label | 8 | 8 | 8 |

### 6.5 Radius

| Token | Value | Use |
|---|---|---|
| `radius.tile` | 4 | Camera tiles, video. Small radius, so video is not cropped. |
| `radius.chip` | 8 | Chips, badges (today 8) |
| `radius.control` | 10 | Buttons, inputs (today 10) |
| `radius.card` | 12 | Cards, panes (today 12) |
| `radius.dialog` | 16 | Dialogs, sheets (today 16) |
| `radius.pill` | full | Alarm pill, health indicator |

### 6.6 Elevation

Keep today's flat style: elevation 0, with 1 px `outlineVariant` borders and tonal surfaces showing depth. Shadows are used only for surfaces that float above content:

- menus and the palette (level 2);
- dialogs and sheets (level 3);
- toasts (level 3);
- the alarm pane (level 3), with a 1 px outline as well.

In Dark and Control room, use a lighter surface tone in place of a visible shadow.

### 6.7 Typography

The font is Inter, already the brand font, on the Material 3 type scale. Today `fontSizeFactor` is 0.96. Remove it, and use density to control size instead.

| Role | Size / line height | Weight | Use |
|---|---|---|---|
| `displaySmall` | 36 / 44 | 500 | KPI values only |
| `titleLarge` | 22 / 28 | 600 | Page titles |
| `titleMedium` | 16 / 24 | 600 | Pane titles, alarm detail title |
| `bodyLarge` | 16 / 24 | 400 | Detail text |
| `bodyMedium` | 14 / 20 | 400 | Rows, forms |
| `labelLarge` | 14 / 20 | 600 | Buttons, badges |
| `labelMedium` | 12 / 16 | 500 | Tile names, chips, timeline labels |
| `numeric` | as the role it sits in | 500 | Times, counts, timers, with `FontFeature.tabularFigures()` so timers don't jitter |

- Text is never smaller than 12 px.
- Use sentence case everywhere. Priority badges use the plain word ("Critical"). Uppercase is used only in wireframes.
- Limit lines to 80 characters in detail text.

### 6.8 Motion

| Token | Duration | Curve | Use |
|---|---|---|---|
| `motion.fast` | 100 ms | standard | Hover, focus, toggle |
| `motion.medium` | 200 ms | emphasised decelerate | Panes, sheets, row insert |
| `motion.slow` | 300 ms | emphasised | Page transitions, the alarm pane opening |
| `motion.pulse` | 1 Hz, 500 ms on and 500 ms off | linear opacity 100% to 60% | Critical strip icon only |

- With `MediaQuery.disableAnimations`, or the app's own Reduce motion setting, durations become 0 and the pulse stops (P28).
- Rows inserted by live events do not slide in when the operator is scrolling or has focus in the list. They appear without animation, and a "3 new" pill appears at the top.

### 6.9 Icons

Use Material Symbols, outlined, with a filled variant only for the selected state and Critical. There is one icon per concept, and the map lives in `ui/icons.dart`.

| Icon | Concept |
|---|---|
| `crisis_alert` | Critical |
| `priority_high` | High |
| `info` | Normal |
| `low_priority` | Low |
| `videocam_off` (or the `⦸` glyph) | Offline |
| `directions_run` | Motion |
| `fiber_manual_record` | Recording, neutral |
| `do_not_disturb_on` | Not recording, High |
| `door_front` | Door |
| `snooze` | Snoozed |
| `forward` | Forwarded |
| `check` | Acknowledged |
| `task_alt` | Resolved |
| `trending_up` | Escalated |
| `bookmark` | Bookmark |
| `folder_special` | Incident |

### 6.10 Components

Each component is specified by its anatomy, variants, states and accessibility.

#### 6.10.1 Status chip

- **Anatomy.** An icon, 16 px, and a word, `labelMedium`, with optional time ("since 02:10").
- **Variants.** Neutral (normal states, text only), abnormal (status colour on icon and text), and filled (over video).
- **Rules.**
  - The word is required.
  - The icon is required for abnormal states.
  - Height is 24 px in Standard density. It is not interactive by default; if it is, it is 40 px tall.
- **Semantics.** `Semantics(label: 'Offline since 02:10')`, with the icon excluded.

#### 6.10.2 Priority badge (F1 `PriorityBadge`)

- **Anatomy.** An icon and a word, with the style per section 5.1.
- **Sizes.** Small (20 px, in rows) and medium (28 px, in detail headers).
- **Colour use.** The badge is never colour alone. The word is never shortened or replaced by a number. Where space is tight, drop the container and keep the icon and word.
- **Semantics.** Label "Critical priority". The badge is not focusable itself; the row carries the focus.

#### 6.10.3 Camera tile

```
+--------------------------------------------+
| 3  Dock 3                       ⬤ motion  ⋯ |  header: number, name, status glyphs, menu
|                                            |
|                video                       |
|                                            |
| ⦸ Offline since 02:10        [Retry]       |  state line, only when abnormal
+--------------------------------------------+
```

- **Header overlay.** Always visible, on a 60% scrim. It shows:
  - the logical number;
  - the name, truncated with a tooltip;
  - status glyphs: motion, analytics outline, "Playback 14:03" (in the info colour, with a `history` icon), and a lock icon when another user has PTZ control.
- **Controls.** Menu, snapshot, bookmark, replay, PTZ and close. They appear when the tile is selected, focused, hovered, or on touch after a tap. They are excluded from focus traversal while hidden (`ExcludeFocus`). This fixes core-15.
  - Desktop buttons are 40 px, not today's 30 px.
- **Selection.** A 2 px `focus` outline, offset 2 px inside the tile. A keyboard focus ring and selection may coincide; they use the same ring, because selection follows focus on the wall.
- **Alarm.** When the tile's camera has a waiting alarm of High or above, show a 3 px inner border in the priority colour and a badge in the header. Nothing flashes; a re-trigger gives one 300 ms pulse.
- **Error states.** These take the tile body: Connecting, No video, Not allowed, Server unreachable, Offline since … (section 4.1).
- **Semantics.** "Tile 3, Dock 3, live, offline since 02:10". The video texture is wrapped in `ExcludeSemantics`. The tile has custom actions: Open full size, Recordings, Remove from tile.

#### 6.10.4 Timeline

- **Anatomy.**
  - A time axis with adaptive ticks: hours, 10 minutes, minutes.
  - Track 1, this camera, 16 px.
  - Track 2, the view, 8 px.
  - Event markers: priority icons and `▼` bookmarks.
  - The selection band.
  - The playhead, with its time label.
  - A legend button.
- **Encodings.** See section 4.6. Recorded is the neutral `onSurfaceVariant` at 50%. Motion is `info`. A gap is a hatch pattern. Markers keep their shapes when zoomed out; markers that collide merge into a count.
- **Interaction.** Click to seek. Drag to scrub. `Shift`+drag selects a range. The wheel zooms around the cursor, `Ctrl`+wheel scrolls, and pinch zooms on touch. `[` and `]` set the selection.
- **Semantics.** The timeline is a slider: "Playback position, 14:02:31". Arrow keys step 5 s. Page Up and Page Down step by one tick. Each marker is reachable through a "Markers" list button, which the screen reader reads in order.

#### 6.10.5 Event row

```
| ▌ ◆ Critical  Fire alarm                    Waiting 0:42 |
| ▌   Warehouse · Call point 3          You have this   ⋯ |
```

- **Anatomy.**
  - A left bar, shown only when Waiting.
  - A checkbox, shown in selection mode or on focus or hover.
  - The priority badge.
  - The title (kind and object).
  - The place.
  - The state and owner.
  - The time, right-aligned, in tabular figures.
  - An overflow menu.
- **Height.** Two lines: 64 px in Standard, 52 px in Compact and 72 px in Touch. A one-line variant is used for the event dock: 40, 36 or 48 px.
- **States.** Default, hover, focused (2 px focus ring), selected (`surfaceContainerHigh` fill and checkbox ticked) and disabled (no actions; reason in a tooltip).
- **Semantics.** One focusable node per row. The label reads "Critical. Fire alarm. Warehouse, call point 3. Waiting 42 seconds. You have this." Custom actions: Acknowledge, Resolve, Snooze, Claim, Open.

#### 6.10.6 KPI tile

- **Anatomy.**
  - A label: "Median time to acknowledge".
  - A value in `displaySmall` with tabular figures: "41 s".
  - A comparison: "↓ 6 s vs previous 7 days".
  - A target line: "Target 30 s".
  - An optional sparkline.
- **Colour.** A tile is neutral unless it is outside target. Then it shows the High icon and the words "Above target". The value itself stays in `onSurface`.
- **Semantics.** "Median time to acknowledge, 41 seconds, down 6 seconds on the previous 7 days, target 30 seconds, above target."

#### 6.10.7 Empty state (existing `EmptyState(icon, title, message, action)`)

- **Anatomy.** An icon (48 px, `onSurfaceVariant`), a title, a one-sentence message and at most one primary action plus one link.
- **Rules.**
  - Say what will appear here, and how to make it appear.
  - Neutral colours only.
  - Good news is not an error: "Nothing waiting" is not drawn as a warning.
- **Variants.**
  - First use: explains the feature.
  - No results: offers to widen the search.
  - Not allowed: says who can grant access.

#### 6.10.8 Command palette (F5)

```
+-----------------------------------------------------------+
| > dock 2                                                  |
+-----------------------------------------------------------+
| Cameras                                                   |
|   Open camera Dock 2                               Enter  |
|   Show Dock 2 in selected tile                  Alt+Enter |
| Alarms                                                    |
|   ▲ Door forced · Dock 2 · 3 min                          |
| Actions                                                   |
|   Unlock Dock 2 east door…            (asks to confirm)   |
| Pages                                                     |
|   Go to Doors                                     Alt+6   |
+-----------------------------------------------------------+
```

- **Size and place.** 640 px wide, centred, 20% from the top, with at most 8 results visible.
- **Results.** Grouped: Pages, Cameras, Views, Alarms, Actions, Settings. Each result shows its shortcut on the right (P11).
- **Matching.** Fuzzy matching on names, synonyms ("ack" finds Acknowledge) and logical numbers ("12" finds camera 12).
- **Physical actions** show "…" and "(asks to confirm)". They open `PhysicalActionDialog`; they never run straight from the palette.
- **Empty query** shows recent items and recent alarms.
- **Semantics.** The input has `Semantics(textField: true)`. Results form a list. The active result is announced as it changes ("Open camera Dock 2, 1 of 6").

### 6.11 Density modes

Density is set in Account > Density, per computer. The default is Standard on desktop and Touch on phones and tablets.

| Mode | Minimum target | Row height (two-line, one-line) | Tile gap | Base text | Use |
|---|---|---|---|---|---|
| **Touch** | 48 × 48 dp | 72, 48 | 4 | 16 | Phones, tablets, touch-screen desks |
| **Standard** | 40 × 40 px | 64, 40 | 4 | 14 | Desktop default |
| **Compact** | 32 × 32 px (spacing keeps 24 px clear of neighbours, WCAG 2.5.8) | 52, 36 | 2 | 14 (12 for secondary text) | Control-room desks with many panes, or Extra-large screens |

Map these to Flutter's `VisualDensity`: comfortable for Touch, standard for Standard, and compact for Compact. Use the explicit sizes above for Amax components, so density does not depend on the platform default.

---

## 7. Interaction patterns

### 7.1 Drag and drop

| Drag | Drop target | Result | Alternative without dragging (WCAG 2.5.7) |
|---|---|---|---|
| Camera from the list | Wall tile | Replaces the tile's camera, with Undo | Select the tile and double-click the camera, or press `/`, type the number and `Enter`, or use the tile menu "Show camera…" |
| Tile | Another tile | Swaps the two | Tile menu "Move to tile…" |
| Camera, view or map | Monitor window | Shows it there | "Send to window…" in the menu |
| Alarm, clip or bookmark | Incident in the list | Adds it to the incident | "Add to incident" (`I`) |
| Device | Map plan (edit mode) | Places the device | "Place on map" with a coordinate form |

**Rules.**

- **During the drag.** Show a ghost with the camera name and a target highlight (2 px `focus` outline). Show a not-allowed cursor over invalid targets.
- **Start threshold.** A drag starts after 8 px of movement on desktop, and after a 400 ms long press on touch. That way a vertical swipe on touch scrolls the list and does not start a drag (fixes core-18).
- **Undo.** Every drop that replaces something offers Undo.
- **Escape.** `Esc` cancels a drag in progress.

### 7.2 Multi-select and bulk actions

- **Entering selection mode.**
  - `Space` toggles the focused row (F5).
  - `Shift+↓` and `Shift+↑` extend the selection.
  - `Ctrl+A` selects all visible rows.
  - A pointer click on the checkbox toggles one row; `Shift`+click selects a range.
  - On touch, a long press enters selection mode.
- **The selection bar.** It replaces the list header while anything is selected: "12 selected (1 Critical, 3 High)" [Acknowledge] [Snooze] [Add to incident] [Clear].
- **Bulk acknowledge (F1, up to 200).** This shows a summary step, not a yes/no question:
  - "Acknowledge 12 alarms: 1 Critical, 3 High, 8 Normal."
  - A note field, required when the batch has more than 10 alarms or includes any Critical.
  - If the batch includes Critical alarms, a checkbox: "Include the Critical alarm."
  - The button repeats the count: [Acknowledge 12].

  This prevents errors (P21) without asking "Are you sure?".
- **Partial failure.** "Acknowledged 11 of 12. 1 was already acknowledged by Sam." The failed one stays selected.
- **Stale selection.** The selection survives new arrivals. Rows that leave the current filter, for example because someone else acknowledged them, are removed from the selection with a note: "2 alarms were handled by others."

### 7.3 Command palette

The command palette is specified in F5 and section 6.10.8. Further rules:

- **Global key.** `Ctrl/Cmd+K` opens the palette from anywhere, including from a text field (F5).
- **Closing.** `Esc` closes it and returns focus to where it was.
- **What it contains.** It indexes:
  - pages;
  - cameras, with their numbers, names and groups;
  - views;
  - the top 20 waiting alarms;
  - open incidents;
  - actions;
  - settings pages.
- **Roles.** Results respect role and camera access. An action the user cannot do is not listed.
- **Learning shortcuts.** It shows each result's shortcut, so the palette teaches the keyboard map.
- **Arguments.** An action that needs an argument opens a second step, such as "Snooze selected alarm…" leading to a choice of 5, 15 or 60 minutes.

### 7.4 Keyboard map

**Rules.**

- **Text fields.** Shortcuts never fire while a text field has focus, except `Esc` and `Ctrl/Cmd+K` (F5).
- **Single-key shortcuts** (letters, digits, `/`, `?`) work only when the page body has focus, and can be turned off in Account > Keyboard (WCAG 2.1.4).
- **Physical actions** never have a single-key shortcut (P20).
- **The shortcuts sheet** (`?`) lists every key in this table, grouped by area, and shows only keys that apply to the user's role.

The Status column says where each shortcut comes from:

- **F5**: specified in v0.19.
- **Proposed**: this blueprint.
- **Today**: exists in the code now.

| Area | Key | Action | Status |
|---|---|---|---|
| Global | `Ctrl/Cmd+K` | Command palette | F5 |
| Global | `Alt+1` … `Alt+7` | Live, Focus, Alarms, Incidents, Search, Doors, Maps (stable slots) | F5, with stable slots proposed |
| Global | `?` | Keyboard shortcuts sheet | F5 |
| Global | `/` | Search on this page (camera search on Live) | F5 for Live; proposed for other pages |
| Global | `Esc` | Close menu, sheet, palette or full screen; cancel a drag | Today (F11 and Esc in `live.dart`) |
| Global | `F6` / `Shift+F6` | Next or previous region (list, main, dock, alarm pane) | Proposed |
| Global | `F8` | Move focus to the alarm pane or Critical strip; `Esc` returns | Proposed |
| Global | `Ctrl+Shift+M` | Silence sounds for 60 s (Critical sounds return) | Proposed |
| Global | `Ctrl/Cmd+Z` | Undo the last reversible action | Proposed |
| Global | `Ctrl/Cmd+,` | Settings (admin) | Proposed |
| Live | Arrow keys | Move the selected tile | F5 |
| Live | `1`–`9` | Select tile N | F5 |
| Live | `Enter` | Open the selected tile full size | F5 |
| Live | `F11` | Full-screen wall | F5 (today) |
| Live | `Ctrl/Cmd+1` … `4` | Layout 1 × 1, 2 × 2, 3 × 3, 4 × 4 | F5 |
| Live | `R` | Recordings of the selected tile | F5 |
| Live | `/`, number, `Enter` | Put camera N in the selected tile | Proposed (needs logical numbers, G47) |
| Live | `Delete` | Remove the camera from the tile (Undo) | Proposed |
| Live | `Shift+R` | Instant replay of the last 30 s in the tile | Proposed |
| Live | `B` | Bookmark now on the selected tile's camera | Proposed |
| Live | `P` | PTZ mode on the selected tile (arrows then move the camera) | Proposed |
| Live | `E` | Toggle the Event tile | Proposed |
| Alarms | `J` / `K`, `↓` / `↑` | Next or previous alarm | F5 |
| Alarms | `A` | Acknowledge | F5 |
| Alarms | `R` | Resolve | F5 |
| Alarms | `S` | Snooze | F5 |
| Alarms | `C` | Claim, or let go | F5 |
| Alarms | `P` | Play recording | F5 |
| Alarms | `Space` | Toggle selection | F5 |
| Alarms | `Enter` | Open detail (on narrow layouts) | Proposed |
| Alarms | `F` | Forward | Proposed |
| Alarms | `I` | Add to incident | Proposed |
| Alarms | `N` | Focus the note field | Proposed |
| Alarms | `O` | Open camera | Proposed |
| Alarms | `Shift+A` | Acknowledge the selection (summary step) | Proposed |
| Alarms | `Ctrl/Cmd+A` | Select all visible | Proposed |
| Alarms | `Esc` | Clear the selection | Proposed |
| Playback | `Space` | Play or pause | Proposed |
| Playback | `←` / `→` | Back or forward 5 s | Proposed |
| Playback | `Shift+←` / `Shift+→` | One frame (paused) | Proposed |
| Playback | `Ctrl+←` / `Ctrl+→` | Previous or next event or bookmark | Proposed |
| Playback | `↑` / `↓` | Faster or slower | Proposed |
| Playback | `[` / `]` | Set start or end | Proposed |
| Playback | `Ctrl/Cmd+E` | Export the selection | Proposed |
| Playback | `B` | Bookmark | Proposed |
| Playback | `+` / `−` | Zoom the timeline in or out | Proposed |
| Playback | `L` | Go live | Proposed |
| Playback | `Home` / `End` | Start of day or latest recording | Proposed |
| Camera and PTZ | Arrow keys (hold) | Pan and tilt; stop on release | Proposed (today `ui/ptz.dart` handles Enter and Space only) |
| Camera and PTZ | `+` / `−` or `Page Up` / `Page Down` | Zoom in or out (hold) | Proposed |
| Camera and PTZ | `Shift` with the above | Faster | Proposed |
| Camera and PTZ | `1`–`9` | Go to preset N | Proposed |
| Camera and PTZ | `H` | Home position | Proposed |
| Incidents | `N` | New incident | Proposed |
| Incidents | `E` | Edit | Proposed |
| Incidents | `M` | Add note; `Ctrl/Cmd+Enter` saves | Proposed |
| Doors | `J` / `K`, `Enter`, `/` | Move, open, find. No unlock key. | Proposed |
| Maps | `+` / `−`, arrows, `Esc` | Zoom, pan, up a level | Proposed |
| Settings | `Ctrl/Cmd+S` | Save | Proposed |
| Settings | `Ctrl/Cmd+F` | Search settings | Proposed |

**Conflicts that were checked.**

- `Ctrl+1..4` is used only for layouts. Pages use `Alt`.
- `R` means Recordings on Live and Resolve on Alarms. These are different pages and are shown that way in the sheet.
- `P` means PTZ mode on Live and Play on Alarms, for the same reason.
- `Ctrl/Cmd+M` is avoided because macOS uses `Cmd+M` to minimise.
- `F11` is avoided on macOS, where it shows the desktop by default. The Live toolbar button and `Ctrl+Cmd+F` are the macOS equivalents.

### 7.5 PTZ and joystick

**Keyboard and pointer.**

- **Holding a key.** Hold to move and release to stop. If the window loses focus, or the key-up is missed, the camera stops within 500 ms: send a "stop" on blur and on a watchdog timer.
- **Click-to-centre.** Click on the video to centre that point, where the camera supports it.
- **Wheel zoom.** The wheel zooms the PTZ camera when the tile is in PTZ mode, and zooms digitally otherwise. Show which mode is active: "PTZ" or "Digital zoom 2×".
- **Control lock.** When another user is moving the camera, show "Sam is controlling this camera" with a lock icon. Higher roles may take control, which notifies the other user (gap G48).

**Joystick mapping.** Target USB HID CCTV controllers such as the AXIS T8311 joystick, T8312 keypad and T8313 jog dial, and generic HID joysticks.

| Control | Live | Playback |
|---|---|---|
| Stick X / Y | Pan / tilt, proportional speed | Not used |
| Stick twist (Z) | Zoom | Not used |
| Stick button 1 | Select the next tile | Select the next tile |
| Keypad digits, then `CAM` | Put camera N in the selected tile | Put camera N in the selected tile |
| Keypad digits, then `PRESET` | Go to preset N | Not used |
| Keypad `MON` | Select the window or monitor N | Select the window or monitor N |
| Jog | Not used | Step frames |
| Shuttle | Not used | Speed, from 16× reverse to 16× forward; centre pauses |
| Keypad `ACK` (if mapped) | Acknowledge the selected alarm | Acknowledge the selected alarm |

Flutter has no built-in HID joystick support on desktop, so this needs a platform plugin (gap G48). One table maps every action to the keyboard, joystick and on-screen control, as HikCentral does. The shortcuts sheet shows the joystick column when a controller is connected.

### 7.6 Multi-monitor

- **Window roles.** Each window has a role chosen when it is opened: Main (with navigation), Wall (a view, without navigation), or Alarm monitor (the alarm pane and evidence, full height). The role is shown in a slim header.
- **Alarm monitor.** Exactly one window is the alarm monitor. By default it is the main window. It plays sounds and shows the alarm pane. Other windows show only the Critical strip and the pill (gap G15).
- **Layouts.** Window layouts (the monitor, the position and what each window shows) are saved per computer and restored at sign-in. If a monitor is missing, its windows open on the primary monitor with "Wall 2 (monitor not found)".
- **Following selection.** Selecting a camera or alarm in the main window can drive a chosen Wall window ("Follow selection"). This is off by default.
- **Preferences.** Preferences are shared across windows through one store with change notifications, to fix the race between windows (core-2).
- **Full screen.** A full-screen wall keeps the Critical strip and the alarm pill, so an operator on an F11 wall still sees Critical alarms (core-5, core-12).

### 7.7 Notifications and toasts

There are five surfaces, each with one job.

| Surface | Used for | Lifetime | Announcement |
|---|---|---|---|
| Critical strip | Critical alarms waiting | While any Critical is waiting | Assertive |
| Alarm pane notice | High alarms on arrival | 10 s, then collapses into the pill | Polite |
| Toast (`SnackBar`) | Feedback on the user's own action, with Undo | At least 10 s when it has an action, 4 s otherwise. Pauses on hover or focus. | Polite |
| Banner (under the top bar) | Connection lost, session ended, flood mode, degraded fleet ("Site B unreachable since 14:05") | Until the condition ends | Polite, once |
| OS notification | Critical and High alarms when the window is not focused; "Forwarded to you" | Platform default | The platform's |

**Rules.**

- **No alarms in toasts.** Toasts never carry incoming alarms. Today `_onAlert` shows a 10 s `SnackBar` for alerts (gap G29).
- **Stacking.** At most one toast at a time; a new toast replaces the old one. Toasts sit bottom-centre, above the event dock, and never cover the selected row.
- **Grouping.** Repeated announcements are grouped: "5 new alarms, 1 High", not five separate announcements.

### 7.8 Confirmations or undo

| Action | Treatment | Notes |
|---|---|---|
| Acknowledge | Immediate. Toast "Acknowledged. Undo". | Today it confirms (`_AckDialog`). Undo needs a server "unacknowledge within 60 s" endpoint, audited (gap G36). Until that exists, act immediately with no undo: acknowledging is low-risk and recorded. |
| Resolve | Form dialog with outcome and note; no extra confirmation | Undo means "Reopen within 60 s" (gap G36) |
| Claim, Let it go | Immediate; the opposite action reverses it | |
| Snooze | Immediate. Toast "Snoozed until 14:30. Undo". | Undo un-snoozes (`minutes: 0` in F1) |
| Forward | Immediate. Toast "Forwarded to Sam". | The recipient can forward it back |
| Bulk acknowledge | Summary step (section 7.2) | Error prevention, not a confirmation |
| Take it over from an active owner | Confirm: "Sam is working on this. Take it over?" | Protects a colleague's work |
| Remove a camera from a tile, move or swap tiles | Immediate, with Undo | |
| Close or delete a view | Immediate, with Undo for 10 s; the view is deleted when the toast ends | Today it deletes with no undo (core-13) |
| Delete a bookmark, note or map pin | Immediate, with Undo | |
| Delete a map | Confirm: "Delete map Ground floor? Cameras stay; their places on this map are lost." [Keep map] [Delete map] | Today it already confirms |
| Delete a camera, user, rule or integration | Confirm, naming the consequence | Irreversible configuration loss |
| Restart a camera | Confirm: "Restart Dock 3? Video stops for about 1 minute." | Today `setup.dart` confirms |
| Unlock or lock a door, pulse an output or relay, siren, arm or disarm | `PhysicalActionDialog`: names the device and effect; initial focus on Cancel; optional second person | P20. Doors confirm today; outputs and relays do not (gap G11). |
| Move PTZ | Immediate; you can see the result | |
| Overwrite a PTZ preset | Confirm: "Replace preset 3 'Gate'?" | It cannot be undone on most cameras |
| Restore a backup | Strong confirmation: type the server name | Replaces all settings |
| Export | Immediate, with progress and Cancel | Export cannot be cancelled today (media-18, gap G37) |
| Sign out | Immediate, unless an export is running: "An export is still running. Sign out and stop it?" | |

**PhysicalActionDialog anatomy.**

```
+--------------------------------------------------+
| Unlock Dock 2 east door?                         |
|                                                  |
| The door unlocks for 5 seconds.                  |
| Camera: Dock 2 [live thumbnail]                  |
| This is logged against your name (Sam Morgan).   |
|                                                  |
|                       [Cancel]   [Unlock door]   |
+--------------------------------------------------+
```

- The title is a question that names the device. The body states the effect and its duration.
- A live thumbnail of the linked camera is shown, so the operator can see who is at the door.
- The confirm button repeats the verb. It is never "OK" or "Yes".
- Initial focus is on Cancel. `Enter` activates the focused button, so pressing `Enter` straight away cancels.
- With the two-person rule on (per output, admin setting), the button reads "Ask for second approval". A second operator gets a request to approve within 60 s (gap G53).

### 7.9 Forms

- **Labels.** Put labels above fields, in sentence case. Hints go under the label, not as placeholder text. Units go in the label: "Escalate after (minutes)".
- **Validation.** Validate a field when it loses focus, and the whole form on Save. Errors go under the field and say how to fix it: "Enter a number from 1 to 480". Long forms also show an error summary at the top, with links to the fields (GOV.UK pattern).
- **Save.** Keep Save enabled. On Save, validate, then focus the first error. A disabled Save button does not explain itself.
- **Defaults.** Fill in good defaults and show what they mean: "Keep video for 30 days, about 1.8 TB for 20 cameras".
- **Unsaved changes.** Warn before leaving (section 4.11). Save with `Ctrl/Cmd+S`.
- **Times and dates.** Use 24-hour times. Show the date as "13 Dec 2026". Pickers allow typing. Ranges cannot end before they start.
- **Secrets.** Password and token fields have "Show". Pasting is allowed, so password managers work (WCAG 3.3.8). Two-factor codes accept paste.
- **Long lists** (outcomes, cameras, users) get search once they pass 7 items (P18).

---

## 8. Accessibility checklist for Flutter

The target is WCAG 2.2 AA (P29). Each check names the success criterion, how to build it in Flutter, and how to test it. Automated checks use `flutter_test` accessibility guidelines (`meetsGuideline`) in widget tests on the main screens at each density.

| # | Check | WCAG 2.2 | How in Flutter | How to test |
|---|---|---|---|---|
| A1 | Every interactive control has a name | 4.1.2, 2.5.3 | Give every `IconButton` a `tooltip`. Use `Semantics(label:)` on custom controls. The visible label text appears in the accessible name. | `meetsGuideline(labeledTapTargetGuideline)` |
| A2 | Status is in words, not only colour | 1.4.1, 1.3.1 | Status widgets build their `Semantics` label from the word: "Critical priority", "Offline since 02:10" | Greyscale golden test; semantics tree snapshot |
| A3 | Rows read as one unit, in a sensible order | 1.3.1, 1.3.2 | `MergeSemantics` per row. The label order is priority, title, place, state, time (section 6.10.5). | Semantics snapshot test |
| A4 | Row actions are available without a pointer | 2.1.1 | `Semantics(customSemanticsActions: …)` for Acknowledge, Resolve, Snooze, Claim and Open. `Shortcuts` and `Actions` for keys. | Screen reader pass; widget test invoking a custom action |
| A5 | New alarms are announced, without chatter | 4.1.3 | `SemanticsService.announce` (or its multi-view successor in newer Flutter): assertive for Critical, polite otherwise. Group bursts within 2 s into one message. `Semantics(liveRegion: true)` on the pill count. | Unit test of the announcer's grouping; manual pass with NVDA and VoiceOver |
| A6 | Focus order follows reading order, region by region | 2.4.3 | A `FocusTraversalGroup` per region, with `ReadingOrderTraversalPolicy`. `F6` cycles regions. | Keyboard script test, tabbing through each page |
| A7 | Focus is always visible | 2.4.7, 2.4.13 (AAA, aim) | One focus ring: 2 px `focus` colour, 2 px offset. Use `FocusableActionDetector` on custom controls. Never remove the ring for mouse users only. | Golden test of focused states |
| A8 | Focus is never hidden by the strip, pane or toasts | 2.4.11 | The Critical strip and alarm pane take layout space and do not overlay. Toasts avoid the focused row. Call `Scrollable.ensureVisible` on focus. | Widget test: focus the last row while the strip shows; the row is fully visible |
| A9 | No keyboard traps; hidden controls are not focusable | 2.1.2 | Hidden tile controls sit in `ExcludeFocus` while hidden (core-15). Dialogs trap focus only while open, and `Esc` closes them. | Keyboard script; `ExcludeFocus` test |
| A10 | Single-key shortcuts are scoped and can be turned off | 2.1.4 | Bind letter keys inside page-level `Shortcuts`, active only when the page body has focus. Add the Account > Keyboard switch. | Widget test: the switch off means `A` does nothing; typing in a field never triggers shortcuts (F5) |
| A11 | Text contrast is at least 4.5:1, large text at least 3:1 | 1.4.3 | Use the tokens in sections 6.2 and 6.3 only | `meetsGuideline(textContrastGuideline)` in all three themes |
| A12 | Non-text contrast is at least 3:1 (input borders, focus ring, icons that carry meaning) | 1.4.11 | Fix `outline` in Light (#7D8A9C) and Dark (#5F7596) | Token unit test computing ratios |
| A13 | Targets are at least 24 × 24 px, with Amax's own minimum of 40 px (Standard) or 48 dp (Touch) | 2.5.8 | Set sizes from density tokens. Use `materialTapTargetSize: padded` in Touch. | `androidTapTargetGuideline` (48) in Touch; a custom 40 px guideline in Standard; `iOSTapTargetGuideline` on iOS |
| A14 | Text scales to 200% without loss | 1.4.4 | No fixed heights on text containers. Tile names truncate with a tooltip. Rows grow. | Widget tests under `MediaQuery(textScaler: TextScaler.linear(2))` on each page |
| A15 | Layout reflows at 320 px wide | 1.4.10 | The Compact layout (section 3.3) handles narrow desktop windows too | Golden test at 320 × 640 |
| A16 | Reduced motion is honoured everywhere | 2.3.3 (AAA, aim), 2.2.2 | A helper `motionOf(context)` returns 0 durations when `MediaQuery.disableAnimationsOf(context)` is true or the app setting is on. Today only `maps.dart` honours it. | Widget test: no `AnimationController` ticks with reduced motion |
| A17 | Nothing flashes more than 3 times a second | 2.3.1 | Only the 1 Hz Critical pulse; no other periodic animation | Lint for controller periods under 333 ms |
| A18 | Moving content can be paused | 2.2.2 | Auto-cycling views (tours), the Event tile countdown and live counters have Pause. Video is exempt because it is the content. | Manual check |
| A19 | Audio alerts have visual equivalents and captions | 1.2.1 (by analogy), 1.4.2 | Every sound has a visible alarm. The "Last sounds" list in the pill names each sound and its reason. Camera audio shows a "Listening: Dock 2" indicator. Two-way audio shows "Talking". | Unit test: every sound call carries an alarm id; manual check |
| A20 | Every drag has a single-pointer alternative | 2.5.7 | Section 7.1 menus | Widget test of each menu path |
| A21 | Timed messages can be read in time | 2.2.1 | Toasts with actions last at least 10 s and pause on hover or focus. Warn before the session ends, with "Stay signed in". | Widget test of toast timing |
| A22 | Errors are identified, described and suggest a fix | 3.3.1, 3.3.3 | Section 7.9. `InputDecoration.errorText` with a fix. Error summary on long forms. | Widget tests on Settings forms |
| A23 | Sign-in works with password managers and paste | 3.3.8 | Use `AutofillGroup` and `autofillHints`, and don't block paste in password or code fields | Manual check on each OS |
| A24 | Consistent navigation and help | 3.2.3, 3.2.6 | Top bar order is fixed (section 3.1). `?` and the help link are in the same place on every page. | Screenshot comparison |
| A25 | Video is not announced as noise | 1.1.1 | Wrap textures in `ExcludeSemantics`. The tile label describes the camera and state. | Semantics snapshot |
| A26 | Language is set for correct pronunciation | 3.1.1 | `MaterialApp(locale: Locale('en', 'GB'))` with localisation delegates | Manual screen reader check |
| A27 | Screen readers work on each platform | 4.1.2 | Test with NVDA or Narrator on Windows, VoiceOver on macOS and iOS, and TalkBack on Android. Flutter's support for Linux desktop screen readers is limited; test with Orca and document the gaps (gap G54). | Manual pass every release, using a script of the alarm-handling task |
| A28 | Colour-vision safety | 1.4.1 | Critical (red) and OK (green) never sit side by side with colour as the only difference. Shapes differ for each priority. | Review with deuteranopia and protanopia simulation |

**Manual release check, about 30 minutes.** With a screen reader on and the mouse unplugged:

1. Sign in.
2. Open Alarms.
3. Claim the top alarm.
4. Play its recording.
5. Add it to a new incident.
6. Resolve it with an outcome.
7. Open Health.

Then repeat at 200% text size and in the Control room theme.

---

## 9. Microcopy guide

### 9.1 Voice and tone

- **Calm and plain.** Operators read this under stress. Use short sentences and common words. No exclamation marks, and no jokes in alarms or errors.
- **Specific.** Name the camera, door, time and number: "Dock 3 is offline since 02:10", not "A device has a problem".
- **Active and present tense.** "Recording stopped", not "Recording has been stopped".
- **Say what to do next.** Every error and empty state ends with the next step, or says that nothing is needed.
- **No blame.** "We couldn't save", not "You entered an invalid value". "Waiting 6 min", not "Overdue" or "Missed".
- **Sentence case** everywhere, including buttons and titles.
- **British English** throughout: colour, recognise, licence (noun), organise, centre.
- **Buttons are verbs that say what happens:** "Unlock door", "Delete camera", "Download report". Never "OK", "Yes" or "Submit".
- **People's names, not usernames,** where known: "Sam has this".

### 9.2 Word list

| Use | Don't use | Notes |
|---|---|---|
| Alarm | Alert, event (for something that needs a response) | An alarm needs a response. An event is a record (P5). |
| Event | Alarm (for records) | |
| Acknowledge | Ack, confirm, accept | "Acknowledged 14:03 by Sam" |
| I'm on it, Let it go, Take it over | Claim, unclaim, assign to me | Today's words; keep them. "Claim" is fine in docs and shortcut sheets. |
| In hand | Claimed, assigned, owned | State name |
| Waiting | Unacknowledged, pending, new | State name |
| Resolve, outcome | Close, disposition, clear | "Disposition" is the API word (F1) only |
| Snooze | Shelve, suppress, mute | ISA-18.2 says "shelve"; operators say "snooze" |
| Forward | Escalate (for sending to a person) | |
| Escalated | Overdue, missed, late | Escalation is automatic and blame-free |
| Critical, High, Normal, Low | P1–P4, Urgent, Info, Severity 1 | Never a bare number in the UI |
| Sign in, Sign out | Log in, Log out, Login | Today the screen says "Sign in", its button "Log in", and the menu "Log out" (gap G33) |
| Camera | Channel, device (when it is a camera), stream | "Device" is for non-camera hardware |
| Recording | Footage, video file, archive | "Export" for a saved file |
| Offline | Down, disconnected, dead | The server can't reach the device |
| No video | Stream error, codec error | Connected, but the picture is not arriving |
| Not recording | Recording failed, REC off | |
| Unlock, lock | Open, release (for doors) | "Open" is the door's position |
| Incident | Case, ticket, occurrence | |
| Bookmark | Marker, flag, tag | |
| Export | Download (for clips), save clip | "Download" is for reports and CSV files |
| View | Layout (for a saved set of cameras) | "Layout" is the grid shape: 2 × 2 |
| Health | Status, diagnostics, monitoring | |

### 9.3 Formats

| Thing | Format | Example |
|---|---|---|
| Time | 24-hour, with seconds in evidence | 14:05, 14:05:31 |
| Date | Day month year, month abbreviated | 13 Dec 2026 |
| Date and time in evidence | With zone | 13 Dec 2026 14:05:31 GMT |
| Relative time (queues) | Short units | 42 s, 4 min, 2 h 5 min, yesterday 23:10 |
| Waiting timer | m:ss under 10 min, then minutes | 0:42, 9:59, 12 min |
| Counts | Digits, with thousands separators | 1,204 alarms |
| Percentages | Whole numbers, unless under 10 | 38%, 2.5% |
| Storage | Two significant figures | 1.8 TB, 640 GB |
| Durations of video | h:mm:ss | 0:01:30 |

### 9.4 Examples

**Alarms.**

| Situation | Text |
|---|---|
| Row title | "Door forced: Dock 2 east door" |
| Critical strip, one alarm | "Fire alarm at Warehouse, call point 3. Waiting 0:42." [Open] [I'm on it] |
| Critical strip, several | "3 Critical alarms waiting. Oldest: Fire alarm, Warehouse, 1:12." [Open queue] |
| Owner | "Sam has this" or "You have this" |
| Ended but unacknowledged | "Ended 14:05. Still needs acknowledging." |
| Snoozed | "Snoozed until 14:30 by Sam" |
| Back from snooze | "Back from snooze" |
| Escalated | "Escalated ×2: waiting 6 min" |
| Forwarded (toast to recipient) | "Sam forwarded an alarm to you: Door forced, Dock 2." [Open] |
| Take over | "Sam is working on this. Take it over?" [Cancel] [Take it over] |
| Flood banner | "Alarm flood: 46 alarms in the last 10 minutes. Repeats are grouped and only Critical alarms pop up." [Show all] [Why?] |
| Bulk summary | "Acknowledge 12 alarms: 1 Critical, 3 High, 8 Normal." [Acknowledge 12] |
| Resolve dialog | Title "Resolve: Door forced, Dock 2". Label "What was it?". Note "Add a note (optional)". Button "Resolve". |
| After resolving | "Resolved: Genuine. Next: High, Not recording, Car park." [Undo] |
| Screen reader, new Critical alarm | "Critical alarm. Fire alarm, Warehouse, call point 3." |

**Errors.**

| Situation | Text |
|---|---|
| Session ended (HTTP 401) | Banner: "Your session has ended. Sign in again to carry on." [Sign in]. Shown once, not on every tile (core-16). |
| No access (HTTP 403) | "You don't have access to Dock 2. Ask an administrator to add it to your cameras." |
| Server unreachable | "Can't reach the server at 10.0.0.5. Trying again in 5 s." [Try now] |
| One fleet server down | "Site B is unreachable since 14:05. Its 8 cameras are shown as unreachable. Other sites are working." |
| Camera offline | "Dock 3 is offline since 02:10. Check its power and network, or see Health." [Open in Health] |
| No video | "No video from Dock 3. The camera is connected but not sending a picture." [Retry] |
| Save failed | "Couldn't save Alarm handling. Your changes are still here." [Try again] |
| Field validation | "Enter a number from 1 to 480" |
| Export failed | "The export stopped at 62%: the server ran out of space. Free some space or choose a shorter clip." [Try again] |
| Clip check failed | "This file doesn't match its fingerprint. It may have been changed since it was exported on 13 Dec 2026 14:25 GMT." |

**Empty states.**

| Page | Text |
|---|---|
| Alarms, Waiting | "Nothing waiting. New alarms appear here, and High and Critical alarms also make a sound." |
| Incidents, Open | "No open incidents. Start one from an alarm, a clip or a search result, or choose New incident." |
| Search, no results | "Nothing found for 'red car' on all cameras in the last 24 hours." [Search 7 days] [Clear filters] |
| Live, no cameras (operator) | "No cameras yet. Ask an administrator to add cameras." |
| Live, no cameras (admin) | "No cameras yet." [Add cameras] [Find cameras on the network] |
| Health, all fine | "All working. 50 cameras, 4 integrations and the server were checked at 14:05:12." |
| Reports, no alarms | "No alarms in this range." |
| Rules | "No rules yet. Rules do something when an event happens, such as emailing a group when a door is forced." [New rule] |

**Destructive and physical actions.**

| Action | Title | Body | Buttons |
|---|---|---|---|
| Unlock a door | "Unlock Dock 2 east door?" | "The door unlocks for 5 seconds. This is logged against your name." | [Cancel] [Unlock door] |
| Pulse an output | "Sound the siren at Yard?" | "The siren sounds for 30 seconds. This is logged against your name." | [Cancel] [Sound siren] |
| Delete a camera | "Delete camera Dock 3?" | "Its recordings stay until retention removes them, in about 30 days. You can add the camera again later." | [Cancel] [Delete camera] |
| Delete a user | "Delete Alex Smith?" | "Alex can no longer sign in. Their actions stay in the audit log." | [Cancel] [Delete user] |
| Restore a backup | "Restore settings from 12 Dec 2026 03:00?" | "This replaces all settings on this server. Recordings are not affected. Type the server name to confirm." | [Cancel] [Restore settings] |
| Close a view (toast) | | "View Night shift closed." | [Undo] |
| Unsaved changes | "Discard changes to Alarm handling?" | "You changed 3 settings." | [Keep editing] [Discard] |

---

## 10. Gap list

Priorities:

- **P1**: needed for safe control-room use, or a defect that loses the operator's place or attention.
- **P2**: expected by operators of mature VMS and PSIM products.
- **P3**: refinement.

"Addressed in v0.19" means the gap is covered by one of the v0.19.0 feature specs, F1 to F6. "Partly addressed in v0.19" means a spec covers part of it, and the rest is still open.

Evidence uses three kinds of reference:

- audit IDs, such as core-14 and media-18;
- file references in `client/lib`;
- principle numbers, P1 to P29.

### 10.1 P1

| ID | Gap | Evidence | Recommendation | Status |
|---|---|---|---|---|
| G1 | Alarm priority exists only in the client, as a hard-coded map | `api/event_prefs.dart` `eventPriority()` | Server-side priority per kind, plus `PriorityBadge` (5.1) | Addressed in v0.19 (F1) |
| G2 | The alarm lifecycle covers only claim, note and acknowledge | `screens/alarms.dart` | Resolve with outcome, snooze, forward, escalation, bulk acknowledge (5.3) | Addressed in v0.19 (F1) |
| G3 | No way to group evidence about one event | Pages enum has no Incidents | Incidents page, "Add to incident", HTML report (4.4) | Addressed in v0.19 (F2) |
| G4 | Few keyboard shortcuts and no command palette | Only F11 and Esc in `live.dart`, and Enter and Space in `ui/ptz.dart` | Palette, page keys, Live and Alarms keys, shortcut sheet (7.3, 7.4) | Addressed in v0.19 (F5); follow-ups in G40 |
| G5 | No overview of system health | No Health page | Health page and top-bar indicator (4.10) | Addressed in v0.19 (F4) |
| G6 | No alarm KPIs | No Reports page | Reports with KPIs and CSV (4.9) | Addressed in v0.19 (F3) |
| G7 | The audit log is capped at 1000 entries, has no filters and does not record video access | Server core-13, media-7 | Filters, CSV, video-access audit (4.11) | Addressed in v0.19 (F6) |
| G8 | One OS alert sound for everything, throttled to 3 s. No priority sounds, repeats, silence or quiet mode. | `shell.dart` `_onAlert` uses `SystemSound.alert` | Sound policy (5.6) | Open |
| G9 | The alarm pop-up is modal and cannot be dismissed, so it steals focus | `shell.dart` `_onAlarmPopup` with `barrierDismissible: false` | Non-modal alarm pane and Critical strip (5.4); P8 | Open |
| G10 | Acknowledge asks for confirmation | `alarms.dart` `_AckDialog` "Acknowledge this alarm?" | Acknowledge at once, with an inline note (7.8); P19 | Open |
| G11 | Action buttons, outputs and relays fire without confirmation | Audit of `doors.dart` and the action buttons | `PhysicalActionDialog` for every physical action (7.8); P20 | Open |
| G12 | Leaving Live tears down the wall | core-14 | Keep the wall alive in the background, or resume within 1 s (P15) | Open |
| G13 | An expired session shows "Not allowed" on every tile | core-16 | One "Your session has ended" banner with Sign in (9.4); P22 | Open |
| G14 | A fleet server that is down prunes its cameras from views. There is no degraded-fleet banner. | core-1 | Keep its tiles as "Server unreachable", plus a banner (7.7); P15 | Open |
| G15 | Every monitor window plays alarm sounds | Client audit | Only the alarm-monitor window plays sounds (7.6) | Open |
| G16 | Hover-only controls are invisible but focusable, and the buttons are 30 px | core-15, `ui/widgets.dart` `HoverOnly` | Show on focus, selection or touch; `ExcludeFocus` while hidden; 40 px targets (6.10.3) | Partly addressed in v0.19 (F5 adds visible focus rings) |
| G17 | The whole shell rebuilds on every board change | core-3, `ListenableBuilder(board)` in `shell.dart` | Scoped listeners per region; meet the P25 frame budget | Open |
| G18 | Silent alarm panels and integrations are not supervised | psim-19 | "Silent" state and warning in Health (4.10) | Addressed in v0.19 (F4) |
| G19 | Media status freezes when MediaMTX is down | media-5 | `media_server.running` in Health; tiles say "Server video service stopped" | Partly addressed in v0.19 (F4 reports it; tile wording is open) |

### 10.2 P2

| ID | Gap | Evidence | Recommendation | Status |
|---|---|---|---|---|
| G20 | Colour semantics break P1: green for online, alarm red for recording, navy for Normal | `ui/theme.dart` `StateColors`, `priorityColor` | Status tokens (6.1, 6.3) | Open |
| G21 | No Control room theme | `ThemeChoice` offers only System, Light and Dark | Control room theme (6.2) | Open |
| G22 | No density modes; `fontSizeFactor` is 0.96 | `ui/theme.dart` | Touch, Standard and Compact (6.11) | Open |
| G23 | Breakpoints are 600 and 900 px; no three-pane Alarms | `shell.dart` | Material 3 classes (3.3); three-pane Alarms (4.3) | Open |
| G24 | The Focus hover preview opens with no dwell | core-17 | 500 ms dwell, or Space (4.2) | Open |
| G25 | No flood mode, no grouping of repeats, and no supervisor notice | Not in F1 | Flood handling (5.5), with an `alarm.flood_started` event | Open |
| G26 | The account menu mixes personal and system items | `shell.dart` account `PopupMenu` | Split into Settings (gear) and Account menus (3.1) | Partly addressed in v0.19 (F3, F4 and F6 add their menu entries) |
| G27 | Close view deletes the view with no undo | core-13 (client) | Undo for 10 s (7.8) | Open |
| G28 | The F11 wall freezes, maps are missing in full screen, and RangeError | core-4, core-5, core-12 | Fix the defects; keep the strip and pill in full screen (7.6) | Open |
| G29 | Incoming alerts use a 10 s `SnackBar` | `shell.dart` `_onAlert` | Toasts are for own actions only (7.7) | Open |
| G30 | Event dock priority is shown by stripe colour only, with navy for Normal | `screens/event_prefs.dart` `priorityColor` | Use `PriorityBadge` and the event row (6.10.5) | Partly addressed in v0.19 (F1 `PriorityBadge`) |
| G31 | The timeline has no legend, "recorded" is coloured, and times have no zone | `screens/playback.dart` | Timeline rules (4.6, 6.10.4); P26 | Open |
| G32 | Dragging blocks touch scrolling | core-18 | Long-press drag on touch (7.1) | Open |
| G33 | "Sign in", "Log in" and "Log out" are used inconsistently | `connect.dart`, `main.dart` | "Sign in" and "Sign out" (9.2) | Open |
| G34 | The phone has no route to Incidents and other pages | `shell.dart` `NavigationBar` | Five slots with More (4.13) | Addressed in v0.19 (F2) |
| G35 | Search results cannot be gathered as evidence | `screens/search.dart` | "Add to incident" from results (4.5) | Partly addressed in v0.19 (F2); partial-results messages still open |
| G36 | No server undo for acknowledge or resolve | F1 has no unacknowledge or reopen endpoint | "Unacknowledge" and "Reopen" within 60 s, audited (7.8) | Open |
| G37 | Exports cannot be cancelled | media-18 | Cancel with progress (4.6) | Open |
| G38 | No supervisor role | Roles are viewer, operator and admin | A supervisor role: see and reassign every operator's alarms, Reports, escalation view (2.3) | Open |
| G39 | Preferences race between windows | core-2 | One shared store with change notifications (7.6) | Open |
| G40 | F5 follow-ups: slots shift when a page is hidden; Ctrl+digit clashes with layouts on macOS; no switch for single-key shortcuts | F5 spec | Stable slots, Alt on every platform, the Account > Keyboard switch (3.1, 7.4) | Open |
| G41 | Secondary windows have no Critical strip or alarm pill | `windows/` | Slim header with role, pill and strip (3.3, 7.6) | Open |
| G42 | No shift handover summary | Not present | Handover view: open alarms, snoozed alarms, open incidents and notes since the last sign-in | Open |
| G43 | No procedure text ("What to do") per alarm kind | Not present | Procedure text per kind or rule, shown in the alarm detail (4.3) | Open |
| G44 | No auto-filling Event tile on Live | Not present | Event tile, after the Axis dynamic hotspot (4.1) | Open |
| G45 | Nuisance alarm sources are not surfaced | F3 provides the data | An "Often a false alarm" list with Tune actions (4.9); P5 | Open |

### 10.3 P3

| ID | Gap | Evidence | Recommendation | Status |
|---|---|---|---|---|
| G46 | Settings cannot be searched | `screens/settings.dart`, 12 tabs | Search with deep links, plus task groups (3.1, 4.11) | Open |
| G47 | No logical camera numbers for keyboard call-up | Not present | An optional number per camera, shown with its name (4.1) | Open |
| G48 | PTZ has no keyboard map, no joystick support and no control lock | `ui/ptz.dart` | Keys and joystick (7.5); "Sam is controlling this camera" | Open |
| G49 | No accessibility guideline tests in CI | `client/test` | The section 8 automated checks | Open |
| G50 | Reduced motion is honoured only in Maps | `maps.dart:1392` | A `motionOf(context)` helper everywhere (A16) | Open |
| G51 | Maps have no roll-up of child states and no clustering | `screens/maps.dart` | Roll-up and clusters (4.8) | Open |
| G52 | The client README calls Focus a "honeycomb", but it is a grid | `client/README.md`, `screens/focus.dart` | Keep the grid and correct the wording (4.2) | Open |
| G53 | No two-person rule for chosen outputs | Not present | An optional second approval (7.8) | Open |
| G54 | Linux desktop screen-reader support is not verified | Flutter's Linux support is limited | Test with Orca and document the result (A27) | Open |

**Count.** There are 54 gaps: 19 at P1, 26 at P2 and 9 at P3.

- 9 are addressed in v0.19: G1 to G7, G18 and G34.
- 5 are partly addressed in v0.19: G16, G19, G26, G30 and G35.
- 40 are open.

---

## 11. Sources

Standards and guidance. Where marked "secondary", the figures were taken from summaries, not from the paywalled text.

- EEMUA 191, *Alarm systems: a guide to design, management and procurement* (3rd edition, 2013). Secondary source: HSE, *Better alarm handling*, Chemicals Sheet No 6 (CHIS6), which quotes its priority split and rate targets. https://www.hse.gov.uk/pubns/chis6.pdf
- ANSI/ISA-18.2-2016, *Management of Alarm Systems for the Process Industries*. Secondary sources:
  - the PAS white paper "Understanding ISA-18.2";
  - exida alarm-management resources, https://www.exida.com/Alarm-Management/Resources ;
  - ISA InTech, "From alarm floods to highly protected status" (2021), https://www.isa.org/intech-home/2021/august-2021/features/from-alarm-floods-to-highly-protected-status ;
  - Emerson, "Alarm management by numbers", https://d1-live.emerson.com/documents/automation/article-alarm-management-by-numbers-deltav-en-38292.pdf ;
  - Chemical Engineering, "Alarm management by the numbers", https://www.chemengonline.com/alarm-management-numbers/
- ANSI/ISA-101.01-2015, *Human Machine Interfaces for Process Automation Systems*. Secondary sources:
  - ISA blog, "The high-performance HMI", https://blog.isa.org/the-high-performance-hmi ;
  - ISA blog, "Modern DCS graphics: level 1 overview displays", https://blog.isa.org/modern-dcs-graphics-level-1-overview-displays
- ASM Consortium:
  - "Why gray backgrounds for DCS operating displays? The human factors rationale";
  - Reising and Bullemer, "Effective operator display design" (ASM webinar, 2009), the source of guidelines 5.1 to 5.6;
  - "Achieving effective alarm system performance: benchmarking" (2005), https://process.honeywell.com/content/dam/process/en/documents/document-lists/doc_asm-consortium/white-papers/February%2028%202005%20-%20Acheiving%20Effective%20Alarm%20System%20Performance%20Benchmarking.pdf
- US NRC, NUREG-0700 Rev. 3, *Human-System Interface Design Review Guidelines* (2020): sections 1.3.10 (flash coding), 1.3.11 (auditory signals) and 4.3.2 (silence functions). https://www.nrc.gov/reading-rm/doc-collections/nuregs/staff/sr0700/
- ISO 11064-6:2005, *Ergonomic design of control centres, Part 6: Environmental requirements*. Preview: https://standards.iteh.ai/catalog/standards/iso/f4fc3656-e848-41f4-9f18-d2655ace665d/iso-11064-6-2005 . BSI listing: https://knowledge.bsigroup.com/products/ergonomic-design-of-control-centres-environmental-requirements-for-control-centres
- EN 12464-1, lighting of indoor workplaces. Secondary source: the Glamox control room application guide, https://glamox.com/en/pbs/application-guide/industry/control-rooms
- BS EN 50518, *Monitoring and alarm receiving centre*. https://knowledge.bsigroup.com/products/monitoring-and-alarm-receiving-centre-1/standard . Response-time figures are from NSI guidance (secondary source), https://members.nsi.org.uk/?p=33816
- BS 8418, *Installation and remote monitoring of detector-activated CCTV systems: code of practice*. https://knowledge.bsigroup.com/products/installation-and-remote-monitoring-of-detector-activated-cctv-systems-code-of-practice
- IEC 62676-4:2014, video surveillance application guidelines (DORI). Via the Axis white paper "Pixel density based on IEC 62676-4", https://whitepapers.axis.com/en-us/pixel-density-based-on-iec-62676-4-2014
- IEC 60601-1-8, alarm systems in medical electrical equipment: priority-coded alarm sounds, cited as a precedent.
- W3C, *Web Content Accessibility Guidelines (WCAG) 2.2*, https://www.w3.org/TR/WCAG22/ . Understanding documents for target size, three flashes, and pause, stop, hide: https://www.w3.org/WAI/WCAG22/Understanding/target-size-minimum , https://www.w3.org/WAI/WCAG22/Understanding/three-flashes-or-below-threshold.html , https://www.w3.org/WAI/WCAG22/Understanding/pause-stop-hide
- GOV.UK Design System, error message and error summary patterns. https://design-system.service.gov.uk/components/error-message/
- Home Office, *CCTV Operational Requirements Manual*. NPSA and ProtectUK CCTV guidance (2023).

Research:

- Endsley, M. R. (1995). Toward a theory of situation awareness in dynamic systems. *Human Factors*, 37(1).
- Howard, C. J., Troscianko, T., Gilchrist, I. D., Behera, A. and Hogg, D. C. (2011). Searching for threat: factors determining performance during CCTV monitoring. Secondary source: the SINTEF literature survey below.
- Wallace, E., Diffley, C., Baines, E. and Aldridge, J. (1997). Ergonomic design considerations for public area CCTV safety and security applications. Police Scientific Development Branch.
- Donald, F. M., Donald, C. and Thatcher, A. (2015). Work exposure and vigilance decrements in closed circuit television surveillance. *Applied Ergonomics*, 47.
- Sawin, D. A. and Scerbo, M. W. (1995). Effects of instruction type and boredom proneness in vigilance. *Human Factors*, 37(4).
- Keval, H. and Sasse, M. A. (2010). "Not the usual suspects": a study of factors reducing the effectiveness of CCTV. *Security Journal*, 23.
- SINTEF (2015), *CCTV literature survey*, https://www.sintef.no/globalassets/project/hfc/documents/spl386-r-cctv-literature-survey-finalversion.pdf
- IPVM discussion on operator viewing effectiveness, which notes the "attention halves every 20 minutes" claim is folklore. https://ipvm.com/forums/video-surveillance/topics/video-operator-viewing-effectiveness
- Nielsen, J. (1993). *Usability Engineering* (response-time limits). Nielsen, J. (1994). Ten usability heuristics, Nielsen Norman Group.
- Shneiderman, B. *Designing the User Interface*: the eight golden rules.
- Fitts, P. M. (1954). The information capacity of the human motor system. Hick, W. E. (1952) and Hyman, R. (1953), choice reaction time.

Vendor documentation, for the borrowed patterns:

- Milestone XProtect Smart Client user manual (2025 R2): timeline, views, alarms, search, exports. https://doc.milestonesys.com/sc/pdf/2025r2/en-US/MilestoneXProtectSmartClient_UserManual_en-US.pdf . Working with alarms: https://doc.milestonesys.com/latest/en-US/feature_flags/ff_managealarms/sc_workingwithalarms.htm . XProtect Incident Manager: https://doc.milestonesys.com/2025R1/en-US/feature_flags/ff_incman/incman_sc_usage.htm
- Avigilon (Motorola Solutions), Focus of Attention. https://www.avigilon.com/products/ai-video-analytics/focus-of-attention and https://www.motorolasolutions.com/content/dam/msi/docs/Focus_Of_Attention_ENG.pdf
- Bosch BVMS operation manual: alarm list, accept and clear, Alarm Image window, display priority. https://manualmachine.com/bosch/bvms/17904785-operation-manual . BVMS 12.3 data sheet: https://cdn.commerce.boschsecurity.com/public/documents/BVMS_12.3_Data_sheet_enUS_128328067339.pdf
- Hikvision, HikCentral Professional V3.1.0 Control Client user manual: Alarm Center, Health Overview. https://enpinfo.hikvision.com/hkwsen/unzip/20260202182557_39965_doc/HikCentral%20Professional%20V3.1.0%20Control%20Client_User%20Manual_V3.1.0_20260202.pdf
- Genetec Mission Control user guide 3.3.3: incident monitoring and ownership. https://techdocs.genetec.com/r/en-US/Genetec-Mission-ControlTM-User-Guide-3.3.3.0 and https://techdocs.genetec.com/r/en-US/Genetec-Mission-ControlTM-User-Guide-3.3.3.0/About-incident-ownership . Collaborative incidents: https://techdocs.genetec.com/r/en-US/Genetec-Mission-ControlTM-Administrator-Guide-3.2.0.0/How-do-collaborative-incidents-work-in-Mission-Control
- Network Optix Nx Witness: pan-temporal timeline and notifications panel. https://resources.vmsproxy.com/nx_vms_help/pan-temporal_timeline.html and https://resources.vmsproxy.com/nx_vms_help/notifications_panel.html
- Axis Camera Station Pro: dynamic hotspots, What's new. https://help.axis.com/en-us/axis-camera-station-pro and https://help.axis.com/what-is-new-in-axis-camera-station-pro
- Manitou alarm handling training guide. https://manitou-knowledge-base.knowledgeowl.com/help/alarm-handling-training-guide

Platform:

- Material Design 3, window size classes. Android developer documentation: https://developer.android.com/develop/adaptive-apps/guides/use-window-size-classes
- Flutter, accessibility: https://docs.flutter.dev/ui/accessibility-and-internationalization/accessibility

Amax repository, read at v0.18.4 (commit `0506d2a`):

- Client:
  - `client/README.md`
  - `client/lib/screens/shell.dart`
  - `client/lib/ui/theme.dart`
  - `client/lib/ui/widgets.dart`
  - `client/lib/api/event_prefs.dart`
  - `client/lib/screens/event_prefs.dart`
  - `client/lib/screens/alarms.dart`
  - `client/lib/screens/doors.dart`
  - `client/lib/screens/focus.dart`
  - `client/lib/screens/search.dart`
  - `client/lib/screens/playback.dart`
  - `client/lib/screens/first_run.dart`
  - `client/lib/screens/settings.dart`
  - `client/lib/screens/maps.dart`
  - `client/lib/screens/connect.dart`
- Internal v0.19.0 planning:
  - the client and server audit findings, cited by audit ID;
  - the feature specs F1 to F6.

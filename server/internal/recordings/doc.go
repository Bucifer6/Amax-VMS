// Package recordings serves recorded video from one or more recording
// folders. It answers the same /list and /get requests as MediaMTX's
// playback server, with the same JSON, bodies, status codes and headers
// for one folder, and reads a list of folders for each stream path.
//
// # Notice
//
// Most of this package is adapted from MediaMTX v1.22.1
// (github.com/bluenviron/mediamtx), MIT licence, Copyright (c) 2019 aler9.
// The full licence is in LICENSE.mediamtx. Each adapted file names the
// MediaMTX files it comes from in its first lines:
//
//   - internal/playback: server.go, on_list.go, on_get.go,
//     segment_fmp4.go, muxer.go, muxer_fmp4.go, muxer_mp4.go
//   - internal/recordstore: path.go, segment.go, segment_fmp4.go,
//     mp4_boxes.go
//   - internal/auth: credentials.go, log_and_delay_error.go
//   - internal/protocols/httpp: the handler chain of server.go,
//     handler_origin.go, handler_server_header.go,
//     handler_filter_requests.go, handler_write_timeout.go
//   - internal/conf: IsValidPathName from path.go
//
// MediaMTXVersion names the release. Upgrading MediaMTX means checking this
// package against the new release in the same change.
//
// # Deliberate differences from MediaMTX
//
//  1. Several root folders per path, from Folders.
//  2. A missing path folder means "no segments" (404). MediaMTX answers
//     400, because its folder walk fails.
//  3. A segment that cannot be opened or parsed is skipped, not answered
//     with 500. The count is in Amax-Skipped. If every segment is skipped,
//     the answer is 404.
//  4. A segment whose mtxi box has a version other than 0 is skipped in the
//     same way (reason "version").
//  5. Old names with no zone are listed, as local time. MediaMTX, with
//     Amax's recordPath, does not list them.
//  6. /list and /get add Amax-Unavailable when part of the range may be on
//     a disk that cannot be read, and Amax-Skipped when segments were
//     skipped. Access-Control-Expose-Headers lists both when the origin is
//     allowed. Amax-Unavailable is a comma-separated list of "<disk id>" or
//     "<disk id>;from=<RFC 3339>;to=<RFC 3339>".
//  7. /get: unreadable segments at the start are skipped. A segment that
//     fails part way ends the clip cleanly (the muxer flushes) instead of
//     an abrupt end. With format=mp4 the samples are read only after the
//     file's header is sent. A sample past the end of the file is found
//     before that, so it ends the clip cleanly too. A read error while the
//     samples are sent still cuts the file short, as in MediaMTX; the
//     segment is still reported.
//  8. A folder that makes no progress for RootStall (5 seconds) is given up
//     for that request and reported in Amax-Unavailable: one operation
//     takes longer than that, or the request waits for a free slot while
//     no operation on the folder finishes. A busy folder that answers is
//     not given up. A root folder that is missing or refuses to be read is
//     reported the same way.
//  9. "Server: amaxvms" instead of "Server: mediamtx".
//  10. No trailing-slash redirect: /list/ is 404.
//
// Smaller ones, which do not change any answer for a folder MediaMTX
// recorded with Amax's recordPath:
//
//   - Only <root>/<path> itself is read, not its subfolders, and only
//     regular files whose whole name is a segment name. MediaMTX walks
//     subfolders and accepts names with text after ".mp4".
//   - The same file name in two roots counts once (the larger file is
//     kept). Two segments with the same exact start and identical tracks
//     count once. Starts are never rounded.
//   - A damaged box size, a sample past the end of the file, a time scale
//     of 0 or a huge sample gives an error for that segment instead of a
//     panic, a huge allocation or a long parse. So does a trun sample count
//     that does not fit its box or is above 19,200 (mediacommon's own
//     limit; a part of Amax's recordings lasts 1 second).
//   - When a read-ahead block fails with a disk error, the bytes asked for
//     are read alone, so a bad sector next to them does not lose them.
//   - A panic in a handler is left to net/http instead of ending the
//     process.
//
// MediaMTX behaviour kept on purpose: with format=mp4, /get answers 404
// when the last track it read has no sample inside the range, even if
// other tracks have some. The app and export use fmp4.
//
// # Hung disks
//
// Every file-system call runs through call, with a per-folder limit of
// ReadsPerRoot calls at once (shared by all requests). A call that waits
// for a slot gives up when no call on the folder has finished for
// RootStall. A call that has a slot gives up after RootStall. A call that
// runs out of time is left running in the background and keeps its slot.
// Files are closed in the background with a slot too; when none is free,
// they wait for one closer goroutine per folder. So at most ReadsPerRoot
// goroutines can be stuck in file calls on one folder, plus that closer,
// which waits for a slot.
//
// # Tests
//
// testdata/mediamtx_golden.json holds MediaMTX v1.22.1's own answers to
// the requests in it, for the segments in it. The cases were run against
// MediaMTX's internal/playback and internal/recordstore code by
// testdata/mtxgolden/make-golden.sh. TestMediaMTXGolden checks that this
// package gives the same answers.
package recordings

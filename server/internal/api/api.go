// Package api serves the server's HTTPS REST API.
package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/analytics"
	"github.com/Bucifer6/amax-vms/server/internal/events"
	"github.com/Bucifer6/amax-vms/server/internal/media"
	"github.com/Bucifer6/amax-vms/server/internal/onvif"
	"github.com/Bucifer6/amax-vms/server/internal/recordings"
	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// AIStatus says what runs the server's AI models.
type AIStatus struct {
	// Runtime is "onnxruntime 1.23.2", or empty for the built-in engine.
	Runtime string `json:"runtime,omitempty"`
	// Device is cpu, cuda, openvino or coreml.
	Device string `json:"device"`
	// Accelerated is true when a graphics card or NPU does the work.
	Accelerated bool `json:"accelerated"`
	// Engine is what runs the person and vehicle detector.
	Engine string `json:"engine,omitempty"`
	// Note explains a slower setup, for the system page.
	Note string `json:"note,omitempty"`
}

// Version is the server version reported by the health endpoint.
var Version = "dev"

// DiscoverFunc finds ONVIF devices; it is onvif.Discover in production.
type DiscoverFunc func(ctx context.Context, timeout time.Duration) ([]onvif.Device, error)

// ProbeFunc connects to a camera and reads its details and video profiles.
type ProbeFunc func(ctx context.Context, deviceURL, username, password string) (onvif.DeviceInfo, []onvif.Profile, error)

// Server holds the API's dependencies.
type Server struct {
	// testToken signs in as an admin; only tests set it.
	testToken string
	Discover  DiscoverFunc
	// Scan looks for cameras at given addresses; nil uses onvif.Scan.
	Scan func(ctx context.Context, hosts []string, timeout time.Duration) ([]onvif.Device, error)
	// SetupCode lets an app on another computer run the first-run setup;
	// an app on the server computer needs none. Empty: only from there.
	SetupCode string
	// Volumes lists the disks recordings can go on, for first-run setup.
	Volumes func() []media.Volume
	// RecordingsDir is the recordings folder in use; empty means the data
	// directory. RecordingsFixed is true when the service's arguments set
	// it, so setup can't change it.
	RecordingsDir   string
	RecordingsFixed bool
	// RecordingsDisk is the recording disk (store.RecordingDisk.ID) that
	// RecordingsDir is, which keys its health problems; 0 when it is not
	// one. Health uses it only while Disks is nil.
	RecordingsDisk int64
	// Disks is the recording disks and their probes; health raises each
	// disk's problems from it. Nil in tests that leave it out, which
	// check the recordings folder as before recording disks.
	Disks DiskControl
	// ChooseRecordings saves the recordings folder picked at setup; the
	// server restarts to use it. Nil means it can't be picked.
	ChooseRecordings func(dir string) error
	// SetupDone is called once the first account exists.
	SetupDone func()
	Probe     ProbeFunc
	Store     *store.Store
	// Media is nil when MediaMTX is not installed; cameras can still be added.
	Media *media.Manager
	// Recordings serves recorded video on the playback port, and export
	// reads recordings through it. From build step 3c of
	// docs/product/recording-disks-design.md the server builds it
	// whether or not MediaMTX is installed; nil only in tests. Health
	// reads whether it listens, and GET /api/v1/media says so.
	Recordings *recordings.Server
	// PlaybackPort is the port Recordings serves on, for GET
	// /api/v1/media when MediaMTX is not installed; with it, Media's
	// settings say. 0: the default, 9996.
	PlaybackPort int
	// CamerasChanged is told the camera list whenever the API changes it,
	// with or without MediaMTX, so recorded video knows which cameras
	// there are (media.RecordingsFolder.SetCameras); nil: nobody is told.
	CamerasChanged func([]store.Camera)
	// Bus carries events to live clients and webhooks; Webhooks delivers them.
	Bus      *events.Bus
	Webhooks *events.Dispatcher
	// Monitor reports stream state; nil without MediaMTX.
	Monitor *media.Monitor
	Log     *slog.Logger
	// RecentLog returns the newest n lines of the server's log, oldest
	// first; nil when the log is not kept.
	RecentLog func(n int) []string
	// PTZ moves cameras; nil means no camera can move.
	PTZ PTZController
	// Mail sends email for the test button; nil means email is off.
	Mail Mailer
	// Remote links the server to a relay for access from outside the
	// site; nil means remote access is off.
	Remote RemoteAccess
	// Settings reads and changes cameras' picture and stream settings;
	// nil means they can't be.
	Settings CameraSettings
	// Recorder records cameras on demand; nil uses Media.
	Recorder ManualRecorder
	// Relays switches camera outputs; nil means none can be.
	Relays RelayController
	// Talk sends operators' voices to camera speakers; nil means none can.
	Talk Talker
	// Devices restarts cameras and changes their passwords; nil uses ONVIF.
	Devices DeviceAdmin
	// Clocks keeps cameras' clocks on the server's time; nil turns the
	// camera clocks page off.
	Clocks ClockKeeper
	// Integrations runs panel, MQTT and other links; nil runs none.
	Integrations IntegrationRunner
	// ObjectDetection tells clients the server can find people and vehicles.
	ObjectDetection bool
	// AnalyticsInterval is the time between the pictures the server's
	// analytics look at (-analytics-interval); 0 means the default, 1 s.
	AnalyticsInterval time.Duration
	// Live keeps the analytics' latest outlines for drawing over live
	// video; nil draws none.
	Live *analytics.Live
	// AI says what runs the AI models, for the system page.
	AI AIStatus
	// SearchModel is the free-text footage search model; nil turns
	// free-text search off.
	SearchModel SearchModel
	// Site is the detector trained on the site's own pictures; nil when
	// object detection is off.
	Site SiteModel
	// Snapshot takes a still picture from a camera; nil uses ONVIF.
	Snapshot func(ctx context.Context, cam store.Camera) ([]byte, error)
	// Access connects to access systems with an integration user; nil
	// connects to none.
	Access AccessRunner
	// DoorClient calls door unlock addresses; nil uses an outbound client,
	// which won't call the server's own addresses or cloud metadata services.
	DoorClient *http.Client
	// DataDir is the server's data directory, where a restored backup
	// waits for a restart; empty turns restoring off.
	DataDir string
	// Restart stops the server so its service manager starts it again,
	// to finish a restore; nil means it can't.
	Restart func()
	// Started is when the server started, for the system page.
	Started time.Time
	// MinFree is the free disk space the storage guard keeps; 0 picks it
	// from the disk size.
	MinFree uint64
	// RetentionDays is the server's -retention-days, for the system and
	// media pages while MediaMTX isn't running: the disks keep to it
	// either way (build step 5). 0 leaves it out.
	RetentionDays int
	// CertExpires is when the server's TLS certificate expires, for the
	// health page; zero when not known.
	CertExpires time.Time
	// ClockSynced says whether a time service keeps the server's own
	// clock in step (known false when it can't be told); nil doesn't
	// check.
	ClockSynced func() (synced, known bool)

	// MediaAPIUser and MediaAPIPass are the only credentials media-auth
	// accepts for MediaMTX's local API.
	MediaAPIUser, MediaAPIPass string

	usage usageCache
	admit admission
	watch healthMonitor
	// focus stops focus moves the app didn't stop.
	focus focusStops
	// turnReads read a camera's stream sizes again once it is back from
	// restarting to turn its picture (see rereadAfterTurn).
	turnReads focusStops

	setupMu sync.Mutex
	// pointsMu makes each point change, with the alarms it starts and
	// ends, happen as one: two changes to a point at once could otherwise
	// leave an alarm open on a point back to normal.
	pointsMu sync.Mutex
	limiter  loginLimiter
	// prefixes limits failed sign-ins per IPv6 /64, accounts per
	// username, and sessionChecks a signed-in user's own checks per
	// session (see beginCheck).
	prefixes      loginLimiter
	accounts      accountGuard
	sessionChecks accountGuard
	// intake counts bad tokens sent to the endpoints other systems send
	// to, apart from sign-ins (see badIntakeToken).
	intake loginLimiter
	// video notes the open streams, to close those whose viewer may no
	// longer watch them (see CloseRevokedVideo).
	video      videoStreams
	ptzAudited sync.Map // "user/camera" -> time of last ptz.move audit
	// previews runs motion previews with draft settings.
	previews analytics.Previews
	// videoAudited is when each user's live and recorded video was last
	// audited, by camera.
	videoAudited videoAudit
	// pictureAudits limits how many saved pictures each user notes.
	pictureAudits pictureLimit
	moves         sync.Map // camera id -> networkMove after a network change
	// checks reads cameras' MAC addresses and ports for the devices
	// table, once StartDeviceChecks runs.
	checks deviceCheckRef
}

// Handler returns the API's HTTP handler.
func (s *Server) Handler() http.Handler {
	viewer, operator, admin := store.RoleViewer, store.RoleOperator, store.RoleAdmin
	s.prefixes.max, s.intake.max = prefixMaxFails, intakeMaxFails
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", s.health)
	mux.HandleFunc("POST /api/v1/auth/login", s.login)
	mux.HandleFunc("GET /api/v1/setup", s.setupInfo)
	mux.HandleFunc("POST /api/v1/setup", s.runSetup)
	mux.Handle("POST /api/v1/auth/logout", s.require(viewer, s.logout))
	mux.Handle("GET /api/v1/me", s.require(viewer, s.me))
	mux.Handle("POST /api/v1/me/password", s.require(viewer, s.changePassword))
	mux.Handle("DELETE /api/v1/me/sessions", s.require(viewer, s.endMySessions))
	mux.Handle("POST /api/v1/me/two-factor/setup", s.require(viewer, s.setupTwoFactor))
	mux.Handle("POST /api/v1/me/two-factor/enable", s.require(viewer, s.enableTwoFactor))
	mux.Handle("POST /api/v1/me/two-factor/disable", s.require(viewer, s.disableTwoFactor))
	mux.Handle("GET /api/v1/me/event-prefs", s.require(viewer, s.myEventPrefs))
	mux.Handle("PUT /api/v1/me/event-prefs", s.require(viewer, s.setMyEventPrefs))
	mux.Handle("DELETE /api/v1/me/event-prefs", s.require(viewer, s.clearMyEventPrefs))
	mux.Handle("GET /api/v1/event-prefs/defaults", s.require(admin, s.eventDefaults))
	mux.Handle("PUT /api/v1/event-prefs/defaults", s.require(admin, s.setEventDefaults))

	mux.Handle("GET /api/v1/cameras", s.require(viewer, s.listCameras))
	mux.Handle("GET /api/v1/cameras/{id}", s.require(viewer, s.getCamera))
	mux.Handle("POST /api/v1/cameras/discover", s.require(admin, s.discover))
	mux.Handle("POST /api/v1/cameras/scan", s.require(admin, s.scan))
	mux.Handle("GET /api/v1/devices", s.require(admin, s.listDevices))
	mux.Handle("POST /api/v1/devices/initialise", s.require(admin, s.initialiseDevice))
	mux.Handle("POST /api/v1/cameras", s.require(admin, s.addCamera))
	mux.Handle("PATCH /api/v1/cameras/{id}", s.require(admin, s.updateCamera))
	mux.Handle("POST /api/v1/cameras/recording-defaults", s.require(admin, s.applyRecordingDefaults))
	mux.Handle("DELETE /api/v1/cameras/{id}", s.require(admin, s.deleteCamera))
	mux.Handle("GET /api/v1/media", s.require(viewer, s.mediaInfo))
	mux.Handle("GET /api/v1/cameras/{id}/export", s.require(operator, s.exportClip))
	mux.Handle("GET /api/v1/exports/verify", s.require(operator, s.verifyExport))
	mux.Handle("GET /api/v1/cameras/{id}/snapshot", s.require(viewer, s.snapshot))
	mux.Handle("POST /api/v1/cameras/{id}/pictures", s.require(viewer, s.notePicture))
	mux.Handle("GET /api/v1/cameras/{id}/activity", s.require(viewer, s.cameraActivity))
	mux.Handle("POST /api/v1/cameras/{id}/motion/preview", s.require(admin, s.startMotionPreview))
	mux.Handle("GET /api/v1/cameras/{id}/motion/preview", s.require(admin, s.motionPreview))
	mux.Handle("DELETE /api/v1/cameras/{id}/motion/preview", s.require(admin, s.stopMotionPreview))
	mux.Handle("GET /api/v1/cameras/{id}/settings", s.require(admin, s.getCameraSettings))
	mux.Handle("PUT /api/v1/cameras/{id}/settings/picture", s.require(admin, s.setCameraPicture))
	mux.Handle("PUT /api/v1/cameras/{id}/settings/streams/{token}", s.require(admin, s.setCameraStream))
	mux.Handle("POST /api/v1/cameras/{id}/settings/focus", s.require(admin, s.cameraFocus))
	mux.Handle("PUT /api/v1/cameras/{id}/settings/orientation", s.require(admin, s.setCameraOrientation))
	mux.Handle("PUT /api/v1/cameras/{id}/turn", s.require(admin, s.putCameraTurn))
	mux.Handle("PUT /api/v1/cameras/{id}/settings/ir-lamp", s.require(admin, s.setCameraIRLamp))
	mux.Handle("GET /api/v1/cameras/{id}/device", s.require(admin, s.getDevice))
	mux.Handle("POST /api/v1/cameras/{id}/reboot", s.require(admin, s.rebootDevice))
	mux.Handle("GET /api/v1/cameras/{id}/network", s.require(admin, s.getCameraNetwork))
	mux.Handle("PUT /api/v1/cameras/{id}/network", s.require(admin, s.putCameraNetwork))
	mux.Handle("PUT /api/v1/cameras/{id}/privacy", s.require(admin, s.putPrivacy))
	mux.Handle("POST /api/v1/cameras/{id}/password", s.require(admin, s.setDevicePassword))
	mux.Handle("POST /api/v1/cameras/{id}/replace", s.require(admin, s.replaceDevice))
	mux.Handle("POST /api/v1/cameras/{id}/encryption", s.require(admin, s.setCameraEncryption))
	mux.Handle("GET /api/v1/cameras/{id}/relays", s.require(operator, s.listRelays))
	mux.Handle("POST /api/v1/cameras/{id}/relays/{token}", s.require(operator, s.setRelay))
	mux.Handle("POST /api/v1/cameras/{id}/record", s.require(operator, s.recordNow))
	mux.Handle("POST /api/v1/cameras/{id}/alarm", s.require(operator, s.raiseAlarm))
	mux.Handle("GET /api/v1/recording/manual", s.require(viewer, s.manualRecordings))
	mux.Handle("GET /api/v1/cameras/{id}/ptz", s.require(operator, s.ptzInfo))
	mux.Handle("POST /api/v1/cameras/{id}/ptz/move", s.require(operator, s.ptzMove))
	mux.Handle("POST /api/v1/cameras/{id}/ptz/stop", s.require(operator, s.ptzStop))
	mux.Handle("POST /api/v1/cameras/{id}/ptz/point", s.require(operator, s.ptzPoint))
	mux.Handle("GET /api/v1/cameras/{id}/talk", s.require(operator, s.talkInfo))
	mux.Handle("GET /api/v1/cameras/{id}/talk/live", s.require(operator, s.talkLive))
	mux.Handle("POST /api/v1/cameras/{id}/ptz/preset", s.require(operator, s.ptzPreset))
	mux.Handle("GET /api/v1/status", s.require(viewer, s.status))
	mux.Handle("GET /api/v1/health/overview", s.require(operator, s.healthOverview))
	mux.Handle("GET /api/v1/analytics/live", s.require(viewer, s.liveBoxes))
	mux.Handle("GET /api/v1/events", s.require(viewer, s.eventStream))
	mux.Handle("GET /api/v1/alarms", s.require(viewer, s.listAlarms))
	mux.Handle("GET /api/v1/alarms/names", s.require(viewer, s.listAlarmNames))

	mux.Handle("GET /api/v1/maps", s.require(viewer, s.listMaps))
	mux.Handle("POST /api/v1/maps", s.require(admin, s.createMap))
	mux.Handle("GET /api/v1/maps/{id}", s.require(viewer, s.getMap))
	mux.Handle("PUT /api/v1/maps/{id}", s.require(admin, s.updateMap))
	mux.Handle("DELETE /api/v1/maps/{id}", s.require(admin, s.deleteMap))
	mux.Handle("GET /api/v1/maps/{id}/image", s.require(viewer, s.getMapImage))
	mux.Handle("PUT /api/v1/maps/{id}/image", s.require(admin, s.putMapImage))
	mux.Handle("POST /api/v1/alarms/ack", s.require(operator, s.ackAlarms))
	mux.Handle("POST /api/v1/alarms/{id}/ack", s.require(operator, s.ackAlarm))
	mux.Handle("GET /api/v1/alarms/{id}", s.require(viewer, s.getAlarm))
	mux.Handle("GET /api/v1/alarms/{id}/picture", s.require(viewer, s.alarmPicture))
	mux.Handle("POST /api/v1/alarms/{id}/claim", s.require(operator, s.claimAlarm))
	mux.Handle("POST /api/v1/alarms/{id}/notes", s.require(operator, s.addAlarmNote))
	mux.Handle("POST /api/v1/alarms/{id}/resolve", s.require(operator, s.resolveAlarm))
	mux.Handle("POST /api/v1/alarms/{id}/snooze", s.require(operator, s.snoozeAlarm))
	mux.Handle("GET /api/v1/alarms/{id}/forward", s.require(operator, s.forwardTargets))
	mux.Handle("POST /api/v1/alarms/{id}/forward", s.require(operator, s.forwardAlarm))
	mux.Handle("GET /api/v1/alarm-settings", s.require(viewer, s.getAlarmSettings))
	mux.Handle("PUT /api/v1/alarm-settings", s.require(admin, s.putAlarmSettings))
	mux.Handle("GET /api/v1/objects", s.require(viewer, s.listObjects))
	mux.Handle("GET /api/v1/objects/{id}/picture", s.require(viewer, s.objectPicture))
	mux.Handle("GET /api/v1/ai/search-model", s.require(viewer, s.searchModelStatus))
	mux.Handle("GET /api/v1/ai/classes", s.require(viewer, s.listClasses))
	mux.Handle("POST /api/v1/ai/classes", s.require(admin, s.saveClass))
	mux.Handle("PUT /api/v1/ai/classes/{id}", s.require(admin, s.saveClass))
	mux.Handle("DELETE /api/v1/ai/classes/{id}", s.require(admin, s.deleteClass))
	mux.Handle("POST /api/v1/ai/search-model/download", s.require(admin, s.downloadSearchModel))
	mux.Handle("GET /api/v1/ai/training", s.require(admin, s.listTraining))
	mux.Handle("POST /api/v1/ai/training", s.require(admin, s.addTraining))
	mux.Handle("GET /api/v1/ai/training/kit", s.require(admin, s.trainingKit))
	mux.Handle("GET /api/v1/ai/training/{id}/picture", s.require(admin, s.trainingPicture))
	mux.Handle("PUT /api/v1/ai/training/{id}", s.require(admin, s.setTrainingBoxes))
	mux.Handle("DELETE /api/v1/ai/training/{id}", s.require(admin, s.deleteTraining))
	mux.Handle("GET /api/v1/ai/detector", s.require(viewer, s.siteModelStatus))
	mux.Handle("PUT /api/v1/ai/detector", s.require(admin, s.installSiteModel))
	mux.Handle("DELETE /api/v1/ai/detector", s.require(admin, s.removeSiteModel))
	mux.Handle("GET /api/v1/bookmarks", s.require(viewer, s.listBookmarks))
	mux.Handle("POST /api/v1/bookmarks", s.require(operator, s.addBookmark))
	mux.Handle("DELETE /api/v1/bookmarks/{id}", s.require(operator, s.deleteBookmark))
	mux.Handle("GET /api/v1/incidents", s.require(viewer, s.listIncidents))
	mux.Handle("POST /api/v1/incidents", s.require(operator, s.createIncident))
	mux.Handle("GET /api/v1/incidents/{id}", s.require(viewer, s.getIncident))
	mux.Handle("PATCH /api/v1/incidents/{id}", s.require(operator, s.updateIncident))
	mux.Handle("DELETE /api/v1/incidents/{id}", s.require(admin, s.deleteIncident))
	mux.Handle("POST /api/v1/incidents/{id}/items", s.require(operator, s.addIncidentItem))
	mux.Handle("DELETE /api/v1/incidents/{id}/items/{item}", s.require(operator, s.deleteIncidentItem))
	mux.Handle("GET /api/v1/incidents/{id}/report", s.require(operator, s.incidentReport))
	mux.Handle("GET /api/v1/reports/alarms", s.require(operator, s.alarmReport))
	mux.Handle("GET /api/v1/reports/alarms.csv", s.require(operator, s.alarmReportCSV))

	mux.Handle("GET /api/v1/webhooks", s.require(admin, s.listWebhooks))
	mux.Handle("POST /api/v1/webhooks", s.require(admin, s.addWebhook))
	mux.Handle("PATCH /api/v1/webhooks/{id}", s.require(admin, s.updateWebhook))
	mux.Handle("DELETE /api/v1/webhooks/{id}", s.require(admin, s.deleteWebhook))
	mux.Handle("POST /api/v1/webhooks/{id}/test", s.require(admin, s.testWebhook))

	mux.Handle("GET /api/v1/users", s.require(admin, s.listUsers))
	mux.Handle("POST /api/v1/users", s.require(admin, s.addUser))
	mux.Handle("PATCH /api/v1/users/{id}", s.require(admin, s.updateUser))
	mux.Handle("DELETE /api/v1/users/{id}", s.require(admin, s.deleteUser))
	mux.Handle("DELETE /api/v1/users/{id}/sessions", s.require(admin, s.endUserSessions))
	mux.Handle("GET /api/v1/sessions", s.require(admin, s.listSessions))
	mux.Handle("DELETE /api/v1/sessions/{id}", s.require(admin, s.endOneSession))
	mux.Handle("POST /api/v1/sessions/end", s.require(admin, s.endSessionList))
	mux.Handle("GET /api/v1/audit", s.require(admin, s.auditLog))
	mux.Handle("GET /api/v1/audit.csv", s.require(admin, s.auditCSV))
	mux.Handle("GET /api/v1/logs", s.require(operator, s.listLogs))
	mux.Handle("GET /api/v1/logs.csv", s.require(operator, s.logsCSV))
	mux.Handle("GET /api/v1/audit/settings", s.require(admin, s.getAuditSettings))
	mux.Handle("PUT /api/v1/audit/settings", s.require(admin, s.putAuditSettings))
	mux.Handle("GET /api/v1/history/settings", s.require(admin, s.getHistorySettings))
	mux.Handle("PUT /api/v1/history/settings", s.require(admin, s.putHistorySettings))
	mux.Handle("GET /api/v1/system", s.require(admin, s.systemInfo))
	mux.Handle("GET /api/v1/recording-disks", s.require(admin, s.listRecordingDisks))
	mux.Handle("GET /api/v1/recording-disks/volumes", s.require(admin, s.recordingDiskVolumes))
	mux.Handle("GET /api/v1/recording-disks/{id}", s.require(admin, s.getRecordingDisk))
	mux.Handle("POST /api/v1/recording-disks", s.require(admin, s.addRecordingDisk))
	mux.Handle("PATCH /api/v1/recording-disks/{id}", s.require(admin, s.patchRecordingDisk))
	mux.Handle("DELETE /api/v1/recording-disks/{id}", s.require(admin, s.deleteRecordingDisk))
	mux.Handle("GET /api/v1/streaming", s.require(admin, s.streaming))
	mux.Handle("PUT /api/v1/streaming", s.require(admin, s.setStreaming))
	mux.Handle("GET /api/v1/system/log", s.require(admin, s.serverLog))
	mux.Handle("POST /api/v1/system/clock/accept", s.require(admin, s.acceptClock))
	mux.Handle("GET /api/v1/rules", s.require(admin, s.listRules))
	mux.Handle("POST /api/v1/rules", s.require(admin, s.saveRule))
	mux.Handle("PUT /api/v1/rules/{id}", s.require(admin, s.saveRule))
	mux.Handle("DELETE /api/v1/rules/{id}", s.require(admin, s.deleteRule))
	mux.Handle("GET /api/v1/buttons", s.require(viewer, s.listButtons))
	mux.Handle("POST /api/v1/buttons/{id}/press", s.require(operator, s.pressButton))
	mux.Handle("GET /api/v1/data", s.require(viewer, s.listData))
	mux.Handle("GET /api/v1/data/sources", s.require(viewer, s.dataSources))
	// Other systems send external data here with an HTTP integration's token.
	mux.HandleFunc("POST /api/v1/data", s.inboundData)
	mux.Handle("GET /api/v1/clocks", s.require(admin, s.getClocks))
	mux.Handle("PUT /api/v1/clocks", s.require(admin, s.putClocks))
	mux.Handle("POST /api/v1/clocks/sync", s.require(admin, s.syncClocks))
	mux.Handle("PUT /api/v1/cameras/{id}/clock", s.require(admin, s.putCameraClock))
	mux.Handle("POST /api/v1/cameras/{id}/clock/sync", s.require(admin, s.syncCameraClock))
	mux.Handle("GET /api/v1/remote", s.require(admin, s.getRemote))
	mux.Handle("PUT /api/v1/remote", s.require(admin, s.putRemote))
	mux.Handle("GET /api/v1/mail", s.require(admin, s.getMail))
	mux.Handle("PUT /api/v1/mail", s.require(admin, s.putMail))
	mux.Handle("POST /api/v1/mail/test", s.require(admin, s.testMail))
	mux.Handle("GET /api/v1/email-groups", s.require(admin, s.listEmailGroups))
	mux.Handle("PUT /api/v1/email-groups", s.require(admin, s.putEmailGroups))
	mux.Handle("GET /api/v1/recording-templates", s.require(admin, s.listRecordingTemplates))
	mux.Handle("PUT /api/v1/recording-templates", s.require(admin, s.putRecordingTemplates))
	mux.Handle("POST /api/v1/backup", s.require(admin, s.backup))
	mux.Handle("POST /api/v1/restore", s.require(admin, s.restore))

	mux.Handle("GET /api/v1/access/systems", s.require(admin, s.listAccessSystems))
	mux.Handle("POST /api/v1/access/systems", s.require(admin, s.addAccessSystem))
	mux.Handle("POST /api/v1/access/systems/test", s.require(admin, s.testAccessSystem))
	mux.Handle("PATCH /api/v1/access/systems/{id}", s.require(admin, s.updateAccessSystem))
	mux.Handle("DELETE /api/v1/access/systems/{id}", s.require(admin, s.deleteAccessSystem))
	mux.Handle("POST /api/v1/access/systems/{id}/token", s.require(admin, s.newAccessSystemToken))
	// Access control systems send door events here with their own token.
	mux.HandleFunc("POST /api/v1/access/events", s.inboundDoorEvent)
	mux.Handle("GET /api/v1/doors", s.require(viewer, s.listDoors))
	mux.Handle("GET /api/v1/doors/events", s.require(viewer, s.listDoorEvents))
	mux.Handle("PATCH /api/v1/doors/{id}", s.require(admin, s.updateDoor))
	mux.Handle("DELETE /api/v1/doors/{id}", s.require(admin, s.deleteDoor))
	mux.Handle("POST /api/v1/doors/{id}/unlock", s.require(operator, s.unlockDoor))

	mux.Handle("GET /api/v1/integrations", s.require(admin, s.listIntegrations))
	mux.Handle("GET /api/v1/integrations/presets", s.require(admin, s.integrationPresets))
	mux.Handle("POST /api/v1/integrations", s.require(admin, s.addIntegration))
	mux.Handle("POST /api/v1/integrations/test-line", s.require(admin, s.testLine))
	mux.Handle("PUT /api/v1/integrations/{id}", s.require(admin, s.updateIntegration))
	mux.Handle("DELETE /api/v1/integrations/{id}", s.require(admin, s.deleteIntegration))
	mux.Handle("POST /api/v1/integrations/{id}/token", s.require(admin, s.newIntegrationToken))
	mux.Handle("GET /api/v1/points", s.require(viewer, s.listPoints))
	mux.Handle("PUT /api/v1/points/{id}", s.require(admin, s.updatePoint))
	mux.Handle("DELETE /api/v1/points/{id}", s.require(admin, s.deletePoint))
	// Other systems send point changes here with an HTTP integration's token.
	mux.HandleFunc("POST /api/v1/points/events", s.inboundPoint)
	return securityHeaders(bodyDeadline(mux))
}

// A request body must keep arriving: bodyGrace to start, then at least
// bodyMinRate on average. A big upload on a slow link (a backup, a site
// map plan, a detector) has all the time it needs, but a client that
// sends a byte a minute to hold a connection open is cut off. Once the
// body is in, the deadline goes, so live event streams and long exports,
// which send for hours, are not.
var (
	bodyGrace   = 60 * time.Second
	bodyMinRate = 4 << 10 // bytes a second
)

func bodyDeadline(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body == nil || r.Body == http.NoBody || r.ContentLength == 0 {
			next.ServeHTTP(w, r)
			return
		}
		b := &deadlineBody{ReadCloser: r.Body, rc: http.NewResponseController(w), start: time.Now()}
		b.extend()
		r.Body = b
		next.ServeHTTP(w, r)
	})
}

// deadlineBody moves the connection's read deadline on as a body arrives,
// and takes it away once the body has all come.
type deadlineBody struct {
	io.ReadCloser
	rc    *http.ResponseController
	start time.Time
	n     int64
	done  bool
}

func (b *deadlineBody) extend() {
	allowed := bodyGrace + time.Duration(float64(b.n)/float64(bodyMinRate)*float64(time.Second))
	_ = b.rc.SetReadDeadline(b.start.Add(allowed))
}

func (b *deadlineBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.n += int64(n)
	if err != nil {
		if err == io.EOF && !b.done {
			b.done = true
			_ = b.rc.SetReadDeadline(time.Time{})
		}
		return n, err
	}
	b.extend()
	return n, nil
}

// health answers GET /api/v1/health, without signing in, with the server's
// version, so apps and the admin tool can tell it is up.
func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": Version})
}

// discover looks for ONVIF cameras on the local network for 3 seconds and
// lists the ones that answered, marking those already added (markAdded).
func (s *Server) discover(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	devices, err := s.Discover(ctx, 3*time.Second)
	if err != nil {
		s.Log.Error("camera discovery failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "discovery failed"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": s.markAdded(r.Context(), devices)})
}

// scan looks for cameras in an address range, for cameras the network-wide
// discovery doesn't reach.
func (s *Server) scan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Range string `json:"range"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}
	hosts, err := onvif.ExpandRange(req.Range)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	scan := s.Scan
	if scan == nil {
		scan = onvif.Scan
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	devices, err := scan(ctx, hosts, 2*time.Second)
	if err != nil {
		s.Log.Error("camera scan failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "scan failed"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": s.markAdded(r.Context(), devices), "scanned": len(hosts)})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Strict-Transport-Security", "max-age=31536000")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// writeJSON answers with status and v as JSON.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

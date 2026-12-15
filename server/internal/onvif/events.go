package onvif

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
)

// ErrNoEvents means the camera has no ONVIF event service.
var ErrNoEvents = errors.New("camera has no ONVIF event service")

// Alarm kinds the server understands. Other camera events are ignored.
const (
	AlarmMotion = "motion"
	AlarmTamper = "tamper"
	AlarmInput  = "input"
	// Detections from camera analytics. Person and vehicle are used when the
	// camera says what it saw; object covers line crossing, area intrusion,
	// loitering and analytics scenarios with no class.
	AlarmPerson  = "person"
	AlarmVehicle = "vehicle"
	AlarmObject  = "object"
)

// Notification is one event message from a camera, as received.
type Notification struct {
	Topic     string
	Time      time.Time
	Operation string // Initialized, Changed or Deleted
	Source    map[string]string
	Data      map[string]string
}

// Alarm is a notification the server understands: something started or stopped.
type Alarm struct {
	Kind   string // one of the Alarm* kinds
	Source string // which detector, window or input, when the camera says
	Active bool
	Time   time.Time
	Topic  string
	// Initial is true for the state a camera reports when a subscription
	// starts, which is not a change.
	Initial bool
	// Pulse is true for a detection with no state, such as a line being
	// crossed: it starts and ends at Time.
	Pulse bool
}

// Classify turns a camera notification into an alarm, or reports false
// for events the server doesn't use. It recognises the ONVIF standard
// topics and the common variants from Axis, Avigilon, Hanwha, Hikvision
// and Dahua. Most carry a boolean data item; analytics events with none,
// such as tns1:RuleEngine/LineDetector/Crossed, are pulses.
func Classify(n Notification) (Alarm, bool) {
	topic := strings.ToLower(n.Topic)
	var kind string
	switch {
	case strings.Contains(topic, "tamper"), strings.Contains(topic, "globalscenechange"),
		strings.Contains(topic, "imagetooblurry"), strings.Contains(topic, "imagetoodark"),
		strings.Contains(topic, "imagetoobright"):
		kind = AlarmTamper
	case isAnalytics(topic):
		kind = analyticsKind(topic, n.Data)
	case strings.Contains(topic, "motion"):
		kind = AlarmMotion
	case strings.Contains(topic, "digitalinput"), strings.Contains(topic, "io/port"),
		strings.Contains(topic, "/input"):
		kind = AlarmInput
	default:
		return Alarm{}, false
	}
	a := Alarm{
		Kind:    kind,
		Source:  sourceName(n.Source),
		Time:    n.Time,
		Topic:   n.Topic,
		Initial: n.Operation == "Initialized",
	}
	analytics := kind == AlarmPerson || kind == AlarmVehicle || kind == AlarmObject
	active, ok := boolItem(n.Data, !analytics)
	switch {
	case ok:
		a.Active = active
	case analytics:
		// A detection with no state is a moment, not a period. The state a
		// camera reports when subscribing is not a new detection.
		if a.Initial || n.Operation == "Deleted" {
			return Alarm{}, false
		}
		a.Active, a.Pulse = true, true
	default:
		return Alarm{}, false
	}
	if a.Source == "" && analytics {
		// Axis Object Analytics names the scenario in the topic only.
		a.Source = n.Topic[strings.LastIndex(n.Topic, "/")+1:]
	}
	return a, true
}

// analyticsTopics are parts of topics used for object analytics: the
// ONVIF rule engine detectors and the vendors' own names.
var analyticsTopics = []string{
	"fielddetector", "linedetector", "loiteringdetector", "objectdetection",
	"objectanalytics", "intrusion", "linecross", "crossline", "loitering",
	"humandetect", "peopledetect", "persondetect", "vehicledetect",
	"objectclassification", "objectinarea", "objectinfield", "objectdetector",
}

func isAnalytics(topic string) bool {
	for _, t := range analyticsTopics {
		if strings.Contains(topic, t) {
			return true
		}
	}
	return false
}

var (
	personWords  = []string{"human", "person", "people", "pedestrian", "face"}
	vehicleWords = []string{"vehicle", "car", "truck", "bus", "bike", "bicycle", "motorcycle", "licenseplate"}
)

// analyticsKind says whether a detection was of a person, a vehicle or
// an unnamed object, from the class the camera gives in its data
// (ONVIF ClassTypes and similar) or else in its topic.
func analyticsKind(topic string, data map[string]string) string {
	for _, name := range []string{"ClassTypes", "ClassType", "Class", "ObjectType", "ObjectClass", "Type", "TargetType"} {
		if v, ok := data[name]; ok {
			if k := classOf(strings.ToLower(v)); k != "" {
				return k
			}
		}
	}
	if k := classOf(topic); k != "" {
		return k
	}
	return AlarmObject
}

func classOf(s string) string {
	for _, w := range personWords {
		if containsWord(s, w) {
			return AlarmPerson
		}
	}
	for _, w := range vehicleWords {
		if containsWord(s, w) {
			return AlarmVehicle
		}
	}
	return ""
}

// containsWord is strings.Contains for short words that turn up inside
// others ("car" in "scenario", "face" in "interface"): it needs the word
// to start the text or follow a non-letter. Topics run words together
// ("FaceDetector"), so nothing is needed after it.
func containsWord(s, w string) bool {
	if len(w) > 4 {
		return strings.Contains(s, w)
	}
	for i := 0; ; {
		j := strings.Index(s[i:], w)
		if j < 0 {
			return false
		}
		j += i
		if j == 0 || !isLetter(s[j-1]) {
			return true
		}
		i = j + 1
	}
}

func isLetter(b byte) bool { return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' }

// boolItem finds the state in an event's data: IsMotion, State,
// LogicalState, IsTamper, active and similar names, or, when loose, the
// only item. Analytics data is not loose: its only item may be an object
// id or a class.
func boolItem(data map[string]string, loose bool) (bool, bool) {
	for _, name := range []string{"IsMotion", "State", "LogicalState", "IsTamper", "IsInside", "isDetected", "IsDetected", "active", "Active"} {
		if v, ok := data[name]; ok {
			return parseBool(v)
		}
	}
	if !loose {
		return false, false
	}
	if v, ok := data["Value"]; ok {
		return parseBool(v)
	}
	if len(data) == 1 {
		for _, v := range data {
			return parseBool(v)
		}
	}
	return false, false
}

func parseBool(v string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "1", "active", "on":
		return true, true
	case "false", "0", "inactive", "off":
		return false, true
	}
	return false, false
}

func sourceName(src map[string]string) string {
	for _, name := range []string{"InputToken", "port", "Port", "Rule", "VideoSourceConfigurationToken", "VideoSourceToken", "Source", "window", "Window"} {
		if v, ok := src[name]; ok && v != "" {
			return v
		}
	}
	return ""
}

// Subscription is a PullPoint subscription on a camera.
type Subscription struct {
	c        *Client
	http     *http.Client
	address  string
	refParms string // ReferenceParameters to echo back, for cameras that need them
}

// Subscribe creates a PullPoint subscription. The camera ends it after
// about two minutes unless Pull or Renew is called.
func (c *Client) Subscribe(ctx context.Context) (*Subscription, error) {
	if c.eventsURL == "" {
		return nil, ErrNoEvents
	}
	// PullMessages waits on the camera for up to 10 seconds, so allow longer.
	hc := &http.Client{Timeout: 30 * time.Second, Transport: c.HTTP.Transport, CheckRedirect: c.HTTP.CheckRedirect}
	var resp struct {
		Body struct {
			Resp struct {
				Ref struct {
					Address string `xml:"Address"`
					Params  struct {
						Inner string `xml:",innerxml"`
					} `xml:"ReferenceParameters"`
				} `xml:"SubscriptionReference"`
			} `xml:"CreatePullPointSubscriptionResponse"`
		} `xml:"Body"`
	}
	err := c.callWith(ctx, hc, c.eventsURL, true, "",
		`<tev:CreatePullPointSubscription><tev:InitialTerminationTime>PT120S</tev:InitialTerminationTime></tev:CreatePullPointSubscription>`, &resp)
	if err != nil {
		return nil, err
	}
	addr := c.sameHost(strings.TrimSpace(resp.Body.Resp.Ref.Address))
	if addr == "" {
		return nil, errors.New("camera did not return a subscription address")
	}
	return &Subscription{c: c, http: hc, address: addr, refParms: strings.TrimSpace(resp.Body.Resp.Ref.Params.Inner)}, nil
}

func (s *Subscription) header(action string) string {
	return `<wsa:Action>` + action + `</wsa:Action><wsa:To>` + xmlEscape(s.address) + `</wsa:To>` + s.refParms
}

// Pull waits up to 10 seconds for events and returns those that arrived.
// Each pull also extends the subscription on most cameras; call Renew too.
func (s *Subscription) Pull(ctx context.Context) ([]Notification, error) {
	var resp struct {
		Body struct {
			Resp struct {
				Messages []struct {
					Topic   string `xml:"Topic"`
					Message struct {
						Msg struct {
							UtcTime   string `xml:"UtcTime,attr"`
							Operation string `xml:"PropertyOperation,attr"`
							Source    struct {
								Items []simpleItem `xml:"SimpleItem"`
							} `xml:"Source"`
							Data struct {
								Items []simpleItem `xml:"SimpleItem"`
							} `xml:"Data"`
						} `xml:"Message"`
					} `xml:"Message"`
				} `xml:"NotificationMessage"`
			} `xml:"PullMessagesResponse"`
		} `xml:"Body"`
	}
	err := s.c.callWith(ctx, s.http, s.address, true,
		s.header("http://www.onvif.org/ver10/events/wsdl/PullPointSubscription/PullMessagesRequest"),
		`<tev:PullMessages><tev:Timeout>PT10S</tev:Timeout><tev:MessageLimit>64</tev:MessageLimit></tev:PullMessages>`, &resp)
	if err != nil {
		return nil, err
	}
	received := s.c.now().UTC()
	out := make([]Notification, 0, len(resp.Body.Resp.Messages))
	for _, m := range resp.Body.Resp.Messages {
		t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(m.Message.Msg.UtcTime))
		if err != nil {
			t = received
		} else {
			// Camera clocks drift; report the time on our clock.
			t = t.Add(-s.c.clockSkew).UTC()
			// A camera hands events over within seconds, so a time far
			// from now is a clock that changed since it was read: the
			// time it arrived is nearer the truth.
			if d := received.Sub(t); d > maxEventDelay || d < -eventClockSlack {
				t = received
			}
		}
		out = append(out, Notification{
			Topic:     strings.TrimSpace(m.Topic),
			Time:      t,
			Operation: m.Message.Msg.Operation,
			Source:    items(m.Message.Msg.Source.Items),
			Data:      items(m.Message.Msg.Data.Items),
		})
	}
	return out, nil
}

// maxEventDelay is how old an event's time may be when it is pulled, and
// eventClockSlack how far ahead, before the time it arrived is used
// instead.
const (
	maxEventDelay   = 5 * time.Minute
	eventClockSlack = 30 * time.Second
)

// Renew extends the subscription by two minutes. It reads the camera's
// clock again first: the server's clock keeper, or someone at the
// camera, may have set it since, and event times and the password's
// timestamp go by how far it is from ours.
func (s *Subscription) Renew(ctx context.Context) error {
	_, _ = s.c.ReadClock(ctx)
	var resp struct{}
	return s.c.callWith(ctx, s.http, s.address, true,
		s.header("http://docs.oasis-open.org/wsn/bw-2/SubscriptionManager/RenewRequest"),
		`<wsnt:Renew><wsnt:TerminationTime>PT120S</wsnt:TerminationTime></wsnt:Renew>`, &resp)
}

// Unsubscribe ends the subscription. Errors are ignored by callers: the
// camera drops it by itself when it expires.
func (s *Subscription) Unsubscribe(ctx context.Context) error {
	var resp struct{}
	return s.c.callWith(ctx, s.http, s.address, true,
		s.header("http://docs.oasis-open.org/wsn/bw-2/SubscriptionManager/UnsubscribeRequest"),
		`<wsnt:Unsubscribe/>`, &resp)
}

type simpleItem struct {
	Name  string `xml:"Name,attr"`
	Value string `xml:"Value,attr"`
}

func items(in []simpleItem) map[string]string {
	out := make(map[string]string, len(in))
	for _, it := range in {
		out[it.Name] = it.Value
	}
	return out
}

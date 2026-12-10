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
	Kind   string // AlarmMotion, AlarmTamper or AlarmInput
	Source string // which detector, window or input, when the camera says
	Active bool
	Time   time.Time
	Topic  string
	// Initial is true for the state a camera reports when a subscription
	// starts, which is not a change.
	Initial bool
}

// Classify turns a camera notification into an alarm, or reports false
// for events the server doesn't use. It recognises the ONVIF standard
// topics and the common variants from Axis, Avigilon, Hanwha, Hikvision
// and Dahua, which all carry a boolean data item.
func Classify(n Notification) (Alarm, bool) {
	topic := strings.ToLower(n.Topic)
	var kind string
	switch {
	case strings.Contains(topic, "tamper"), strings.Contains(topic, "globalscenechange"),
		strings.Contains(topic, "imagetooblurry"), strings.Contains(topic, "imagetoodark"),
		strings.Contains(topic, "imagetoobright"):
		kind = AlarmTamper
	case strings.Contains(topic, "motion"):
		kind = AlarmMotion
	case strings.Contains(topic, "digitalinput"), strings.Contains(topic, "io/port"),
		strings.Contains(topic, "/input"):
		kind = AlarmInput
	default:
		return Alarm{}, false
	}
	active, ok := boolItem(n.Data)
	if !ok {
		return Alarm{}, false
	}
	return Alarm{
		Kind:    kind,
		Source:  sourceName(n.Source),
		Active:  active,
		Time:    n.Time,
		Topic:   n.Topic,
		Initial: n.Operation == "Initialized",
	}, true
}

// boolItem finds the state in an event's data: IsMotion, State,
// LogicalState, IsTamper, active and similar names, or the only item.
func boolItem(data map[string]string) (bool, bool) {
	for _, name := range []string{"IsMotion", "State", "LogicalState", "IsTamper", "IsInside", "active", "Active", "Value"} {
		if v, ok := data[name]; ok {
			return parseBool(v)
		}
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
	hc := &http.Client{Timeout: 30 * time.Second, Transport: c.HTTP.Transport}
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
	out := make([]Notification, 0, len(resp.Body.Resp.Messages))
	for _, m := range resp.Body.Resp.Messages {
		t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(m.Message.Msg.UtcTime))
		if err != nil {
			t = time.Now().UTC()
		} else {
			// Camera clocks drift; report the time on our clock.
			t = t.Add(-s.c.clockSkew).UTC()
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

// Renew extends the subscription by two minutes.
func (s *Subscription) Renew(ctx context.Context) error {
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

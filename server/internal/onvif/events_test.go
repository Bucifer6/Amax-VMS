package onvif

import (
	"context"
	"testing"
	"time"
)

func TestClassify(t *testing.T) {
	cases := []struct {
		topic  string
		data   map[string]string
		src    map[string]string
		kind   string
		active bool
		source string
		ok     bool
	}{
		{"tns1:VideoSource/MotionAlarm", map[string]string{"State": "true"}, map[string]string{"Source": "VS1"}, AlarmMotion, true, "VS1", true},
		{"tns1:RuleEngine/CellMotionDetector/Motion", map[string]string{"IsMotion": "false"}, map[string]string{"Rule": "MyMotion"}, AlarmMotion, false, "MyMotion", true},
		{"tns1:RuleEngine/tnsaxis:VMD3/vmd3_video_1", map[string]string{"active": "1"}, nil, "", false, "", false}, // unknown topic
		{"tnsaxis:VideoAnalytics/MotionDetection", map[string]string{"active": "1"}, map[string]string{"window": "0"}, AlarmMotion, true, "0", true},
		{"tns1:VideoSource/GlobalSceneChange/ImagingService", map[string]string{"State": "true"}, nil, AlarmTamper, true, "", true},
		{"tns1:RuleEngine/TamperDetector/Tamper", map[string]string{"IsTamper": "true"}, nil, AlarmTamper, true, "", true},
		{"tns1:Device/Trigger/DigitalInput", map[string]string{"LogicalState": "true"}, map[string]string{"InputToken": "DI_1"}, AlarmInput, true, "DI_1", true},
		{"tnsaxis:Device/IO/Port", map[string]string{"state": "1"}, map[string]string{"port": "1"}, AlarmInput, true, "1", true},
		{"tns1:VideoSource/MotionAlarm", map[string]string{"State": "maybe"}, nil, "", false, "", false}, // not a boolean
		{"tns1:Monitoring/ProcessorUsage", map[string]string{"Value": "1"}, nil, "", false, "", false},
	}
	for _, c := range cases {
		a, ok := Classify(Notification{Topic: c.topic, Data: c.data, Source: c.src, Operation: "Changed"})
		if ok != c.ok || a.Kind != c.kind || a.Active != c.active || a.Source != c.source {
			t.Errorf("Classify(%s, %v) = %+v, %v", c.topic, c.data, a, ok)
		}
	}
	if a, _ := Classify(Notification{Topic: "tns1:VideoSource/MotionAlarm", Data: map[string]string{"State": "false"}, Operation: "Initialized"}); !a.Initial {
		t.Error("Initialized not marked initial")
	}
}

func TestClassifyAnalytics(t *testing.T) {
	cases := []struct {
		topic  string
		op     string
		data   map[string]string
		src    map[string]string
		kind   string
		active bool
		pulse  bool
		source string
		ok     bool
	}{
		// ONVIF rule engine detectors.
		{"tns1:RuleEngine/FieldDetector/ObjectsInside", "Changed", map[string]string{"IsInside": "true"}, map[string]string{"Rule": "Yard"}, AlarmObject, true, false, "Yard", true},
		{"tns1:RuleEngine/LineDetector/Crossed", "Changed", map[string]string{"ObjectId": "1"}, map[string]string{"Rule": "Gate"}, AlarmObject, true, true, "Gate", true},
		{"tns1:RuleEngine/LineDetector/Crossed", "Initialized", map[string]string{"ObjectId": "1"}, map[string]string{"Rule": "Gate"}, "", false, false, "", false},
		{"tns1:RuleEngine/LoiteringDetector/ObjectIsLoitering", "Changed", map[string]string{"ObjectId": "4"}, nil, AlarmObject, true, true, "ObjectIsLoitering", true},
		{"tns1:RuleEngine/ObjectDetection/Object", "Changed", map[string]string{"ClassTypes": "Human"}, map[string]string{"Rule": "R1"}, AlarmPerson, true, true, "R1", true},
		{"tns1:RuleEngine/ObjectDetection/Object", "Changed", map[string]string{"ClassTypes": "Vehicle"}, nil, AlarmVehicle, true, true, "Object", true},
		// Axis Object Analytics: the scenario is in the topic.
		{"tnsaxis:CameraApplicationPlatform/ObjectAnalytics/Device1Scenario1", "Changed", map[string]string{"active": "1"}, nil, AlarmObject, true, false, "Device1Scenario1", true},
		{"tnsaxis:CameraApplicationPlatform/ObjectAnalytics/Device1Scenario1", "Changed", map[string]string{"active": "0"}, nil, AlarmObject, false, false, "Device1Scenario1", true},
		// Vendor topics naming the class.
		{"tns1:RuleEngine/HumanDetector/Detected", "Changed", map[string]string{"State": "true"}, nil, AlarmPerson, true, false, "Detected", true},
		{"tns1:RuleEngine/MyRuleDetector/PeopleDetect", "Changed", map[string]string{"State": "true"}, map[string]string{"Rule": "MyPeopleDetectorRule"}, AlarmPerson, true, false, "MyPeopleDetectorRule", true},
		{"tns1:RuleEngine/MyRuleDetector/VehicleDetect", "Changed", map[string]string{"State": "false"}, nil, AlarmVehicle, false, false, "VehicleDetect", true},
		{"tnsaxis:CameraApplicationPlatform/AnavaAgent/Person", "Changed", map[string]string{"isDetected": "true"}, nil, "", false, false, "", false}, // not an analytics topic we know
		{"tns1:RuleEngine/FieldDetector/ObjectsInside", "Changed", map[string]string{"IsInside": "true", "ObjectType": "Car"}, nil, AlarmVehicle, true, false, "ObjectsInside", true},
		// "scenario" holds "car" and "interface" holds "face", but neither is a class.
		{"tnsaxis:CameraApplicationPlatform/ObjectAnalytics/Device1Scenario2", "Changed", map[string]string{"active": "1", "Type": "Interface"}, nil, AlarmObject, true, false, "Device1Scenario2", true},
	}
	for _, c := range cases {
		a, ok := Classify(Notification{Topic: c.topic, Data: c.data, Source: c.src, Operation: c.op})
		if ok != c.ok || a.Kind != c.kind || a.Active != c.active || a.Pulse != c.pulse || a.Source != c.source {
			t.Errorf("Classify(%s, %v) = %+v, %v", c.topic, c.data, a, ok)
		}
	}
}

func TestSubscribeAndPull(t *testing.T) {
	cam := newFakeCamera(t)
	c := NewClient(cam.srv.URL+"/onvif/device_service", "admin", cam.pass)
	ctx := context.Background()
	if err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	sub, err := c.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	msgs, err := sub.Pull(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 || msgs[0].Topic != "tns1:VideoSource/MotionAlarm" || msgs[0].Data["State"] != "true" || msgs[0].Source["Source"] != "VideoSource_1" {
		t.Fatalf("messages = %+v", msgs)
	}
	// The camera's clock is an hour fast; times come back on our clock.
	if d := time.Since(msgs[0].Time); d < -5*time.Second || d > 5*time.Second {
		t.Fatalf("event time %v is not corrected for camera clock skew", msgs[0].Time)
	}
	if a, ok := Classify(msgs[0]); !ok || a.Kind != AlarmMotion || !a.Active {
		t.Fatalf("classified as %+v %v", a, ok)
	}
	if _, ok := Classify(msgs[1]); ok {
		t.Fatal("relay output should be ignored")
	}
	if err := sub.Renew(ctx); err != nil {
		t.Fatal(err)
	}
	if err := sub.Unsubscribe(ctx); err != nil {
		t.Fatal(err)
	}
}

// The clock skew was measured once, at Connect, and a subscription lives
// for days. Once the server set the camera's clock, every event from a
// camera that accepted the stale password timestamp was an hour off,
// pointing alarms at the wrong video. Now each Renew reads the clock
// again, and an event time far from when it arrived is not believed.
func TestEventTimesFollowTheCameraClock(t *testing.T) {
	cam := newFakeCamera(t)
	c := NewClient(cam.srv.URL+"/onvif/device_service", "admin", cam.pass)
	ctx := context.Background()
	if err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	sub, err := c.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	near := func(when string) {
		t.Helper()
		msgs, err := sub.Pull(ctx)
		if err != nil || len(msgs) == 0 {
			t.Fatalf("%s: %v %v", when, msgs, err)
		}
		if d := time.Since(msgs[0].Time); d < -5*time.Second || d > 5*time.Second {
			t.Fatalf("%s: event time is %v off", when, d.Round(time.Second))
		}
	}
	near("an hour-fast camera")

	// The server sets the camera's clock right; the camera accepts the
	// old timestamp.
	cam.jump.Store(int64(-time.Hour))
	cam.anyCreated.Store(true)
	near("before the clock is read again")

	cam.anyCreated.Store(false)
	if err := sub.Renew(ctx); err != nil {
		t.Fatalf("renew with the clock read again: %v", err)
	}
	if c.clockSkew > 5*time.Second || c.clockSkew < -5*time.Second {
		t.Errorf("skew after renew = %v", c.clockSkew)
	}
	near("after renewing")
}

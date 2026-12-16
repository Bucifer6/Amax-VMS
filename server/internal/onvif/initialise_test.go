package onvif

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeNewDevice is an ONVIF device that lists and creates users. With
// openAuth it takes every request without a login, like a camera with
// ONVIF authentication turned off; otherwise it does only until it has
// a user. weak refuses passwords without a digit.
type fakeNewDevice struct {
	t        *testing.T
	mu       sync.Mutex
	users    []string
	openAuth bool
	weak     bool
	getFault int // answers GetUsers with this HTTP status and a fault
	asked    []string
}

const notAuthorized = `<?xml version="1.0"?><env:Envelope xmlns:env="http://www.w3.org/2003/05/soap-envelope" xmlns:ter="http://www.onvif.org/ver10/error"><env:Body><env:Fault><env:Code><env:Value>env:Sender</env:Value><env:Subcode><env:Value>ter:NotAuthorized</env:Value></env:Subcode></env:Code><env:Reason><env:Text>Sender not authorized</env:Text></env:Reason></env:Fault></env:Body></env:Envelope>`

func fault(sub1, sub2, text string) string {
	return `<?xml version="1.0"?><env:Envelope xmlns:env="http://www.w3.org/2003/05/soap-envelope" xmlns:ter="http://www.onvif.org/ver10/error"><env:Body><env:Fault><env:Code><env:Value>env:Sender</env:Value><env:Subcode><env:Value>` +
		sub1 + `</env:Value><env:Subcode><env:Value>` + sub2 + `</env:Value></env:Subcode></env:Subcode></env:Code><env:Reason><env:Text>` + text + `</env:Text></env:Reason></env:Fault></env:Body></env:Envelope>`
}

func (d *fakeNewDevice) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	body := string(b)
	if strings.Contains(body, "UsernameToken") || r.Header.Get("Authorization") != "" {
		d.t.Errorf("sent with a login: %s", body)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	w.Header().Set("Content-Type", "application/soap+xml")
	open := d.openAuth || len(d.users) == 0
	switch {
	case strings.Contains(body, "<tds:GetUsers/>"):
		d.asked = append(d.asked, "GetUsers")
		if d.getFault != 0 {
			w.WriteHeader(d.getFault)
			fmt.Fprint(w, fault("ter:ActionNotSupported", "ter:Busy", "Not now"))
			return
		}
		if !open {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, notAuthorized)
			return
		}
		var list strings.Builder
		for _, u := range d.users {
			list.WriteString(`<tds:User><tt:Username>` + u + `</tt:Username><tt:UserLevel>Administrator</tt:UserLevel></tds:User>`)
		}
		fmt.Fprint(w, `<?xml version="1.0"?><env:Envelope xmlns:env="http://www.w3.org/2003/05/soap-envelope" xmlns:tds="http://www.onvif.org/ver10/device/wsdl" xmlns:tt="http://www.onvif.org/ver10/schema"><env:Body><tds:GetUsersResponse>`+
			list.String()+`</tds:GetUsersResponse></env:Body></env:Envelope>`)
	case strings.Contains(body, "<tds:CreateUsers>"):
		d.asked = append(d.asked, "CreateUsers")
		if !open {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, notAuthorized)
			return
		}
		user := body[strings.Index(body, "<tds:User>"):strings.Index(body, "</tds:User>")]
		if d.weak && !strings.ContainsAny(user[strings.Index(user, "<tt:Password>"):], "0123456789") {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, fault("ter:OperationProhibited", "ter:PasswordTooWeak", "Too weak password"))
			return
		}
		d.users = append(d.users, user)
		fmt.Fprint(w, `<?xml version="1.0"?><env:Envelope xmlns:env="http://www.w3.org/2003/05/soap-envelope" xmlns:tds="http://www.onvif.org/ver10/device/wsdl"><env:Body><tds:CreateUsersResponse/></env:Body></env:Envelope>`)
	default:
		d.t.Errorf("unexpected request %s", body)
	}
}

func (d *fakeNewDevice) log() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := strings.Join(d.asked, ",")
	d.asked = nil
	return s
}

// A factory-new device takes its first user without a login; once it
// has one it refuses, and that says it is not new.
func TestSetFirstUser(t *testing.T) {
	d := &fakeNewDevice{t: t}
	srv := httptest.NewServer(d)
	defer srv.Close()
	ctx := context.Background()
	c := NewClient(srv.URL, "", "")
	if err := c.SetFirstUser(ctx, "amax", "N3w&<pass"); err != nil {
		t.Fatal(err)
	}
	if len(d.users) != 1 || d.users[0] != "<tds:User><tt:Username>amax</tt:Username><tt:Password>N3w&amp;&lt;pass</tt:Password><tt:UserLevel>Administrator</tt:UserLevel>" {
		t.Fatalf("created %q", d.users)
	}
	if got := d.log(); got != "GetUsers,CreateUsers" {
		t.Fatalf("asked %s", got)
	}
	if c.Username != "amax" || c.Password != "N3w&<pass" {
		t.Fatalf("client signs in as %q/%q", c.Username, c.Password)
	}
	// It has a user now and wants a login to list them: CreateUsers is
	// refused too.
	if err := NewClient(srv.URL, "", "").SetFirstUser(ctx, "other", "Another-pass1"); !errors.Is(err, ErrHasUsers) {
		t.Fatalf("second first user: %v", err)
	}
	if len(d.users) != 1 {
		t.Fatalf("users %q", d.users)
	}
}

// A camera with users and ONVIF authentication turned off would take
// CreateUsers from anyone: it lists its users, so it is not asked to.
func TestSetFirstUserOpenDeviceWithUsers(t *testing.T) {
	d := &fakeNewDevice{t: t, openAuth: true, users: []string{"admin"}}
	srv := httptest.NewServer(d)
	defer srv.Close()
	if err := NewClient(srv.URL, "", "").SetFirstUser(context.Background(), "amax", "First-pass1"); !errors.Is(err, ErrHasUsers) {
		t.Fatalf("open device with users: %v", err)
	}
	if got := d.log(); got != "GetUsers" {
		t.Fatalf("asked %s", got)
	}
	// With auth off and no users it is new.
	d.users = nil
	if err := NewClient(srv.URL, "", "").SetFirstUser(context.Background(), "amax", "First-pass1"); err != nil {
		t.Fatal(err)
	}
}

// A device that won't say whether it has users, other than for want of
// a login, is not given one.
func TestSetFirstUserCannotList(t *testing.T) {
	d := &fakeNewDevice{t: t, getFault: http.StatusInternalServerError}
	srv := httptest.NewServer(d)
	defer srv.Close()
	err := NewClient(srv.URL, "", "").SetFirstUser(context.Background(), "amax", "First-pass1")
	var f *FaultError
	if !errors.As(err, &f) || f.Code != "Busy" {
		t.Fatalf("got %v", err)
	}
	if got := d.log(); got != "GetUsers" {
		t.Fatalf("asked %s", got)
	}
}

// A device that refuses the user says why.
func TestSetFirstUserRefused(t *testing.T) {
	d := &fakeNewDevice{t: t, weak: true}
	srv := httptest.NewServer(d)
	defer srv.Close()
	err := NewClient(srv.URL, "", "").SetFirstUser(context.Background(), "amax", "password")
	var refused *UserRefusedError
	if !errors.As(err, &refused) || refused.Code != "PasswordTooWeak" || refused.Reason != "Too weak password" {
		t.Fatalf("got %v", err)
	}
	if len(d.users) != 0 {
		t.Fatal("the weak user was taken")
	}
}

// faultCode is the innermost subcode without its prefix.
func TestFaultCode(t *testing.T) {
	for in, want := range map[string]string{
		fault("ter:InvalidArgVal", "ter:UsernameTooShort", "x"): "UsernameTooShort",
		notAuthorized: "NotAuthorized",
		`<?xml version="1.0"?><env:Envelope xmlns:env="http://www.w3.org/2003/05/soap-envelope"><env:Body><env:Fault><env:Code><env:Value>env:Receiver</env:Value></env:Code></env:Fault></env:Body></env:Envelope>`: "Receiver",
		"not xml": "",
	} {
		if got := faultCode([]byte(in)); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

package accessctl

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// acm talks to an Avigilon Access Control Manager appliance through its
// REST API, which ACM sells as a one-off licence per appliance. The
// installer makes an identity with remote (REST) access and a role with
// the REST rights the server needs; every request signs in with HTTP Basic.
//
// What the server does with it today: checks the connection and lists
// the doors (GET /doors.xml, each door's dn and plasecName). ACM's REST
// API has no event feed: live events come from ACM's XML collaboration,
// a separate licence, and door commands are in the REST API guide, which
// Avigilon gives to integration partners. Both wait for that guide, so
// the server never sends a guessed command that opens a real door.
type acm struct {
	h *httpClient
}

type acmDoors struct {
	Doors []struct {
		DN   string `xml:"dn"`
		Name string `xml:"plasecName"`
	} `xml:"door"`
}

func (a *acm) doors(ctx context.Context) (acmDoors, error) {
	status, body, err := a.h.do(ctx, http.MethodGet, "/doors.xml", nil, http.Header{"Accept": {"application/xml"}}, "basic")
	if err != nil {
		return acmDoors{}, err
	}
	if status == http.StatusNotFound {
		return acmDoors{}, errors.New("ACM answered 404: check the address and that the appliance has the REST API licence")
	}
	if status != http.StatusOK {
		return acmDoors{}, fmt.Errorf("ACM answered HTTP %d", status)
	}
	var d acmDoors
	if err := xml.Unmarshal(body, &d); err != nil {
		return acmDoors{}, errors.New("ACM sent a door list the server cannot read; check the address points at the ACM appliance")
	}
	return d, nil
}

func (a *acm) Info(ctx context.Context) (string, error) {
	d, err := a.doors(ctx)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Avigilon ACM, %d doors (live events and door control need ACM's integration guide)", len(d.Doors)), nil
}

func (a *acm) Doors(ctx context.Context) ([]store.SystemDoor, error) {
	d, err := a.doors(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]store.SystemDoor, 0, len(d.Doors))
	for _, x := range d.Doors {
		if x.DN != "" {
			out = append(out, store.SystemDoor{ExternalID: x.DN, Name: x.Name})
		}
	}
	return out, nil
}

// Events waits: ACM's REST API has no event feed.
func (a *acm) Events(ctx context.Context, _ time.Time, emit func(Event)) error {
	<-ctx.Done()
	return nil
}

func (a *acm) Open(context.Context, string) error { return ErrCannotOpen }

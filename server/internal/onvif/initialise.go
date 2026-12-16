package onvif

import (
	"context"
	"errors"
	"fmt"
)

// ErrHasUsers means a device asked to take its first user already has
// users: it is not factory-new, so it must be added with one of their
// logins.
var ErrHasUsers = errors.New("the device already has users")

// UserRefusedError is a device's refusal of the first user it was asked
// to take: it answered, but wants another name or password. Code is the
// ONVIF fault code, such as "PasswordTooWeak", and Reason the device's
// own words.
type UserRefusedError struct {
	Code   string
	Reason string
}

func (e *UserRefusedError) Error() string {
	return fmt.Sprintf("the device refused the user (%s): %s", e.Code, e.Reason)
}

// SetFirstUser gives a factory-new device its first user, an
// administrator. ONVIF devices out of the box (or after a factory reset)
// have no users, and until they have one they take CreateUsers without
// signing in; after that they refuse it without an administrator's
// login, which is reported as ErrHasUsers.
//
// Some devices with users have signing in turned off and would take
// CreateUsers from anyone, so the device is first asked for its users
// without signing in. It goes on only when the device has none, or
// wants a login to say: a device that lists users is not new
// (ErrHasUsers). A device that refuses the user itself, for example as
// its password is too weak, answers a *UserRefusedError.
//
// The login goes in the request as the device has none to protect it
// with yet: over HTTPS when the device URL is https, else in plain text
// on the local network, as with any camera's own set-up page.
func (c *Client) SetFirstUser(ctx context.Context, username, password string) error {
	if c.Username != "" {
		return errors.New("SetFirstUser needs a client without a login")
	}
	n, err := c.anonymousUsers(ctx)
	switch {
	case err == nil && n > 0:
		return ErrHasUsers
	case err != nil && !isRefusal(err):
		return err
	}
	var r struct{}
	req := `<tds:CreateUsers><tds:User><tt:Username>` + xmlEscape(username) + `</tt:Username><tt:Password>` +
		xmlEscape(password) + `</tt:Password><tt:UserLevel>Administrator</tt:UserLevel></tds:User></tds:CreateUsers>`
	err = c.call(ctx, c.DeviceURL, false, req, &r)
	var fault *FaultError
	switch {
	case isRefusal(err):
		return ErrHasUsers
	case errors.As(err, &fault):
		return &UserRefusedError{Code: fault.Code, Reason: fault.Reason}
	case err != nil:
		return err
	}
	c.Username, c.Password = username, password
	return nil
}

// anonymousUsers asks the device, without signing in, how many users it
// has.
func (c *Client) anonymousUsers(ctx context.Context) (int, error) {
	var users struct {
		Body struct {
			Resp struct {
				User []struct {
					Username string `xml:"Username"`
				} `xml:"User"`
			} `xml:"GetUsersResponse"`
		} `xml:"Body"`
	}
	if err := c.call(ctx, c.DeviceURL, false, `<tds:GetUsers/>`, &users); err != nil {
		return 0, err
	}
	return len(users.Body.Resp.User), nil
}

// isRefusal reports whether a device refused a request for want of a
// login.
func isRefusal(err error) bool {
	var fault *FaultError
	return errors.Is(err, ErrUnauthorized) || errors.As(err, &fault) && (fault.Status == 401 || fault.Status == 403)
}

package onvif

import (
	"context"
	"errors"
	"strings"
)

// NetworkInterface is one of a camera's network ports.
type NetworkInterface struct {
	Name string `json:"name"`
	MAC  string `json:"mac"`
	IPv4 string `json:"ipv4"`
	DHCP bool   `json:"dhcp"`
}

// NetworkInterfaces returns the camera's network ports with their MAC and
// IPv4 addresses.
func (c *Client) NetworkInterfaces(ctx context.Context) ([]NetworkInterface, error) {
	var r struct {
		Body struct {
			Resp struct {
				List []struct {
					Info struct {
						Name string `xml:"Name"`
						MAC  string `xml:"HwAddress"`
					} `xml:"Info"`
					IPv4 struct {
						Config struct {
							Manual struct {
								Address string `xml:"Address"`
							} `xml:"Manual"`
							FromDHCP struct {
								Address string `xml:"Address"`
							} `xml:"FromDHCP"`
							DHCP string `xml:"DHCP"`
						} `xml:"Config"`
					} `xml:"IPv4"`
				} `xml:"NetworkInterfaces"`
			} `xml:"GetNetworkInterfacesResponse"`
		} `xml:"Body"`
	}
	if err := c.call(ctx, c.DeviceURL, true, `<tds:GetNetworkInterfaces/>`, &r); err != nil {
		return nil, err
	}
	out := []NetworkInterface{}
	for _, n := range r.Body.Resp.List {
		ip := n.IPv4.Config.FromDHCP.Address
		dhcp := strings.EqualFold(strings.TrimSpace(n.IPv4.Config.DHCP), "true")
		if !dhcp || ip == "" {
			if m := n.IPv4.Config.Manual.Address; m != "" {
				ip = m
			}
		}
		out = append(out, NetworkInterface{
			Name: strings.TrimSpace(n.Info.Name),
			MAC:  strings.ToUpper(strings.TrimSpace(n.Info.MAC)),
			IPv4: strings.TrimSpace(ip),
			DHCP: dhcp,
		})
	}
	return out, nil
}

// Reboot restarts the camera.
func (c *Client) Reboot(ctx context.Context) error {
	var r struct{}
	return c.call(ctx, c.DeviceURL, true, `<tds:SystemReboot/>`, &r)
}

// ErrNoSuchUser means the camera has no user with the name we sign in as.
var ErrNoSuchUser = errors.New("the camera has no user with that name")

// SetPassword changes the password of the user we sign in as, keeping its
// user level. On success the client uses the new password.
func (c *Client) SetPassword(ctx context.Context, password string) error {
	var users struct {
		Body struct {
			Resp struct {
				User []struct {
					Username  string `xml:"Username"`
					UserLevel string `xml:"UserLevel"`
				} `xml:"User"`
			} `xml:"GetUsersResponse"`
		} `xml:"Body"`
	}
	if err := c.call(ctx, c.DeviceURL, true, `<tds:GetUsers/>`, &users); err != nil {
		return err
	}
	level := ""
	for _, u := range users.Body.Resp.User {
		if u.Username == c.Username {
			level = strings.TrimSpace(u.UserLevel)
		}
	}
	if level == "" {
		return ErrNoSuchUser
	}
	var r struct{}
	req := `<tds:SetUser><tds:User><tt:Username>` + xmlEscape(c.Username) + `</tt:Username><tt:Password>` +
		xmlEscape(password) + `</tt:Password><tt:UserLevel>` + xmlEscape(level) + `</tt:UserLevel></tds:User></tds:SetUser>`
	if err := c.call(ctx, c.DeviceURL, true, req, &r); err != nil {
		return err
	}
	c.Password = password
	return nil
}

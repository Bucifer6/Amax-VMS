package main

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Bucifer6/amax-vms/server/internal/store"
)

// A forgotten password is reset at the server computer itself, by an
// administrator of that computer: "amaxvms reset-password" in a command
// prompt run as administrator, or the Admin Tool. Nothing on the network
// can do it, and whoever can do it can already read the data folder.

// errNoDatabase means the data folder has no server database, so there
// is nothing to reset; opening it would make an empty one.
var errNoDatabase = errors.New("there is no Amax VMS database in this data folder")

// openExisting opens the server's database, without creating one.
func openExisting(dataDir string) (*store.Store, error) {
	if _, err := os.Stat(filepath.Join(dataDir, "amaxvms.db")); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w (%s)", errNoDatabase, dataDir)
		}
		return nil, err
	}
	return store.Open(dataDir)
}

// accountInfo is a user, as the password reset lists them.
type accountInfo struct {
	Username  string `json:"username"`
	Role      string `json:"role"`
	Disabled  bool   `json:"disabled"`
	TwoFactor bool   `json:"two_factor"`
}

func listAccounts(ctx context.Context, dataDir string) ([]accountInfo, error) {
	db, err := openExisting(dataDir)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	users, err := db.Users(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]accountInfo, 0, len(users))
	for _, u := range users {
		out = append(out, accountInfo{u.Username, string(u.Role), u.Disabled, u.TwoFactor})
	}
	return out, nil
}

// resetAccount gives a user a new random password and returns it.
// own gives files the reset may have made to the service's account.
func resetAccount(ctx context.Context, dataDir, username string, keepTwoFactor bool, own func(string) error) (string, store.User, error) {
	db, err := openExisting(dataDir)
	if err != nil {
		return "", store.User{}, err
	}
	password := newPassword()
	u, err := db.ResetPassword(ctx, username, password, keepTwoFactor)
	db.Close()
	// The database's journal files may be new and belong to the
	// administrator; the server must still be able to write them.
	if own != nil {
		for _, name := range []string{"amaxvms.db", "amaxvms.db-wal", "amaxvms.db-shm"} {
			if p := filepath.Join(dataDir, name); fileExists(p) {
				_ = own(p)
			}
		}
	}
	if err != nil {
		return "", store.User{}, err
	}
	return password, u, nil
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// newPassword makes a password that is easy to read out and type:
// three groups of four letters and digits that can't be mistaken for
// one another, about 69 bits.
func newPassword() string {
	const chars = "abcdefghjkmnpqrstuvwxyz23456789"
	b := make([]byte, 12)
	rand.Read(b)
	var sb strings.Builder
	for i, c := range b {
		if i > 0 && i%4 == 0 {
			sb.WriteByte('-')
		}
		sb.WriteByte(chars[int(c)%len(chars)])
	}
	return sb.String()
}

// serviceDataDir is the data folder of the installed service, else the
// default one.
func serviceDataDir() string {
	if exe, args, err := (systemService{}).Definition(); err == nil {
		return parseServiceArgs(exe, args).DataDir
	}
	return defaultServiceDataDir()
}

// resetPassword is "amaxvms reset-password [username]".
func resetPassword(args []string) error {
	fs := flag.NewFlagSet("reset-password", flag.ExitOnError)
	data := fs.String("data", "", "data directory (default: the installed server's)")
	keep := fs.Bool("keep-2fa", false, "keep the account's two-factor sign-in (by default it is turned off, in case the authenticator was lost too)")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: amaxvms reset-password [-data folder] [-keep-2fa] [username]")
		fmt.Fprintln(fs.Output(), "Gives an account a new password, for an administrator at the server computer who can't sign in.")
		fs.PrintDefaults()
	}
	fs.Parse(args)
	dir := *data
	if dir == "" {
		dir = serviceDataDir()
	}
	ctx := context.Background()
	accounts, err := listAccounts(ctx, dir)
	if errors.Is(err, os.ErrPermission) {
		return errors.New("permission denied: resetting a password needs an administrator of this computer; run it with sudo, or on Windows from a command prompt opened with Run as administrator")
	}
	if err != nil {
		return err
	}
	if len(accounts) == 0 {
		fmt.Println("The server has no accounts yet: open the Amax VMS app on this computer to make the first one.")
		return nil
	}
	username := fs.Arg(0)
	if username == "" {
		var admins []string
		for _, a := range accounts {
			if a.Role == string(store.RoleAdmin) {
				admins = append(admins, a.Username)
			}
		}
		if len(admins) != 1 {
			fmt.Println("Which account? The accounts on this server are:")
			for _, a := range accounts {
				fmt.Printf("  %-24s %s\n", a.Username, a.Role)
			}
			fmt.Println("Run it again with the username, for example: amaxvms reset-password", accounts[0].Username)
			return nil
		}
		username = admins[0]
	}
	var own func(string) error
	if st, err := (systemService{}).State(); err == nil && st.Installed {
		own = systemService{}.Own
	}
	password, u, err := resetAccount(ctx, dir, username, *keep, own)
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("there is no account called %q", username)
	}
	if err != nil {
		return err
	}
	fmt.Printf("The password of %s (%s) is now:\n\n    %s\n\n", u.Username, u.Role, password)
	fmt.Println("Sign in with it in the Amax VMS app, then choose a new one: account menu (top right) > Change my password.")
	if !*keep {
		fmt.Println("Two-factor sign-in is off for this account; turn it on again in the app if you use it.")
	}
	fmt.Println("If the app says there were too many failed sign-ins, restart the server (amaxvms service restart) or wait 15 minutes.")
	return nil
}

package device

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// The states an app can have for one user.
const (
	Enabled     = "enabled"
	Disabled    = "disabled"
	Uninstalled = "uninstalled"
)

// States lists the states an app can have for one user.
var States = []string{Enabled, Disabled, Uninstalled}

// ErrNotOnDevice is the error for an app that no user of the device has.
var ErrNotOnDevice = errors.New("no user of the device has this app")

// PackageName matches Android package names, such as com.tailscale.ipn.
var PackageName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$`)

// AppState returns an app's state for one user. An app that the user lacks but another user has,
// or that the device keeps the data of, is uninstalled for that user.
func AppState(ctx context.Context, sh Shell, pkg string, user int64) (string, error) {
	installed, err := listed(ctx, sh, pkg, "--user", id(user))
	if err != nil {
		return "", err
	}
	if installed {
		disabled, err := listed(ctx, sh, pkg, "-d", "--user", id(user))
		if err != nil {
			return "", err
		}
		if disabled {
			return Disabled, nil
		}
		return Enabled, nil
	}
	all, err := users(ctx, sh)
	if err != nil {
		return "", err
	}
	for _, u := range all {
		known, err := listed(ctx, sh, pkg, "-u", "--user", id(u))
		if err != nil {
			return "", err
		}
		if known {
			return Uninstalled, nil
		}
	}
	return "", ErrNotOnDevice
}

// SetAppState gives an app a state for one user and checks that the device took it. It refuses to
// uninstall a downloaded app for the last user that has it, which would delete it from the device.
func SetAppState(ctx context.Context, sh Shell, pkg string, user int64, state string) error {
	current, err := AppState(ctx, sh, pkg, user)
	if err != nil {
		return err
	}
	if current == state {
		return nil
	}
	switch state {
	case Enabled, Disabled:
		if current == Uninstalled {
			if _, err := sh.Run(ctx, "pm", "install-existing", "--user", id(user), pkg); err != nil {
				return err
			}
		}
		command := "enable"
		if state == Disabled {
			command = "disable-user"
		}
		if _, err := sh.Run(ctx, "pm", command, "--user", id(user), pkg); err != nil {
			return err
		}
	case Uninstalled:
		if err := checkNotLast(ctx, sh, pkg, user); err != nil {
			return err
		}
		// -k keeps the user's data, so the app can come back with it.
		if _, err := sh.Run(ctx, "pm", "uninstall", "-k", "--user", id(user), pkg); err != nil {
			return err
		}
	default:
		return fmt.Errorf("%q is none of %s", state, strings.Join(States, ", "))
	}
	got, err := AppState(ctx, sh, pkg, user)
	if err != nil {
		return err
	}
	if got != state {
		return fmt.Errorf("%s is %s for user %d after the change, not %s", pkg, got, user, state)
	}
	return nil
}

// checkNotLast fails if uninstalling an app for this user would delete it from the device: when it
// came with the system, its files stay.
func checkNotLast(ctx context.Context, sh Shell, pkg string, user int64) error {
	system, err := listed(ctx, sh, pkg, "-s", "--user", id(user))
	if err != nil {
		return err
	}
	if system {
		return nil
	}
	all, err := users(ctx, sh)
	if err != nil {
		return err
	}
	for _, u := range all {
		if u == user {
			continue
		}
		installed, err := listed(ctx, sh, pkg, "--user", id(u))
		if err != nil {
			return err
		}
		if installed {
			return nil
		}
	}
	return fmt.Errorf("user %d is the last user with %s: uninstalling it would delete it from the device", user, pkg)
}

// listed says whether `pm list packages` with these flags lists the package. pm takes the name as
// a filter that matches part of a name, so each line is compared in full.
func listed(ctx context.Context, sh Shell, pkg string, flags ...string) (bool, error) {
	args := append(append([]string{"pm", "list", "packages"}, flags...), pkg)
	out, err := sh.Run(ctx, args...)
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == "package:"+pkg {
			return true, nil
		}
	}
	return false, nil
}

var userLine = regexp.MustCompile(`UserInfo\{(\d+):`)

// users returns the ids of the device's users.
func users(ctx context.Context, sh Shell) ([]int64, error) {
	out, err := sh.Run(ctx, "pm", "list", "users")
	if err != nil {
		return nil, err
	}
	var ids []int64
	for _, match := range userLine.FindAllStringSubmatch(out, -1) {
		u, err := strconv.ParseInt(match[1], 10, 64)
		if err != nil {
			return nil, err
		}
		ids = append(ids, u)
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("pm list users printed no users: %s", strings.TrimSpace(out))
	}
	return ids, nil
}

func id(user int64) string {
	return strconv.FormatInt(user, 10)
}

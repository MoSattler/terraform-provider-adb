package device

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// The states that an app can be declared to have for one user.
const (
	Enabled     = "enabled"
	Disabled    = "disabled"
	Uninstalled = "uninstalled"
)

// Default is the state of an app whose enabled setting is Android's default, the app's own.
// The provider keeps it as the state to put back, and never declares it.
const Default = "default"

// States lists the states that an app can be declared to have.
var States = []string{Enabled, Disabled, Uninstalled}

// ErrNotOnDevice is the error for an app that the device doesn't know.
var ErrNotOnDevice = errors.New("the device doesn't have this app")

// ErrNoUser is the error for a user that the device doesn't have.
var ErrNoUser = errors.New("the device has no such user")

// PackageName matches Android package names, such as com.tailscale.ipn.
var PackageName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$`)

// Android's enabled settings for an app, PackageManager.COMPONENT_ENABLED_STATE_*. The shell can
// set only the default, enabled and disabled by the user.
const (
	settingDefault      = 0
	settingEnabled      = 1
	settingDisabledUser = 3
)

// changing makes app changes one at a time. OpenTofu applies resources in parallel, and the check
// that keeps an app's last copy must hold until its change is made.
var changing sync.Mutex

// AppState returns an app's state for one user: enabled, disabled or uninstalled. A hidden app is
// uninstalled for the user, who can't see it.
func AppState(ctx context.Context, sh Shell, pkg string, user int64) (string, error) {
	u, _, err := readUser(ctx, sh, pkg, user)
	if err != nil {
		return "", err
	}
	switch {
	case !u.installed || u.hidden:
		return Uninstalled, nil
	case u.setting == settingEnabled:
		return Enabled, nil
	case u.setting != settingDefault:
		return Disabled, nil
	}
	// The app's own default can be off: pm lists the apps that are off.
	disabled, err := listed(ctx, sh, pkg, "-d", "--user", id(user))
	if err != nil {
		return "", err
	}
	if disabled {
		return Disabled, nil
	}
	return Enabled, nil
}

// PriorState returns an app's exact state for one user, the one to put back later: default,
// enabled, disabled or uninstalled. It fails for a state that only Android sets, because the
// shell can't put it back: hidden, disabled by Android, or disabled until used.
func PriorState(ctx context.Context, sh Shell, pkg string, user int64) (string, error) {
	u, _, err := readUser(ctx, sh, pkg, user)
	if err != nil {
		return "", err
	}
	switch {
	case !u.installed:
		return Uninstalled, nil
	case u.hidden:
		return "", fmt.Errorf("%s is hidden for user %d, which the shell can't put back", pkg, user)
	case u.setting == settingDefault:
		return Default, nil
	case u.setting == settingEnabled:
		return Enabled, nil
	case u.setting == settingDisabledUser:
		return Disabled, nil
	}
	return "", fmt.Errorf("Android itself has turned %s off for user %d, which the shell can't put back", pkg, user)
}

// SetAppState gives an app a state for one user, one of States or Default, and checks that the
// device took it. It refuses to uninstall a downloaded app for the last user that has it, which
// would delete it from the device.
func SetAppState(ctx context.Context, sh Shell, pkg string, user int64, state string) error {
	changing.Lock()
	defer changing.Unlock()
	return setAppState(ctx, sh, pkg, user, state)
}

// setAppState is SetAppState, for a caller that holds changing.
func setAppState(ctx context.Context, sh Shell, pkg string, user int64, state string) error {
	command, ok := map[string]string{
		Enabled:     "enable",
		Disabled:    "disable-user",
		Default:     "default-state",
		Uninstalled: "uninstall",
	}[state]
	if !ok {
		return fmt.Errorf("%q is none of %s, %s", state, strings.Join(States, ", "), Default)
	}

	if done, err := has(ctx, sh, pkg, user, state); err != nil || done {
		return err
	}
	u, a, err := readUser(ctx, sh, pkg, user)
	if err != nil {
		return err
	}
	if state == Uninstalled {
		if err := a.checkNotLast(pkg, user); err != nil {
			return err
		}
		// -k keeps the app's data folders. Android still drops the app's keys, permission grants
		// and default-app choices for the user.
		if _, err := sh.Run(ctx, "pm", "uninstall", "-k", "--user", id(user), pkg); err != nil {
			return err
		}
	} else {
		// Installing an app that the device has for another user also unhides it.
		if !u.installed || u.hidden {
			if _, err := sh.Run(ctx, "pm", "install-existing", "--user", id(user), pkg); err != nil {
				return err
			}
		}
		if _, err := sh.Run(ctx, "pm", command, "--user", id(user), pkg); err != nil {
			return err
		}
	}
	// pm can report success for a change it didn't make.
	done, err := has(ctx, sh, pkg, user, state)
	if err != nil {
		return err
	}
	if !done {
		return fmt.Errorf("%s is not %s for user %d after the change", pkg, state, user)
	}
	return nil
}

// has says whether an app has a state for one user. For Default, it says whether the app's
// enabled setting is exactly the default.
func has(ctx context.Context, sh Shell, pkg string, user int64, state string) (bool, error) {
	if state != Default {
		current, err := AppState(ctx, sh, pkg, user)
		return current == state, err
	}
	u, _, err := readUser(ctx, sh, pkg, user)
	return u.installed && !u.hidden && u.setting == settingDefault, err
}

// app is what `dumpsys package` prints of an app: whether it came with the system, the folder of
// its APK, and its state for each user of the device.
type app struct {
	system   bool
	codePath string
	users    map[int64]appUser
}

type appUser struct {
	installed, hidden bool
	setting           int
}

// checkNotLast fails if uninstalling an app for this user would delete it from the device. An app
// that came with the system keeps its files.
func (a app) checkNotLast(pkg string, user int64) error {
	if a.system {
		return nil
	}
	for other, u := range a.users {
		if other != user && u.installed {
			return nil
		}
	}
	return fmt.Errorf("user %d is the last user with %s: uninstalling it would delete it from the device", user, pkg)
}

// readUser reads an app, and its state for one user of the device.
func readUser(ctx context.Context, sh Shell, pkg string, user int64) (appUser, app, error) {
	a, err := readApp(ctx, sh, pkg)
	if err != nil {
		return appUser{}, app{}, err
	}
	u, ok := a.users[user]
	if !ok {
		return appUser{}, app{}, fmt.Errorf("user %d: %w", user, ErrNoUser)
	}
	return u, a, nil
}

var (
	userLine  = regexp.MustCompile(`^    User (\d+): (.*)$`)
	userField = regexp.MustCompile(`\b(installed|hidden|enabled)=(\S+)`)
)

// readApp reads an app from `dumpsys package`. Its block is the one in the section "Packages:":
// an updated system app has a second block, for the version it replaced, under "Hidden system
// packages:". The block lists every user of the device, also those without the app.
func readApp(ctx context.Context, sh Shell, pkg string) (app, error) {
	out, err := sh.Run(ctx, "dumpsys", "package", pkg)
	if err != nil {
		return app{}, err
	}
	a := app{users: map[int64]appUser{}}
	var section string
	var inBlock, found bool
	for _, line := range strings.Split(out, "\n") {
		switch {
		case line != "" && !strings.HasPrefix(line, " "):
			section, inBlock = line, false
		case strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "   "):
			inBlock = section == "Packages:" && strings.HasPrefix(line, "  Package ["+pkg+"] ")
			found = found || inBlock
		case !inBlock:
		case strings.HasPrefix(line, "    pkgFlags=["):
			a.system = strings.Contains(line, " SYSTEM ")
		case strings.HasPrefix(line, "    codePath="):
			a.codePath = strings.TrimPrefix(line, "    codePath=")
		default:
			match := userLine.FindStringSubmatch(line)
			if match == nil {
				continue
			}
			user, _ := strconv.ParseInt(match[1], 10, 64)
			var u appUser
			for _, field := range userField.FindAllStringSubmatch(match[2], -1) {
				switch field[1] {
				case "installed":
					u.installed = field[2] == "true"
				case "hidden":
					u.hidden = field[2] == "true"
				case "enabled":
					if u.setting, err = strconv.Atoi(field[2]); err != nil {
						return app{}, fmt.Errorf("dumpsys package %s, user %d: %w", pkg, user, err)
					}
				}
			}
			a.users[user] = u
		}
	}
	if !found {
		return app{}, fmt.Errorf("%s: %w", pkg, ErrNotOnDevice)
	}
	if len(a.users) == 0 {
		return app{}, fmt.Errorf("dumpsys package %s printed no users", pkg)
	}
	return a, nil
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

func id(user int64) string {
	return strconv.FormatInt(user, 10)
}

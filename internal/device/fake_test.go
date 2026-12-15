package device

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// fake is a device that answers the pm and settings commands that Androidix runs, the way
// Android 11 answers them.
type fake struct {
	users    []int64
	apps     map[string]*app
	settings map[string]string // "namespace user key" to value
	ignore   bool              // take no change, as a device that refuses one quietly
	ran      []string
}

type app struct {
	system    bool
	installed map[int64]bool
	disabled  map[int64]bool
}

func newFake(users ...int64) *fake {
	return &fake{users: users, apps: map[string]*app{}, settings: map[string]string{}}
}

func (f *fake) install(pkg string, system bool, users ...int64) *app {
	a := &app{system: system, installed: map[int64]bool{}, disabled: map[int64]bool{}}
	for _, u := range users {
		a.installed[u] = true
	}
	f.apps[pkg] = a
	return a
}

func (f *fake) Run(_ context.Context, args ...string) (string, error) {
	f.ran = append(f.ran, strings.Join(args, " "))
	switch {
	case len(args) >= 3 && args[0] == "pm" && args[1] == "list" && args[2] == "users":
		var b strings.Builder
		b.WriteString("Users:\n")
		for _, u := range f.users {
			fmt.Fprintf(&b, "\tUserInfo{%d:User %d:c13} running\n", u, u)
		}
		return b.String(), nil
	case len(args) >= 3 && args[0] == "pm" && args[1] == "list" && args[2] == "packages":
		return f.list(args[3:])
	case len(args) == 5 && args[0] == "pm" && args[2] == "--user":
		return f.change(args[1], args[4], args[3])
	case len(args) == 6 && args[0] == "pm" && args[1] == "uninstall" && args[2] == "-k":
		return f.change("uninstall", args[5], args[4])
	case len(args) >= 5 && args[0] == "settings" && args[1] == "--user":
		return f.setting(args[2], args[3], args[4:])
	}
	return "", fmt.Errorf("fake: unknown command %q", strings.Join(args, " "))
}

func (f *fake) list(args []string) (string, error) {
	var user int64
	var disabled, uninstalled, system bool
	filter := args[len(args)-1]
	for i := 0; i < len(args)-1; i++ {
		switch args[i] {
		case "-d":
			disabled = true
		case "-u":
			uninstalled = true
		case "-s":
			system = true
		case "--user":
			i++
			user, _ = strconv.ParseInt(args[i], 10, 64)
		}
	}
	var names []string
	for pkg, a := range f.apps {
		// -u lists an app for a user who once had it, as Android 11 does.
		listed := a.installed[user] || uninstalled && hasKey(a.installed, user)
		if strings.Contains(pkg, filter) && listed && (!disabled || a.disabled[user]) && (!system || a.system) {
			names = append(names, "package:"+pkg)
		}
	}
	slices.Sort(names)
	return strings.Join(names, "\n") + "\n", nil
}

func (f *fake) change(command, pkg, userArg string) (string, error) {
	user, _ := strconv.ParseInt(userArg, 10, 64)
	a, ok := f.apps[pkg]
	if !ok {
		return "", fmt.Errorf("fake: no app %s", pkg)
	}
	if f.ignore {
		return "", nil
	}
	switch command {
	case "install-existing":
		a.installed[user] = true
	case "enable":
		a.disabled[user] = false
	case "disable-user":
		a.disabled[user] = true
	case "uninstall":
		a.installed[user] = false
	default:
		return "", fmt.Errorf("fake: unknown pm command %s", command)
	}
	return "Success\n", nil
}

func (f *fake) setting(user, command string, args []string) (string, error) {
	key := args[0] + " " + user + " " + args[1]
	switch command {
	case "get":
		if v, ok := f.settings[key]; ok {
			return v + "\n", nil
		}
		return Unset + "\n", nil
	case "put":
		if !f.ignore {
			f.settings[key] = args[2]
		}
		return "", nil
	case "delete":
		if !f.ignore {
			delete(f.settings, key)
		}
		return "Deleted 1 rows\n", nil
	}
	return "", fmt.Errorf("fake: unknown settings command %s", command)
}

func hasKey(m map[int64]bool, k int64) bool {
	_, ok := m[k]
	return ok
}

package device

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// fake is a device that answers the dumpsys, pm, settings and cmd wifi commands that the provider
// runs, the way Android 11 answers them.
type fake struct {
	mu       sync.Mutex
	users    []int64
	apps     map[string]*fakeApp
	settings map[string]string // "namespace user key" to value
	apks     map[string]string // an APK file's SHA-256 to the app that it is of
	networks []fakeNetwork     // the saved Wi-Fi networks
	lastID   int
	ignore   bool // take no change, as a device that refuses one quietly
}

type fakeNetwork struct {
	id                       int
	ssid, security, password string
}

type fakeApp struct {
	system      bool
	offByItself bool // the manifest turns the app off by default
	installed   map[int64]bool
	hidden      map[int64]bool
	setting     map[int64]int
	apk         string // the SHA-256 of the APK that the device holds of the app
}

func newFake(users ...int64) *fake {
	return &fake{users: users, apps: map[string]*fakeApp{}, settings: map[string]string{}, apks: map[string]string{}}
}

func (f *fake) install(pkg string, system bool, users ...int64) *fakeApp {
	a := &fakeApp{system: system, installed: map[int64]bool{}, hidden: map[int64]bool{}, setting: map[int64]int{},
		apk: fmt.Sprintf("%x", sha256.Sum256([]byte(pkg)))}
	for _, u := range users {
		a.installed[u] = true
	}
	f.apps[pkg] = a
	return a
}

func (a *fakeApp) off(user int64) bool {
	s := a.setting[user]
	return s == 2 || s == 3 || s == 4 || s == settingDefault && a.offByItself
}

func (f *fake) Run(_ context.Context, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case len(args) == 3 && args[0] == "dumpsys" && args[1] == "package":
		return f.dumpsys(args[2]), nil
	case len(args) >= 3 && args[0] == "pm" && args[1] == "list" && args[2] == "packages":
		return f.list(args[3:])
	case len(args) == 5 && args[0] == "pm" && args[1] == "path" && args[2] == "--user":
		return f.path(args[4], args[3])
	case len(args) == 5 && args[0] == "pm" && args[2] == "--user":
		return f.change(args[1], args[4], args[3])
	case len(args) == 6 && args[0] == "pm" && args[1] == "uninstall" && args[2] == "-k":
		return f.change("uninstall", args[5], args[4])
	case len(args) >= 5 && args[0] == "settings" && args[1] == "--user":
		return f.setting(args[2], args[3], args[4:])
	case len(args) == 2 && args[0] == "sha256sum":
		return f.sha256sum(args[1])
	case len(args) == 3 && args[0] == "pm" && args[1] == "uninstall":
		return f.remove(args[2])
	case len(args) == 3 && args[0] == "cmd" && args[1] == "wifi" && args[2] == "list-networks":
		return f.listNetworks(), nil
	case len(args) == 4 && args[0] == "cmd" && args[1] == "wifi" && args[2] == "forget-network":
		return f.forgetNetwork(args[3])
	}
	return "", fmt.Errorf("fake: unknown command %q", strings.Join(args, " "))
}

// RunInput answers the script that saves a Wi-Fi network, as cmd wifi add-network does.
func (f *fake) RunInput(_ context.Context, input string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(args) != 6 || args[0] != "sh" || args[1] != "-c" || args[2] != saveScript {
		return "", fmt.Errorf("fake: unknown command %q", strings.Join(args, " "))
	}
	ssid, security := args[4], args[5]
	password, _, _ := strings.Cut(input, "\n")
	switch {
	case !slices.Contains(WifiSecurities, security):
		return "", fmt.Errorf("Invalid args for add-network: java.lang.IllegalArgumentException: Unknown network type %s", security)
	case (security == "wpa2" || security == "wpa3") && password == "":
		return "", fmt.Errorf(`Invalid args for add-network: java.lang.IllegalArgumentException: Argument expected after "%s"`, security)
	case (security == "wpa2" || security == "wpa3") && !WifiPassword.MatchString(password):
		return "Save failed\n", nil
	}
	if f.ignore {
		return "Save successful\n", nil
	}
	if i := slices.IndexFunc(f.networks, func(n fakeNetwork) bool { return n.ssid == ssid && n.security == security }); i >= 0 {
		f.networks[i].password = password
	} else {
		f.lastID++
		f.networks = append(f.networks, fakeNetwork{f.lastID, ssid, security, password})
	}
	return "Save successful\n", nil
}

func (f *fake) listNetworks() string {
	if len(f.networks) == 0 {
		return "No networks\n"
	}
	var b strings.Builder
	b.WriteString("Network Id      SSID                         Security type\n")
	for _, n := range f.networks {
		fmt.Fprintf(&b, "%-12d %-32s %-4s\n", n.id, n.ssid, n.security)
	}
	return b.String()
}

func (f *fake) forgetNetwork(idArg string) (string, error) {
	id, err := strconv.Atoi(idArg)
	if err != nil {
		return "", fmt.Errorf("Invalid args for forget-network: java.lang.NumberFormatException: For input string: %q", idArg)
	}
	i := slices.IndexFunc(f.networks, func(n fakeNetwork) bool { return n.id == id })
	if i < 0 {
		return "Forget failed\n", nil
	}
	if !f.ignore {
		f.networks = slices.Delete(f.networks, i, i+1)
	}
	return "Forget successful\n", nil
}

// dumpsys prints what Android prints of an app, with the sections around it.
func (f *fake) dumpsys(pkg string) string {
	var b strings.Builder
	b.WriteString("Key Set Manager:\n  [" + pkg + "]\n      Signing KeySets: 1\n\nPackages:\n")
	if a, ok := f.apps[pkg]; ok {
		flags := "HAS_CODE ALLOW_CLEAR_USER_DATA"
		if a.system {
			flags = "SYSTEM " + flags
		}
		fmt.Fprintf(&b, "  Package [%s] (9ad5fee):\n    userId=10101\n    pkgFlags=[ %s ]\n", pkg, flags)
		for _, u := range f.users {
			fmt.Fprintf(&b, "    User %d: ceDataInode=711 installed=%v hidden=%v suspended=false distractionFlags=0 stopped=false notLaunched=false enabled=%d instant=false virtual=false\n",
				u, a.installed[u], a.hidden[u], a.setting[u])
			b.WriteString("      gids=[3003]\n")
		}
		// An updated system app's earlier version, which says nothing of the current one.
		fmt.Fprintf(&b, "\nHidden system packages:\n  Package [%s] (841c325):\n    pkgFlags=[ SYSTEM HAS_CODE ]\n", pkg)
		for _, u := range f.users {
			fmt.Fprintf(&b, "    User %d: ceDataInode=0 installed=true hidden=false suspended=false enabled=0\n", u)
		}
	}
	b.WriteString("\nQueries:\n  system apps queryable: false\n")
	for _, u := range f.users {
		fmt.Fprintf(&b, "    User %d:\n", u)
	}
	return b.String()
}

func (f *fake) list(args []string) (string, error) {
	var user int64
	var disabled bool
	filter := args[len(args)-1]
	for i := 0; i < len(args)-1; i++ {
		switch args[i] {
		case "-d":
			disabled = true
		case "--user":
			i++
			user, _ = strconv.ParseInt(args[i], 10, 64)
		default:
			return "", fmt.Errorf("fake: unknown flag %s", args[i])
		}
	}
	var names []string
	for pkg, a := range f.apps {
		if strings.Contains(pkg, filter) && a.installed[user] && !a.hidden[user] && (!disabled || a.off(user)) {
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
		return "Success\n", nil
	}
	set := func(setting int) (string, error) {
		// The shell may switch only between the default, enabled and disabled by the user.
		if s := a.setting[user]; s == 2 || s == 4 {
			return "", fmt.Errorf("Shell cannot change component state for %s to %d", pkg, setting)
		}
		a.setting[user] = setting
		return "", nil
	}
	switch command {
	case "install-existing":
		a.installed[user] = true
		a.hidden[user] = false
		return "Package " + pkg + " installed for user: " + userArg + "\n", nil
	case "enable":
		return set(settingEnabled)
	case "disable-user":
		return set(settingDisabledUser)
	case "default-state":
		return set(settingDefault)
	case "uninstall":
		a.installed[user] = false
		a.setting[user] = settingDefault
		return "Success\n", nil
	}
	return "", fmt.Errorf("fake: unknown pm command %s", command)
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

// apkPath is the file of an app's APK. Android names the folder of a downloaded app at random,
// and an app that came with the device keeps its APK under a name of its own.
func apkPath(pkg string, system bool) string {
	if system {
		return "/system/app/" + pkg + "/" + pkg + ".apk"
	}
	return "/data/app/~~5-K9xAu1js_b1NOfwn8zNA==/" + pkg + "-ptJOfU10z70ifW_7PqRicQ==/base.apk"
}

// path answers pm path, which knows an app only for a user who has it.
func (f *fake) path(pkg, userArg string) (string, error) {
	user, err := strconv.ParseInt(userArg, 10, 64)
	if err != nil {
		return "", err
	}
	a, ok := f.apps[pkg]
	if !ok || !a.installed[user] || a.hidden[user] {
		return "", fmt.Errorf("exit status 1")
	}
	return "package:" + apkPath(pkg, a.system) + "\n", nil
}

func (f *fake) sha256sum(file string) (string, error) {
	for pkg, a := range f.apps {
		if file == apkPath(pkg, a.system) {
			return a.apk + "  " + file + "\n", nil
		}
	}
	return "", fmt.Errorf("sha256sum: %s: No such file or directory", file)
}

func (f *fake) remove(pkg string) (string, error) {
	if _, ok := f.apps[pkg]; !ok {
		return "", fmt.Errorf("Failure [DELETE_FAILED_INTERNAL_ERROR]")
	}
	if !f.ignore {
		delete(f.apps, pkg)
	}
	return "Success\n", nil
}

// Install installs an APK file that the test has listed in apks, as adb install does: it refuses
// an APK of another app than pkg, and the app becomes installed and enabled for the user, while
// the other users keep their state.
func (f *fake) Install(_ context.Context, file, pkg string, user int64) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	sum := fmt.Sprintf("%x", sha256.Sum256(data))
	f.mu.Lock()
	defer f.mu.Unlock()
	of, ok := f.apks[sum]
	if !ok {
		return fmt.Errorf("adb: failed to install %s: Failure [INSTALL_PARSE_FAILED_NOT_APK]", file)
	}
	if of != pkg {
		return fmt.Errorf("adb: failed to install %s: Failure [INSTALL_FAILED_INVALID_APK: specified package %s inconsistent with %s]", file, pkg, of)
	}
	if f.ignore {
		return nil
	}
	a, ok := f.apps[pkg]
	if !ok {
		a = f.install(pkg, false)
	}
	a.apk = sum
	a.installed[user] = true
	a.setting[user] = settingDefault
	return nil
}

package device

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
)

var ctx = context.Background()

// The device's sh gets back each argument as it was given.
func TestQuoteAll(t *testing.T) {
	args := []string{"plain", "two words", "it's", `$HOME`, "`id`", `back\slash`, "line\nbreak", ""}
	out, err := exec.Command("sh", "-c", `printf '%s\0' `+quoteAll(args)).Output()
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	if !slices.Equal(got, args) {
		t.Errorf("sh got %q, want %q", got, args)
	}
}

func TestSetting(t *testing.T) {
	dev := newFake(0)
	if _, set, err := Setting(ctx, dev, "secure", 0, "always_on_vpn_app"); err != nil || set {
		t.Fatalf("a setting without a value: set %v, err %v", set, err)
	}
	if err := SetSetting(ctx, dev, "secure", 0, "always_on_vpn_app", "com.tailscale.ipn", true); err != nil {
		t.Fatal(err)
	}
	if value, set, _ := Setting(ctx, dev, "secure", 0, "always_on_vpn_app"); !set || value != "com.tailscale.ipn" {
		t.Errorf("after put: %q, set %v", value, set)
	}
	if err := SetSetting(ctx, dev, "secure", 0, "always_on_vpn_app", "", false); err != nil {
		t.Fatal(err)
	}
	if _, set, _ := Setting(ctx, dev, "secure", 0, "always_on_vpn_app"); set {
		t.Error("after delete the setting still has a value")
	}
}

func TestSetSettingFailsWhenTheDeviceDoesNotTakeIt(t *testing.T) {
	dev := newFake(0)
	dev.ignore = true
	if err := SetSetting(ctx, dev, "global", 0, "stay_on_while_plugged_in", "3", true); err == nil {
		t.Error("no error for a change that the device didn't take")
	}
}

func TestAppState(t *testing.T) {
	dev := newFake(0, 10)
	dev.install("com.example.tv", false, 0, 10).setting[10] = settingDisabledUser
	dev.install("com.example.tv.beta", false, 0)
	dev.install("com.example.player", false, 0)
	dev.install("com.android.inputmethod", true, 0).setting[0] = 4 // disabled until used
	dev.install("com.off.by.itself", true, 0).offByItself = true
	dev.install("com.hidden", true, 0, 10).hidden[10] = true

	for _, c := range []struct {
		pkg  string
		user int64
		want string
	}{
		{"com.example.tv", 0, Enabled},
		{"com.example.tv", 10, Disabled},
		{"com.example.player", 10, Uninstalled},
		{"com.android.inputmethod", 0, Disabled},
		{"com.off.by.itself", 0, Disabled},
		{"com.hidden", 10, Uninstalled},
	} {
		if got, err := AppState(ctx, dev, c.pkg, c.user); err != nil || got != c.want {
			t.Errorf("%s for user %d: %q, %v; want %q", c.pkg, c.user, got, err, c.want)
		}
	}
	// com.example.tv.beta begins with com.example.tv.bet but is another app.
	if _, err := AppState(ctx, dev, "com.example.tv.bet", 0); !errors.Is(err, ErrNotOnDevice) {
		t.Errorf("an app that isn't on the device: %v", err)
	}
	// pm reads -1 as every user and -2 as the current one.
	for _, user := range []int64{11, -1, -2} {
		if _, err := AppState(ctx, dev, "com.example.tv", user); !errors.Is(err, ErrNoUser) {
			t.Errorf("user %d, whom the device doesn't have: %v", user, err)
		}
	}
}

func TestPriorState(t *testing.T) {
	dev := newFake(0, 10)
	a := dev.install("com.example.tv", false, 0)
	a.setting[0] = settingEnabled
	dev.install("com.default", true, 0, 10).setting[10] = settingDisabledUser
	dev.install("com.android.inputmethod", true, 0).setting[0] = 4
	dev.install("com.disabled.by.android", true, 0).setting[0] = 2
	dev.install("com.hidden", true, 0).hidden[0] = true

	for _, c := range []struct {
		pkg  string
		user int64
		want string
	}{
		{"com.example.tv", 0, Enabled},
		{"com.example.tv", 10, Uninstalled},
		{"com.default", 0, Default},
		{"com.default", 10, Disabled},
	} {
		if got, err := PriorState(ctx, dev, c.pkg, c.user); err != nil || got != c.want {
			t.Errorf("%s for user %d: %q, %v; want %q", c.pkg, c.user, got, err, c.want)
		}
	}
	for _, pkg := range []string{"com.android.inputmethod", "com.disabled.by.android", "com.hidden"} {
		if _, err := PriorState(ctx, dev, pkg, 0); err == nil {
			t.Errorf("%s: no error for a state that the shell can't put back", pkg)
		}
	}
}

func TestSetAppState(t *testing.T) {
	dev := newFake(0, 10)
	dev.install("com.example.player", false, 0)
	dev.install("com.hidden", true, 0, 10).hidden[10] = true

	for _, state := range []string{Disabled, Enabled, Uninstalled, Default, Disabled, Uninstalled} {
		if err := SetAppState(ctx, dev, "com.example.player", 10, state); err != nil {
			t.Fatalf("to %s: %v", state, err)
		}
		if got := dev.apps["com.example.player"]; state == Default && got.setting[10] != settingDefault {
			t.Fatalf("to %s: the setting is %d", state, got.setting[10])
		}
	}
	if err := SetAppState(ctx, dev, "com.hidden", 10, Enabled); err != nil {
		t.Errorf("a hidden app: %v", err)
	}
}

func TestSetAppStateRefusesUsersTheDeviceLacks(t *testing.T) {
	dev := newFake(0, 10)
	dev.install("com.example.tv", false, 0)
	for _, user := range []int64{11, -1, -2} {
		if err := SetAppState(ctx, dev, "com.example.tv", user, Uninstalled); !errors.Is(err, ErrNoUser) {
			t.Errorf("user %d: %v", user, err)
		}
	}
	if !dev.apps["com.example.tv"].installed[0] {
		t.Error("the app is gone")
	}
}

func TestSetAppStateKeepsTheLastCopy(t *testing.T) {
	dev := newFake(0, 10)
	dev.install("com.example.tv", false, 0)
	dev.install("com.google.android.tvlauncher", true, 0)

	if err := SetAppState(ctx, dev, "com.example.tv", 0, Uninstalled); err == nil {
		t.Error("uninstalled a downloaded app for its last user")
	}
	if !dev.apps["com.example.tv"].installed[0] {
		t.Error("the app is gone")
	}
	if err := SetAppState(ctx, dev, "com.google.android.tvlauncher", 0, Uninstalled); err != nil {
		t.Errorf("a system app stays on the device: %v", err)
	}
	dev.apps["com.example.tv"].installed[10] = true
	if err := SetAppState(ctx, dev, "com.example.tv", 0, Uninstalled); err != nil {
		t.Errorf("another user has the app: %v", err)
	}
}

// OpenTofu applies resources in parallel: of two that uninstall an app's last two copies, one
// must fail.
func TestSetAppStateKeepsTheLastCopyInParallel(t *testing.T) {
	for range 50 {
		dev := newFake(0, 10)
		dev.install("com.example.tv", false, 0, 10)
		var wg sync.WaitGroup
		for _, user := range []int64{0, 10} {
			wg.Go(func() { SetAppState(ctx, dev, "com.example.tv", user, Uninstalled) })
		}
		wg.Wait()
		if a := dev.apps["com.example.tv"]; !a.installed[0] && !a.installed[10] {
			t.Fatal("both copies are gone")
		}
	}
}

func TestSetAppStateFailsWhenTheDeviceDoesNotTakeIt(t *testing.T) {
	dev := newFake(0)
	dev.install("com.example.tv", false, 0)
	dev.ignore = true
	if err := SetAppState(ctx, dev, "com.example.tv", 0, Disabled); err == nil {
		t.Error("no error for a change that the device didn't take")
	}
}

// What an Android TV device prints of its launcher, an updated system app that the owner turned off.
const tvLauncher = `Key Set Manager:
  [com.google.android.tvlauncher]
      Signing KeySets: 23

Packages:
  Package [com.google.android.tvlauncher] (9ad5fee):
    userId=10023
    pkgFlags=[ SYSTEM HAS_CODE ALLOW_CLEAR_USER_DATA UPDATED_SYSTEM_APP ]
    User 0: ceDataInode=711 installed=true hidden=false suspended=false distractionFlags=0 stopped=false notLaunched=false enabled=3 instant=false virtual=false
      gids=[3003]
    User 10: ceDataInode=260764 installed=true hidden=false suspended=false distractionFlags=0 stopped=false notLaunched=false enabled=0 instant=false virtual=false
      gids=[3003]

Hidden system packages:
  Package [com.google.android.tvlauncher] (841c325):
    pkgFlags=[ SYSTEM HAS_CODE ALLOW_CLEAR_USER_DATA ]
    User 0: ceDataInode=0 installed=true hidden=false suspended=false distractionFlags=0 stopped=false notLaunched=false enabled=0 instant=false virtual=false
    User 10: ceDataInode=0 installed=true hidden=false suspended=false distractionFlags=0 stopped=false notLaunched=false enabled=0 instant=false virtual=false

Queries:
    User 0:
    User 10:
`

type printed string

func (p printed) Run(context.Context, ...string) (string, error) { return string(p), nil }

func (p printed) RunInput(context.Context, string, ...string) (string, error) { return string(p), nil }

func TestReadApp(t *testing.T) {
	a, err := readApp(ctx, printed(tvLauncher), "com.google.android.tvlauncher")
	if err != nil {
		t.Fatal(err)
	}
	want := app{system: true, users: map[int64]appUser{
		0:  {installed: true, setting: settingDisabledUser},
		10: {installed: true, setting: settingDefault},
	}}
	if a.system != want.system || len(a.users) != 2 || a.users[0] != want.users[0] || a.users[10] != want.users[10] {
		t.Errorf("read %+v, want %+v", a, want)
	}
}

package device

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"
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
	dev.install("com.dazn", false, 0, 10)
	dev.install("com.dazn.beta", false, 0)
	dev.install("com.github.damontecres.wholphin", false, 0)
	dev.apps["com.dazn"].disabled[10] = true
	dev.install("com.kept.data", false).installed[10] = false

	for _, c := range []struct {
		pkg  string
		user int64
		want string
	}{
		{"com.dazn", 0, Enabled},
		{"com.dazn", 10, Disabled},
		{"com.github.damontecres.wholphin", 10, Uninstalled}, // another user has it
		{"com.kept.data", 0, Uninstalled},                    // no user has it; its data is kept
	} {
		if got, err := AppState(ctx, dev, c.pkg, c.user); err != nil || got != c.want {
			t.Errorf("%s for user %d: %q, %v; want %q", c.pkg, c.user, got, err, c.want)
		}
	}
	// com.dazn.beta matches the filter com.dazn but is another app.
	if _, err := AppState(ctx, dev, "com.dazn.bet", 0); !errors.Is(err, ErrNotOnDevice) {
		t.Errorf("an app that isn't on the device: %v", err)
	}
}

func TestSetAppState(t *testing.T) {
	dev := newFake(0, 10)
	dev.install("com.github.damontecres.wholphin", false, 0)

	steps := []string{Disabled, Enabled, Uninstalled, Disabled}
	users := []int64{10, 10, 10, 10}
	for i, state := range steps {
		if err := SetAppState(ctx, dev, "com.github.damontecres.wholphin", users[i], state); err != nil {
			t.Fatalf("to %s: %v", state, err)
		}
		if got, _ := AppState(ctx, dev, "com.github.damontecres.wholphin", users[i]); got != state {
			t.Fatalf("to %s: the app is %s", state, got)
		}
	}
}

func TestSetAppStateKeepsTheLastCopy(t *testing.T) {
	dev := newFake(0, 10)
	dev.install("com.dazn", false, 0)
	dev.install("com.google.android.tvlauncher", true, 0)

	if err := SetAppState(ctx, dev, "com.dazn", 0, Uninstalled); err == nil {
		t.Error("uninstalled a downloaded app for its last user")
	}
	if dev.apps["com.dazn"].installed[0] != true {
		t.Error("the app is gone")
	}
	if err := SetAppState(ctx, dev, "com.google.android.tvlauncher", 0, Uninstalled); err != nil {
		t.Errorf("a system app stays on the device: %v", err)
	}
	dev.apps["com.dazn"].installed[10] = true
	if err := SetAppState(ctx, dev, "com.dazn", 0, Uninstalled); err != nil {
		t.Errorf("another user has the app: %v", err)
	}
}

func TestSetAppStateFailsWhenTheDeviceDoesNotTakeIt(t *testing.T) {
	dev := newFake(0)
	dev.install("com.dazn", false, 0)
	dev.ignore = true
	if err := SetAppState(ctx, dev, "com.dazn", 0, Disabled); err == nil {
		t.Error("no error for a change that the device didn't take")
	}
}

package device

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// apkFile writes an APK file of an app at a version, lists it on the fake device, and returns the
// file and its SHA-256.
func apkFile(t *testing.T, dev *fake, pkg, version string) (string, string) {
	t.Helper()
	data := []byte(pkg + " " + version)
	file := filepath.Join(t.TempDir(), "app.apk")
	if err := os.WriteFile(file, data, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := fmt.Sprintf("%x", sha256.Sum256(data))
	dev.apks[sum] = pkg
	return file, sum
}

// The device holds one APK of an app for all its users, also for those without the app. An app
// that came with the device keeps its APK under a name of its own.
func TestAPK(t *testing.T) {
	dev := newFake(0, 10)
	dev.install("com.example.tv", false, 10).apk = strings.Repeat("a", 64)
	if got, err := APK(ctx, dev, "com.example.tv"); err != nil || got != strings.Repeat("a", 64) {
		t.Errorf("an app that only user 10 has: %q, %v", got, err)
	}
	dev.install("com.example.launcher", true, 0).apk = strings.Repeat("b", 64)
	if got, err := APK(ctx, dev, "com.example.launcher"); err != nil || got != strings.Repeat("b", 64) {
		t.Errorf("an app that came with the device: %q, %v", got, err)
	}
	if _, err := APK(ctx, dev, "com.example.player"); !errors.Is(err, ErrNotOnDevice) {
		t.Errorf("an app that isn't on the device: %v", err)
	}
}

func TestInstallAPK(t *testing.T) {
	dev := newFake(0, 10)
	file, sum := apkFile(t, dev, "com.example.tv", "1")
	if err := InstallAPK(ctx, dev, "com.example.tv", file, sum); err != nil {
		t.Fatal(err)
	}
	a := dev.apps["com.example.tv"]
	if a.apk != sum || !a.installed[0] || a.installed[10] {
		t.Errorf("a new app: APK %s, installed %v; want %s for user 0 only", a.apk, a.installed, sum)
	}
	// An update replaces the APK, and the app keeps its users.
	a.installed[10] = true
	file, sum = apkFile(t, dev, "com.example.tv", "2")
	if err := InstallAPK(ctx, dev, "com.example.tv", file, sum); err != nil {
		t.Fatal(err)
	}
	if a.apk != sum || !a.installed[10] {
		t.Errorf("after an update: APK %s, installed %v", a.apk, a.installed)
	}
}

// An update leaves each user's state of the app as it was, although Android makes the app installed
// and enabled for the user that the install names.
func TestInstallAPKKeepsTheUsersStates(t *testing.T) {
	dev := newFake(0, 10)
	a := dev.install("com.example.tv", false, 0, 10)
	a.setting[0] = settingDisabledUser
	file, sum := apkFile(t, dev, "com.example.tv", "2")
	if err := InstallAPK(ctx, dev, "com.example.tv", file, sum); err != nil {
		t.Fatal(err)
	}
	if a.apk != sum || a.setting[0] != settingDisabledUser || !a.installed[10] {
		t.Errorf("an app disabled for user 0: APK %s, setting %d, installed %v", a.apk, a.setting[0], a.installed)
	}
	a.installed[0] = false
	file, sum = apkFile(t, dev, "com.example.tv", "3")
	if err := InstallAPK(ctx, dev, "com.example.tv", file, sum); err != nil {
		t.Fatal(err)
	}
	if a.apk != sum || a.installed[0] || !a.installed[10] {
		t.Errorf("an app uninstalled for user 0: APK %s, installed %v", a.apk, a.installed)
	}
}

// A state that the shell can't put back stops the install before it starts.
func TestInstallAPKRefusesAStateItCantPutBack(t *testing.T) {
	dev := newFake(0)
	a := dev.install("com.example.tv", false, 0)
	a.hidden[0] = true
	before := a.apk
	file, sum := apkFile(t, dev, "com.example.tv", "2")
	if err := InstallAPK(ctx, dev, "com.example.tv", file, sum); err == nil || a.apk != before {
		t.Errorf("an app hidden for user 0: %v, APK %s", err, a.apk)
	}
}

// The device refuses an APK of another app, and installs nothing.
func TestInstallAPKRefusesAnAPKOfAnotherApp(t *testing.T) {
	dev := newFake(0)
	file, sum := apkFile(t, dev, "com.example.player", "1")
	if err := InstallAPK(ctx, dev, "com.example.tv", file, sum); err == nil {
		t.Error("an APK of another app: no error")
	}
	a := dev.install("com.example.tv", false, 0)
	before := a.apk
	if err := InstallAPK(ctx, dev, "com.example.tv", file, sum); err == nil || a.apk != before {
		t.Errorf("an APK of another app, over the app: %v, APK %s", err, a.apk)
	}
	if _, ok := dev.apps["com.example.player"]; ok {
		t.Error("the other app is on the device")
	}
}

func TestInstallAPKFailsWhenTheDeviceDoesNotTakeIt(t *testing.T) {
	dev := newFake(0)
	dev.install("com.example.tv", false, 0)
	file, sum := apkFile(t, dev, "com.example.tv", "2")
	dev.ignore = true
	if err := InstallAPK(ctx, dev, "com.example.tv", file, sum); err == nil {
		t.Error("no error for an install that the device didn't take")
	}
}

func TestRemoveApp(t *testing.T) {
	dev := newFake(0, 10)
	dev.install("com.example.tv", false, 0, 10)
	if err := RemoveApp(ctx, dev, "com.example.tv"); err != nil {
		t.Fatal(err)
	}
	if _, ok := dev.apps["com.example.tv"]; ok {
		t.Error("the app is still on the device")
	}
	if err := RemoveApp(ctx, dev, "com.example.tv"); !errors.Is(err, ErrNotOnDevice) {
		t.Errorf("an app that isn't on the device: %v", err)
	}
	dev.install("com.example.tv", false, 0)
	dev.ignore = true
	if err := RemoveApp(ctx, dev, "com.example.tv"); err == nil {
		t.Error("no error for an uninstall that the device didn't take")
	}
}

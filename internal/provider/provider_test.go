package provider

// The acceptance tests change the device, so they run only against an emulator: one with Android 11,
// a restricted profile as user 10, and the app adb.testapp for user 0 only. ADB_TEST_SERIAL
// names it, and TF_ACC=1 turns the tests on. ADB_TEST_APKS is a folder with the APK files of the
// test apps: testapp.apk, the one that the device has, and testapk-1.apk and testapk-2.apk, two
// versions of adb.testapk, which it lacks.

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/MoSattler/terraform-provider-adb/internal/device"
)

const (
	testApp = "adb.testapp"
	testAPK = "adb.testapk"
)

var factories = map[string]func() (tfprotov6.ProviderServer, error){
	"adb": providerserver.NewProtocol6WithError(New("test")()),
}

// emulator returns the shell of the emulator that the tests run against.
func emulator(t *testing.T) device.ADB {
	t.Helper()
	serial := os.Getenv("ADB_TEST_SERIAL")
	if serial == "" {
		t.Fatal("ADB_TEST_SERIAL names no device")
	}
	adb := device.ADB{Serial: serial}
	if out, err := adb.Run(context.Background(), "getprop", "ro.kernel.qemu"); err != nil || strings.TrimSpace(out) != "1" {
		t.Fatalf("%s is not an emulator: the tests change the device", serial)
	}
	return adb
}

func config(serial, resources string) string {
	return fmt.Sprintf(`
terraform {
  required_providers {
    adb = { source = "mosattler/adb" }
  }
}

provider "adb" {
  serial = %q
}
%s`, serial, resources)
}

func settingIs(adb device.ADB, namespace string, user int64, key, want string, wantSet bool) func(*terraform.State) error {
	return func(*terraform.State) error {
		got, set, err := device.Setting(context.Background(), adb, namespace, user, key)
		if err != nil {
			return err
		}
		if set != wantSet || (set && got != want) {
			return fmt.Errorf("%s %s for user %d is %q (set %v), want %q (set %v)", namespace, key, user, got, set, want, wantSet)
		}
		return nil
	}
}

func appIs(adb device.ADB, pkg string, user int64, want string) func(*terraform.State) error {
	return func(*terraform.State) error {
		got, err := device.AppState(context.Background(), adb, pkg, user)
		if err != nil {
			return err
		}
		if got != want {
			return fmt.Errorf("%s for user %d is %s, want %s", pkg, user, got, want)
		}
		return nil
	}
}

// priorIs checks an app's exact state, as PriorState reads it.
func priorIs(adb device.ADB, pkg string, user int64, want string) func(*terraform.State) error {
	return func(*terraform.State) error {
		got, err := device.PriorState(context.Background(), adb, pkg, user)
		if err != nil {
			return err
		}
		if got != want {
			return fmt.Errorf("%s for user %d is exactly %s, want %s", pkg, user, got, want)
		}
		return nil
	}
}

func TestAccSetting(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC is not set")
	}
	adb := emulator(t)
	ctx := context.Background()
	serial := adb.Serial
	// One setting without a value before, one with.
	for _, err := range []error{
		device.SetSetting(ctx, adb, "secure", 0, "adb_test_new", "", false),
		device.SetSetting(ctx, adb, "secure", 10, "adb_test_prior", "before", true),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	settings := func(value string) string {
		return config(serial, fmt.Sprintf(`
resource "adb_setting" "new" {
  namespace = "secure"
  key       = "adb_test_new"
  value     = %q
}

resource "adb_setting" "prior" {
  namespace = "secure"
  user      = 10
  key       = "adb_test_prior"
  value     = "it's $HOME"
}
`, value))
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				Config: settings("one"),
				Check: resource.ComposeTestCheckFunc(
					settingIs(adb, "secure", 0, "adb_test_new", "one", true),
					settingIs(adb, "secure", 10, "adb_test_prior", "it's $HOME", true),
					resource.TestCheckNoResourceAttr("adb_setting.new", "prior_value"),
					resource.TestCheckResourceAttr("adb_setting.prior", "prior_value", "before"),
				),
			},
			{
				Config: settings("two"),
				Check:  settingIs(adb, "secure", 0, "adb_test_new", "two", true),
			},
			{
				// A change on the device shows in the plan.
				PreConfig: func() {
					if err := device.SetSetting(ctx, adb, "secure", 0, "adb_test_new", "by hand", true); err != nil {
						t.Fatal(err)
					}
				},
				Config:             settings("two"),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: settings("two"),
				Check:  settingIs(adb, "secure", 0, "adb_test_new", "two", true),
			},
		},
		// Removing the resources puts back what the device had.
		CheckDestroy: resource.ComposeTestCheckFunc(
			settingIs(adb, "secure", 0, "adb_test_new", "", false),
			settingIs(adb, "secure", 10, "adb_test_prior", "before", true),
		),
	})
}

func TestAccSettingRefusesAUserForAGlobalSetting(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC is not set")
	}
	adb := emulator(t)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{{
			Config: config(adb.Serial, `
resource "adb_setting" "global" {
  namespace = "global"
  user      = 10
  key       = "adb_test_global"
  value     = "1"
}
`),
			ExpectError: regexp.MustCompile("A global setting has no user"),
		}},
	})
}

func TestAccPackage(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC is not set")
	}
	adb := emulator(t)
	ctx := context.Background()
	for _, err := range []error{
		device.SetAppState(ctx, adb, "com.android.egg", 10, device.Default),
		device.SetAppState(ctx, adb, testApp, 0, device.Enabled),
		device.SetAppState(ctx, adb, testApp, 10, device.Uninstalled),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	apps := func(egg string) string {
		return config(adb.Serial, fmt.Sprintf(`
resource "adb_package" "egg" {
  package = "com.android.egg"
  user    = 10
  state   = %q
}

# The restricted profile gets an app that only the owner has.
resource "adb_package" "test_app" {
  package = %q
  user    = 10
  state   = "enabled"
}
`, egg, testApp))
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				Config: apps("disabled"),
				Check: resource.ComposeTestCheckFunc(
					appIs(adb, "com.android.egg", 10, device.Disabled),
					appIs(adb, testApp, 10, device.Enabled),
					resource.TestCheckResourceAttr("adb_package.egg", "prior_state", "default"),
					resource.TestCheckResourceAttr("adb_package.test_app", "prior_state", "uninstalled"),
				),
			},
			{
				Config: apps("uninstalled"),
				Check:  appIs(adb, "com.android.egg", 10, device.Uninstalled),
			},
			{
				// A change on the device shows in the plan.
				PreConfig: func() {
					if err := device.SetAppState(ctx, adb, "com.android.egg", 10, device.Enabled); err != nil {
						t.Fatal(err)
					}
				},
				Config:             apps("uninstalled"),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: apps("uninstalled"),
				Check:  appIs(adb, "com.android.egg", 10, device.Uninstalled),
			},
		},
		// Removing the resources puts back what the device had.
		CheckDestroy: resource.ComposeTestCheckFunc(
			priorIs(adb, "com.android.egg", 10, device.Default),
			appIs(adb, testApp, 10, device.Uninstalled),
			appIs(adb, testApp, 0, device.Enabled),
		),
	})
}

func TestAccPackageKeepsTheLastCopy(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC is not set")
	}
	adb := emulator(t)
	ctx := context.Background()
	if err := device.SetAppState(ctx, adb, testApp, 10, device.Uninstalled); err != nil {
		t.Fatal(err)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{{
			Config: config(adb.Serial, fmt.Sprintf(`
resource "adb_package" "test_app" {
  package = %q
  state   = "uninstalled"
}
`, testApp)),
			ExpectError: regexp.MustCompile("last user"),
		}},
	})
	if err := appIs(adb, testApp, 0, device.Enabled)(nil); err != nil {
		t.Error(err)
	}
}

func TestAccPackageRefusesAUserTheDeviceLacks(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC is not set")
	}
	adb := emulator(t)
	app := func(user int) string {
		return config(adb.Serial, fmt.Sprintf(`
resource "adb_package" "egg" {
  package = "com.android.egg"
  user    = %d
  state   = "disabled"
}
`, user))
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: app(11), ExpectError: regexp.MustCompile("no such user")},
			// pm reads -2 as the current user.
			{Config: app(-2), ExpectError: regexp.MustCompile("at least 0")},
		},
	})
}

// apks serves the folder of the test apps' APK files, and returns its address and each file's
// SHA-256.
func apks(t *testing.T) (string, map[string]string) {
	t.Helper()
	dir := os.Getenv("ADB_TEST_APKS")
	if dir == "" {
		t.Fatal("ADB_TEST_APKS names no folder")
	}
	sums := map[string]string{}
	for _, name := range []string{"testapp.apk", "testapk-1.apk", "testapk-2.apk"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		sums[name] = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	server := httptest.NewServer(http.FileServer(http.Dir(dir)))
	t.Cleanup(server.Close)
	return server.URL, sums
}

func apkConfig(serial, pkg, url, sum string) string {
	return config(serial, fmt.Sprintf(`
resource "adb_apk" "test" {
  package = %q
  url     = %q
  sha256  = %q
}
`, pkg, url, sum))
}

// apkIs checks the SHA-256 of the APK that the device holds of an app. An empty want checks that
// the device doesn't have the app.
func apkIs(adb device.ADB, pkg, want string) func(*terraform.State) error {
	return func(*terraform.State) error {
		got, err := device.APK(context.Background(), adb, pkg)
		switch {
		case want == "" && errors.Is(err, device.ErrNotOnDevice):
			return nil
		case want == "" && err == nil:
			return fmt.Errorf("the device has %s", pkg)
		case err != nil:
			return err
		case got != want:
			return fmt.Errorf("the device's APK of %s is %s, want %s", pkg, got, want)
		}
		return nil
	}
}

// removeTestAPK uninstalls adb.testapk, if the device has it.
func removeTestAPK(t *testing.T, adb device.ADB) {
	t.Helper()
	if err := device.RemoveApp(context.Background(), adb, testAPK); err != nil && !errors.Is(err, device.ErrNotOnDevice) {
		t.Fatal(err)
	}
}

func TestAccAPK(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC is not set")
	}
	adb := emulator(t)
	ctx := context.Background()
	url, sums := apks(t)
	removeTestAPK(t, adb)
	app := func(file string) string {
		return apkConfig(adb.Serial, testAPK, url+"/"+file, sums[file])
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				Config: app("testapk-1.apk"),
				Check: resource.ComposeTestCheckFunc(
					apkIs(adb, testAPK, sums["testapk-1.apk"]),
					resource.TestCheckResourceAttr("adb_apk.test", "prior_state", "uninstalled"),
					// A new app goes to the owner alone.
					appIs(adb, testAPK, 0, device.Enabled),
					appIs(adb, testAPK, 10, device.Uninstalled),
				),
			},
			{
				// An update leaves each user's state of the app as it was.
				PreConfig: func() {
					if err := device.SetAppState(ctx, adb, testAPK, 10, device.Enabled); err != nil {
						t.Fatal(err)
					}
					if err := device.SetAppState(ctx, adb, testAPK, 0, device.Disabled); err != nil {
						t.Fatal(err)
					}
				},
				Config: app("testapk-2.apk"),
				Check: resource.ComposeTestCheckFunc(
					apkIs(adb, testAPK, sums["testapk-2.apk"]),
					appIs(adb, testAPK, 0, device.Disabled),
					appIs(adb, testAPK, 10, device.Enabled),
				),
			},
			{
				// An app uninstalled by hand shows in the plan.
				PreConfig:          func() { removeTestAPK(t, adb) },
				Config:             app("testapk-2.apk"),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: app("testapk-2.apk"),
				Check:  apkIs(adb, testAPK, sums["testapk-2.apk"]),
			},
		},
		// Removing the resource uninstalls the app, which the device didn't have.
		CheckDestroy: apkIs(adb, testAPK, ""),
	})
}

// Another APK on the device shows in the plan. Android refuses an older version of an app over a
// newer one.
func TestAccAPKShowsAnotherAPK(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC is not set")
	}
	adb := emulator(t)
	url, sums := apks(t)
	removeTestAPK(t, adb)
	older := apkConfig(adb.Serial, testAPK, url+"/testapk-1.apk", sums["testapk-1.apk"])

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{Config: older},
			{
				PreConfig: func() {
					if err := adb.Install(context.Background(), filepath.Join(os.Getenv("ADB_TEST_APKS"), "testapk-2.apk"), testAPK, 0); err != nil {
						t.Fatal(err)
					}
				},
				Config:             older,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{Config: older, ExpectError: regexp.MustCompile("INSTALL_FAILED_VERSION_DOWNGRADE")},
		},
		CheckDestroy: apkIs(adb, testAPK, ""),
	})
}

func TestAccAPKRefusesAFileWithAnotherSHA256(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC is not set")
	}
	adb := emulator(t)
	url, sums := apks(t)
	removeTestAPK(t, adb)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{{
			Config:      apkConfig(adb.Serial, testAPK, url+"/testapk-2.apk", sums["testapk-1.apk"]),
			ExpectError: regexp.MustCompile(`has the SHA-256\s+` + sums["testapk-2.apk"]),
		}},
		CheckDestroy: apkIs(adb, testAPK, ""),
	})
}

// An app that the device had stays when the resource goes.
func TestAccAPKKeepsAnAppTheDeviceHad(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC is not set")
	}
	adb := emulator(t)
	url, sums := apks(t)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{{
			Config: apkConfig(adb.Serial, testApp, url+"/testapp.apk", sums["testapp.apk"]),
			Check:  resource.TestCheckResourceAttr("adb_apk.test", "prior_state", "installed"),
		}},
		CheckDestroy: resource.ComposeTestCheckFunc(
			apkIs(adb, testApp, sums["testapp.apk"]),
			appIs(adb, testApp, 0, device.Enabled),
		),
	})
}

// A failed install records nothing: an app that reaches the device afterwards is the device's, and
// stays when the resource goes.
func TestAccAPKKeepsAnAppThatCameAfterAFailedInstall(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC is not set")
	}
	adb := emulator(t)
	url, sums := apks(t)
	removeTestAPK(t, adb)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				Config:      apkConfig(adb.Serial, testAPK, url+"/testapk-2.apk", sums["testapk-1.apk"]),
				ExpectError: regexp.MustCompile("has the SHA-256"),
			},
			{
				PreConfig: func() {
					if err := adb.Install(context.Background(), filepath.Join(os.Getenv("ADB_TEST_APKS"), "testapk-1.apk"), testAPK, 0); err != nil {
						t.Fatal(err)
					}
				},
				Config: apkConfig(adb.Serial, testAPK, url+"/testapk-1.apk", sums["testapk-1.apk"]),
				Check:  resource.TestCheckResourceAttr("adb_apk.test", "prior_state", "installed"),
			},
		},
		CheckDestroy: apkIs(adb, testAPK, sums["testapk-1.apk"]),
	})
}

// Android refuses an APK of another app before it installs anything.
func TestAccAPKRefusesAnAPKOfAnotherApp(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC is not set")
	}
	adb := emulator(t)
	url, sums := apks(t)
	removeTestAPK(t, adb)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{{
			Config:      apkConfig(adb.Serial, testAPK, url+"/testapp.apk", sums["testapp.apk"]),
			ExpectError: regexp.MustCompile(`inconsistent\s+with`),
		}},
		CheckDestroy: apkIs(adb, testAPK, ""),
	})
}

// An app that came with the device keeps its APK under its own name.
func TestAccAPKOfAnAppThatCameWithTheDevice(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC is not set")
	}
	adb := emulator(t)
	if _, err := device.APK(context.Background(), adb, "com.android.egg"); err != nil {
		t.Error(err)
	}
}

const testSSID = "adb test"

func wifiConfig(serial, security, password, version string) string {
	attrs := ""
	if password != "" {
		attrs += fmt.Sprintf("\n  password_wo         = %q", password)
	}
	if version != "" {
		attrs += fmt.Sprintf("\n  password_wo_version = %q", version)
	}
	return config(serial, fmt.Sprintf(`
resource "adb_wifi_network" "test" {
  ssid     = %q
  security = %q%s
}
`, testSSID, security, attrs))
}

func wifiIs(adb device.ADB, security string, want bool) func(*terraform.State) error {
	return func(*terraform.State) error {
		_, ok, err := device.WifiNetworkID(context.Background(), adb, testSSID, security)
		if err != nil {
			return err
		}
		if ok != want {
			return fmt.Errorf("the device has the Wi-Fi network %s (%s): %v, want %v", testSSID, security, ok, want)
		}
		return nil
	}
}

func forgetTestWifi(t *testing.T, adb device.ADB) {
	t.Helper()
	for _, security := range device.WifiSecurities {
		if err := device.ForgetWifiNetwork(context.Background(), adb, testSSID, security); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAccWifiNetwork(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC is not set")
	}
	adb := emulator(t)
	forgetTestWifi(t, adb)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				Config: wifiConfig(adb.Serial, "wpa2", "it's $HOME", "1"),
				Check: resource.ComposeTestCheckFunc(
					wifiIs(adb, "wpa2", true),
					resource.TestCheckResourceAttr("adb_wifi_network.test", "prior_state", device.Unsaved),
					resource.TestCheckNoResourceAttr("adb_wifi_network.test", "password_wo"),
				),
			},
			{
				// A new version saves the network again.
				Config: wifiConfig(adb.Serial, "wpa2", "another password", "2"),
				Check:  wifiIs(adb, "wpa2", true),
			},
			{
				// A network forgotten by hand shows in the plan.
				PreConfig:          func() { forgetTestWifi(t, adb) },
				Config:             wifiConfig(adb.Serial, "wpa2", "another password", "2"),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				// Another security is another network.
				Config: wifiConfig(adb.Serial, "open", "", ""),
				Check: resource.ComposeTestCheckFunc(
					wifiIs(adb, "open", true),
					wifiIs(adb, "wpa2", false),
				),
			},
		},
		// Removing the resource forgets the network, which the device didn't have.
		CheckDestroy: wifiIs(adb, "open", false),
	})
}

func TestAccWifiNetworkKeepsANetworkTheDeviceHad(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC is not set")
	}
	adb := emulator(t)
	forgetTestWifi(t, adb)
	if err := device.SaveWifiNetwork(context.Background(), adb, testSSID, "wpa2", "the prior one"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { forgetTestWifi(t, adb) })

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				Config: wifiConfig(adb.Serial, "wpa2", "a new password", ""),
				Check:  resource.TestCheckResourceAttr("adb_wifi_network.test", "prior_state", device.Saved),
			},
		},
		CheckDestroy: wifiIs(adb, "wpa2", true),
	})
}

// A plan goes without the password, but saving the network needs it.
func TestAccWifiNetworkNeedsItsPassword(t *testing.T) {
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC is not set")
	}
	adb := emulator(t)
	forgetTestWifi(t, adb)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		Steps: []resource.TestStep{
			{
				Config:             wifiConfig(adb.Serial, "wpa2", "", "1"),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config:      wifiConfig(adb.Serial, "wpa2", "", "1"),
				ExpectError: regexp.MustCompile("The password is missing"),
			},
		},
		CheckDestroy: wifiIs(adb, "wpa2", false),
	})
}

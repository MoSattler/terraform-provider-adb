package provider

// The acceptance tests change the device, so they run only against an emulator: one with Android 11,
// a restricted profile as user 10, and the app org.androidix.testapp for user 0 only. ANDROIDIX_SERIAL
// names it, and TF_ACC=1 turns the tests on.

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/MoSattler/androidix/internal/device"
)

const testApp = "org.androidix.testapp"

var factories = map[string]func() (tfprotov6.ProviderServer, error){
	"androidix": providerserver.NewProtocol6WithError(New("test")()),
}

// emulator returns the shell of the emulator that the tests run against.
func emulator(t *testing.T) device.ADB {
	t.Helper()
	serial := os.Getenv("ANDROIDIX_SERIAL")
	if serial == "" {
		t.Fatal("ANDROIDIX_SERIAL names no device")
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
    androidix = { source = "mosattler/androidix" }
  }
}

provider "androidix" {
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
		device.SetSetting(ctx, adb, "secure", 0, "androidix_new", "", false),
		device.SetSetting(ctx, adb, "secure", 10, "androidix_prior", "before", true),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	settings := func(value string) string {
		return config(serial, fmt.Sprintf(`
resource "androidix_setting" "new" {
  namespace = "secure"
  key       = "androidix_new"
  value     = %q
}

resource "androidix_setting" "prior" {
  namespace = "secure"
  user      = 10
  key       = "androidix_prior"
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
					settingIs(adb, "secure", 0, "androidix_new", "one", true),
					settingIs(adb, "secure", 10, "androidix_prior", "it's $HOME", true),
					resource.TestCheckNoResourceAttr("androidix_setting.new", "prior_value"),
					resource.TestCheckResourceAttr("androidix_setting.prior", "prior_value", "before"),
				),
			},
			{
				Config: settings("two"),
				Check:  settingIs(adb, "secure", 0, "androidix_new", "two", true),
			},
			{
				// A change on the device shows in the plan.
				PreConfig: func() {
					if err := device.SetSetting(ctx, adb, "secure", 0, "androidix_new", "by hand", true); err != nil {
						t.Fatal(err)
					}
				},
				Config:             settings("two"),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
			{
				Config: settings("two"),
				Check:  settingIs(adb, "secure", 0, "androidix_new", "two", true),
			},
		},
		// Removing the resources puts back what the device had.
		CheckDestroy: resource.ComposeTestCheckFunc(
			settingIs(adb, "secure", 0, "androidix_new", "", false),
			settingIs(adb, "secure", 10, "androidix_prior", "before", true),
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
resource "androidix_setting" "global" {
  namespace = "global"
  user      = 10
  key       = "androidix_global"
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
resource "androidix_package" "egg" {
  package = "com.android.egg"
  user    = 10
  state   = %q
}

# The restricted profile gets an app that only the owner has.
resource "androidix_package" "test_app" {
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
					resource.TestCheckResourceAttr("androidix_package.egg", "prior_state", "default"),
					resource.TestCheckResourceAttr("androidix_package.test_app", "prior_state", "uninstalled"),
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
resource "androidix_package" "test_app" {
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
resource "androidix_package" "egg" {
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

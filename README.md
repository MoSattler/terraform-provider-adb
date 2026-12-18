# terraform-provider-adb

An OpenTofu provider that configures an Android device over ADB. A device's settings and apps are
declared in code: `tofu plan` shows how the device differs, `tofu apply` makes it match, and
removing a declaration undoes it.

```hcl
terraform {
  required_providers {
    adb = { source = "mosattler/adb" }
  }
}

provider "adb" {
  serial = "192.0.2.10:5555"
}

# Tailscale, from the APK that its maker publishes.
resource "adb_apk" "tailscale" {
  package = "com.tailscale.ipn"
  url     = "https://pkgs.tailscale.com/stable/tailscale-android-universal-1.106.7.apk"
  sha256  = "de7e58c3c3fbda418580a9048a5d4e12edebf57990ac2c2aa44ddc78f3109463"
}

# Tailscale is the VPN that is always on, from the next restart.
resource "adb_setting" "always_on_vpn" {
  namespace = "secure"
  key       = "always_on_vpn_app"
  value     = adb_apk.tailscale.package
}

# The restricted profile, user 10, has YouTube.
resource "adb_package" "youtube_in_profile" {
  package = "com.google.android.youtube.tv"
  user    = 10
  state   = "enabled"
}

# The home network, with its password from an ephemeral variable, which OpenTofu doesn't keep.
resource "adb_wifi_network" "home" {
  ssid                = "Home"
  security            = "wpa2"
  password_wo         = var.wifi_password
  password_wo_version = "1"
}
```

## Goals

- **Declared, not tapped.** After a one-time setup, nothing on the device is changed by hand.
- **Converges.** An apply makes the device match what is declared.
- **Shows drift.** A plan reads the device and shows each difference, also one made by hand.
- **Reversible.** Removing a declaration puts back what the device had before it. `tofu destroy`
  leaves the device as the provider found it, but for what Android drops when an app is uninstalled
  for a user, and for an app that the device had, which keeps the version that `adb_apk` installed.
- **Nothing of its own on the device.** The provider installs only the apps that are declared, and
  needs no server or cloud of its own. A computer with ADB is all it takes.
- **Only the computer gets in.** The provider acts through the ADB shell, which only a computer that
  the device has authorised can open. Network debugging doesn't encrypt the connection, so apply
  only on a network you trust.
- **Installed like any provider.** `tofu init` installs it from the OpenTofu registry and checks
  its signature.

## Resources

| Resource | Declares |
|---|---|
| `adb_setting` | A value in Android's global, secure or system settings, for one user. |
| `adb_package` | Whether an installed app is enabled, disabled or uninstalled for one user. |
| `adb_apk` | An app from an APK file that its maker publishes, at the version with this SHA-256. |
| `adb_wifi_network` | A saved Wi-Fi network, with its password. |

- A setting takes effect when Android next reads it. Android reads some only when it starts, such
  as `always_on_vpn_app`: they take effect at the next restart.
- Uninstalling an app for a user keeps its data, but Android drops its keys, permission grants and
  default-app choices for that user, so installing it again doesn't bring them back: the app may
  ask to sign in again. Disabling keeps them.
- An app whose state Android set itself, hidden or disabled until used, is refused: the shell
  can't put that state back.
- `adb_apk` downloads the APK to the computer and installs it only if its SHA-256 is the declared
  one. A plan shows an APK on the device that differs, such as one that an app store updated.
- A new app goes to user 0, the device's owner, and `adb_package` gives it to others. An update
  leaves each user's state of the app as it was. Android refuses an older version than the
  device's.
- Removing an `adb_apk` uninstalls the app with its data, if the device didn't have it before.
- `adb_apk` takes Android 9 or later, which refuses an APK of another app than the declared one
  before it installs anything.
- `adb_wifi_network` takes Android 11 or 12: Android 13 and later let only root save a Wi-Fi
  network. It is tested on Android 11. Its password is write-only: OpenTofu keeps it in no state or
  plan, and only an apply that saves the network needs it. So a plan can't show a password changed
  on the device, and a new one is saved only when `password_wo_version` changes.
- A device that is on the network, or on no Wi-Fi network, joins it when it is saved with another
  password: with a wrong one, the device is off Wi-Fi. Forgetting the network that the device is on
  disconnects it. Removing an `adb_wifi_network` forgets the network, if the device didn't have it
  before.

## What it can't declare

The provider can do what the ADB shell may do, and no more.

- **Other apps' managed configurations**, such as the apps that Tailscale tunnels. Only a device
  owner app can set them, and many Android TV devices can't have one: they
  lack the feature `android.software.device_admin`, and without it Android refuses every device
  owner. Set these in the app.
- **Hidden apps and user restrictions.** They need the permission `MANAGE_USERS`, which the shell
  lacks. Disable or uninstall the app for that user instead.
- **Apps from the Play Store.** It gives its apps only to its own app on the device. `adb_apk`
  installs apps whose makers publish an APK file.
- **Settings inside apps and signing in to them.**

## Design

- **OpenTofu does the bookkeeping.** Plan, apply, state and removal are OpenTofu's. The provider
  only says how to read and change each kind of thing.
- **Each resource keeps what it replaced.** Create reads the device's value before changing it and
  keeps it in the state. Delete puts that value back.
- **Every change is checked.** `pm` and `settings` don't always fail when a change doesn't happen,
  so every change is read back from the device.
- **No app is lost.** The provider deletes an app from the device only if it installed the app
  from an APK, which it can download again. It refuses to uninstall any other app for its last
  user. It changes one app at a time, so that this check holds while OpenTofu applies resources in
  parallel.
- **A failed change keeps what it replaced.** Create saves the prior value before it changes the
  device. If the change fails, OpenTofu keeps the resource as tainted, and replacing it puts the
  prior value back first. `adb_apk` saves it only after the install: putting back `uninstalled`
  deletes the app with its data, which is right only for an app that it installed.
- **No secret on a command line.** A password goes to the device's shell on its standard input,
  since an error shows the command line, and no error shows it.
- **One package talks to the device.** `internal/device` runs every command and quotes every
  argument for the device's shell. The schema checks names and user ids before that: `pm` reads
  user -1 as every user.

```
main.go               serves the provider to OpenTofu
internal/provider/    the provider and its resources: what OpenTofu sees
internal/device/      reading and changing the device over ADB
.goreleaser.yml       the release, as the OpenTofu registry reads it
test/                 the emulator and test apps of the acceptance tests
```

## Setup on the device

1. Turn on developer options and network debugging: on Android TV, Settings → Device Preferences →
   About → Build, seven times; then Developer options → Network debugging.
2. Run `adb connect <address>:5555`, and on the device accept the computer with "Always allow from
   this computer".

Android 11 and later forget a computer that hasn't connected for 7 days, and then the device must
accept it again. The global setting `adb_allowed_connection_time` sets that time in milliseconds;
`0` keeps the computer for good.

## Develop

The unit tests take Go:

```sh
go test ./...
```

`test/acceptance` builds the test apps and runs the tests on an Android 11 emulator that it starts
and stops, with a restricted profile and a downloaded app. It also takes OpenTofu, a JDK and an
Android SDK in `ANDROID_HOME`, and names the packages that the SDK lacks. The acceptance tests
refuse a device that isn't an emulator, because they change it.

## Release

A release is a tag on `main`, such as `v0.1.0`. GoReleaser runs the unit tests, then builds it,
signs it with the release key and publishes it on GitHub, where the OpenTofu registry finds it
within about 30 minutes. A failing test stops it before anything is published.

```sh
git tag v0.1.0
git push origin v0.1.0
GITHUB_TOKEN=$(gh auth token) goreleaser release --clean
```

The release key's private half is only in the GPG keyring of the computer that made it. If it is
lost, a new key goes to the registry through its form for provider keys, and its fingerprint into
`.goreleaser.yml`.

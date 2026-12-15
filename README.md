# Androidix

An OpenTofu provider that configures an Android device over ADB. A device's settings and apps are
declared in code: `tofu plan` shows how the device differs, `tofu apply` makes it match, and
removing a declaration undoes it.

```hcl
provider "androidix" {
  serial = "192.168.1.120:5555"
}

# Tailscale is the VPN that is always on.
resource "androidix_setting" "always_on_vpn" {
  namespace = "secure"
  key       = "always_on_vpn_app"
  value     = "com.tailscale.ipn"
}

# The restricted profile, user 10, has DAZN.
resource "androidix_package" "dazn_in_profile" {
  package = "com.dazn"
  user    = 10
  state   = "enabled"
}
```

## Goals

- **Declared, not tapped.** After a one-time setup, nothing on the device is changed by hand.
- **Converges.** An apply makes the device match what is declared.
- **Shows drift.** A plan reads the device and shows each difference, also one made by hand.
- **Reversible.** Removing a declaration puts back what the device had before it. `tofu destroy`
  leaves the device as Androidix found it.
- **Nothing on the device.** Androidix installs nothing there and needs no server or cloud. A
  computer with ADB is all it takes.
- **Only the computer gets in.** Androidix acts through the ADB shell, which only a computer the
  device has authorised can open.
- **Built from source.** Nix builds the provider.

## Resources

| Resource | Declares |
|---|---|
| `androidix_setting` | A value in Android's global, secure or system settings, for one user. |
| `androidix_package` | Whether an installed app is enabled, disabled or uninstalled for one user. |

## What it can't declare

Androidix can do what the ADB shell may do, and no more.

- **Other apps' managed configurations**, such as the apps that Tailscale tunnels. Only a device
  owner app can set them, and Android TV devices such as the NVIDIA Shield can't have one: they
  lack the feature `android.software.device_admin`, and without it Android refuses every device
  owner. Set these in the app.
- **Hidden apps and user restrictions.** They need the permission `MANAGE_USERS`, which the shell
  lacks. Disable or uninstall the app for that user instead.
- **Settings inside apps and signing in to them.**

## Design

- **OpenTofu does the bookkeeping.** Plan, apply, state and removal are OpenTofu's. Androidix only
  says how to read and change each kind of thing.
- **Each resource keeps what it replaced.** Create reads the device's value before changing it and
  keeps it in the state. Delete puts that value back.
- **Every change is checked.** `pm` and `settings` don't always fail when a change doesn't happen,
  so every change is read back from the device.
- **Nothing that loses data.** Androidix refuses to uninstall an app for its last user, which
  would delete the app from the device.
- **One package talks to the device.** `internal/device` runs every command, quotes every argument
  for the device's shell and checks every name it is given.

```
main.go               serves the provider to OpenTofu
internal/provider/    the provider and its resources: what OpenTofu sees
internal/device/      reading and changing the device over ADB
package.nix           the provider, laid out for opentofu.withPlugins
test/                 the emulator and test app of the acceptance tests
```

## Setup on the device

1. Turn on developer options and network debugging: on Android TV, Settings → Device Preferences →
   About → Build, seven times; then Developer options → Network debugging.
2. Run `adb connect <address>:5555` and accept the computer on the device.

## Develop

```sh
nix develop
go test ./...
```

`test/acceptance` runs the tests with OpenTofu on an Android 11 emulator that it starts and stops,
set up like the Shield: a restricted profile and a downloaded app. Nix builds the emulator, which
accepts the Android SDK's licence. The acceptance tests refuse a device that isn't an emulator,
because they change it.

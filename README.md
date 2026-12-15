# Androidix

Declarative configuration for Android devices with Nix. A device's policy is written in Nix, a
computer applies it over ADB, and the device ends up exactly as declared.

## Goals

- **Declared, not tapped.** A device's settings are written in Nix. After a one-time setup,
  nothing on the device is changed by hand.
- **Converges.** An apply sets what the policy declares, and undoes what Androidix set before that
  the policy no longer declares.
- **Shows drift.** A plan prints how the device differs from the policy, without changing it.
- **No server, no cloud.** A computer with Nix and ADB is all it takes: no management server, no
  Google enterprise account.
- **Only the computer gets in.** Nothing on the device accepts a policy from another app. The only
  way in is ADB, from a computer the device has authorised.
- **Reversible.** Androidix can be removed without a factory reset, and removing it lifts what it
  set.
- **Built from source.** Nix builds the app. The signing key never enters the Nix store.

## What it manages

- Other apps' managed configurations, with their types, such as Tailscale's tunnelled apps and
  exit node.
- The always-on VPN.
- Hidden apps.
- User restrictions.
- Android's global and secure settings.

## Not goals

- Signing in to apps or accounts.
- Settings inside apps that don't support managed configurations.
- Installing apps from the Play Store.
- Fleets, enrolment flows and work profiles.

## Status

Design. The first device is an NVIDIA Shield TV on Android 11.

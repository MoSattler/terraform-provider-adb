{
  description = "An OpenTofu provider that configures Android devices over ADB";

  # flake.lock pins nixpkgs, so a build gives the same provider.
  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-26.11";

  outputs =
    { nixpkgs, ... }:
    let
      lib = nixpkgs.lib;
      systems = [
        "aarch64-darwin"
        "x86_64-darwin"
        "aarch64-linux"
        "x86_64-linux"
      ];
      # Android's emulator runs on these.
      emulatorSystems = [
        "aarch64-darwin"
        "x86_64-darwin"
        "x86_64-linux"
      ];
      tools = pkgs: [
        pkgs.go
        pkgs.opentofu
        pkgs.android-tools
      ];
    in
    {
      # The provider, laid out for OpenTofu: opentofu.withPlugins (p: [ androidix ]) finds it.
      packages = lib.genAttrs systems (system: {
        default = nixpkgs.legacyPackages.${system}.callPackage ./package.nix { };
      });

      devShells = lib.genAttrs systems (
        system:
        {
          default = nixpkgs.legacyPackages.${system}.mkShell { packages = tools nixpkgs.legacyPackages.${system}; };
        }
        // lib.optionalAttrs (lib.elem system emulatorSystems) {
          # For test/acceptance. Building it accepts the Android SDK's licence.
          acceptance =
            let
              pkgs = import nixpkgs {
                inherit system;
                config = {
                  allowUnfree = true;
                  android_sdk.accept_license = true;
                };
              };
              android = import ./test/android.nix { inherit pkgs; };
            in
            pkgs.mkShell {
              packages = tools pkgs ++ [ pkgs.jdk17_headless ];
              ANDROIDIX_SDK = android.sdk;
              ANDROIDIX_ABI = android.abi;
              ANDROIDIX_TESTAPP = android.testapp;
            };
        }
      );
    };
}

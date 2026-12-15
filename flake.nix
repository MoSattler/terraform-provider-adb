{
  description = "An OpenTofu provider that configures Android devices over ADB";

  # flake.lock pins nixpkgs, so a build gives the same provider.
  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-26.11";

  outputs =
    { nixpkgs, ... }:
    let
      forEachSystem = nixpkgs.lib.genAttrs [
        "aarch64-darwin"
        "x86_64-darwin"
        "aarch64-linux"
        "x86_64-linux"
      ];
    in
    {
      # The provider, laid out for OpenTofu: opentofu.withPlugins (p: [ androidix ]) finds it.
      packages = forEachSystem (system: {
        default = nixpkgs.legacyPackages.${system}.callPackage ./package.nix { };
      });

      devShells = forEachSystem (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
        in
        {
          default = pkgs.mkShell {
            packages = [
              pkgs.go
              pkgs.opentofu
              pkgs.android-tools
            ];
          };
        }
      );
    };
}

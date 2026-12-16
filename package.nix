# The provider, laid out as OpenTofu looks for it in a plugin directory:
# libexec/terraform-providers/<address>/<version>/<os>_<arch>/terraform-provider-<name>_<version>.
{
  lib,
  buildGoModule,
  android-tools,
}:

buildGoModule (finalAttrs: {
  pname = "terraform-provider-adb";
  version = "0.1.0";
  src = lib.fileset.toSource {
    root = ./.;
    fileset = lib.fileset.unions [
      ./go.mod
      ./go.sum
      ./main.go
      ./internal
    ];
  };
  vendorHash = "sha256-IMlaAEJqsrrTfiheFF5cfRgtcGD0Jz9RXdcbiTIrx7Y=";

  env.CGO_ENABLED = 0;
  ldflags = [
    "-s"
    "-w"
    "-X main.version=${finalAttrs.version}"
  ];
  # The adb that the provider runs: opentofu.withPlugins puts it on OpenTofu's PATH.
  propagatedBuildInputs = [ android-tools ];

  # The tests that need a device run only with TF_ACC set.
  doCheck = true;

  postInstall = ''
    dir=$out/libexec/terraform-providers/${finalAttrs.passthru.provider-source-address}/${finalAttrs.version}/''${GOOS}_''${GOARCH}
    mkdir -p "$dir"
    mv $out/bin/terraform-provider-adb "$dir/terraform-provider-adb_${finalAttrs.version}"
    rmdir $out/bin
  '';

  passthru.provider-source-address = "registry.opentofu.org/mosattler/adb";

  meta = {
    description = "An OpenTofu provider that configures Android devices over ADB";
    homepage = "https://github.com/MoSattler/terraform-provider-adb";
  };
})

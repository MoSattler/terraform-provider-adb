# The Android 11 emulator and the test app that the acceptance tests run on. pkgs must accept the
# Android SDK's licence: config.android_sdk.accept_license.
{ pkgs }:

let
  abi = if pkgs.stdenv.hostPlatform.isAarch64 then "arm64-v8a" else "x86_64";
  android = pkgs.androidenv.composeAndroidPackages {
    platformVersions = [ "30" ];
    buildToolsVersions = [ "35.0.0" ];
    includeEmulator = true;
    includeSystemImages = true;
    systemImageTypes = [ "default" ];
    abiVersions = [ abi ];
  };
  sdk = "${android.androidsdk}/libexec/android-sdk";
in
{
  inherit abi sdk;

  # Signed with a key made for the build, which nothing else uses.
  testapp = pkgs.runCommand "androidix-testapp.apk" { nativeBuildInputs = [ pkgs.jdk17_headless ]; } ''
    tools=${sdk}/build-tools/35.0.0
    $tools/aapt2 link --manifest ${./testapp/AndroidManifest.xml} \
      -I ${sdk}/platforms/android-30/android.jar -o unsigned.apk
    $tools/zipalign 4 unsigned.apk aligned.apk
    keytool -genkeypair -keystore key.jks -storepass androidix -keypass androidix -alias test \
      -keyalg RSA -keysize 2048 -validity 10000 -dname CN=androidix-test
    $tools/apksigner sign --ks key.jks --ks-pass pass:androidix --out $out aligned.apk
  '';
}

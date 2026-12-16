package device

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Installed is the prior state of an app that the device had before an APK was installed: removing
// the APK's resource leaves it there.
const Installed = "installed"

// APK returns the SHA-256 of the APK that the device holds of an app, in hex, which is the same
// for every user. Android keeps the installed file as it was.
func APK(ctx context.Context, sh Shell, pkg string) (string, error) {
	a, err := readApp(ctx, sh, pkg)
	if err != nil {
		return "", err
	}
	// pm path answers only for a user who has the app. It prints the base APK first, then any
	// splits: an app that came with the device has its APK under a name of its own.
	users := slices.Sorted(maps.Keys(a.users))
	i := slices.IndexFunc(users, func(u int64) bool { return a.users[u].installed && !a.users[u].hidden })
	if i < 0 {
		return "", fmt.Errorf("no user of the device has %s", pkg)
	}
	out, err := sh.Run(ctx, "pm", "path", "--user", id(users[i]), pkg)
	if err != nil {
		return "", err
	}
	line, _, _ := strings.Cut(out, "\n")
	file, ok := strings.CutPrefix(strings.TrimSpace(line), "package:")
	if !ok {
		return "", fmt.Errorf("pm path %s printed %q", pkg, out)
	}
	out, err = sh.Run(ctx, "sha256sum", file)
	if err != nil {
		return "", err
	}
	sum, _, _ := strings.Cut(out, " ")
	if len(sum) != 64 {
		return "", fmt.Errorf("sha256sum of %s printed %q", pkg, out)
	}
	return sum, nil
}

// InstallAPK installs an APK file of this computer, whose SHA-256 is sha256, and checks that the
// device holds it after. An app that the device lacks goes to user 0, the device's owner. An
// update leaves each user's state of the app as it was.
func InstallAPK(ctx context.Context, dev Device, pkg, file, sha256 string) error {
	changing.Lock()
	defer changing.Unlock()

	// Android makes the app installed and enabled for the user that an install names, and leaves
	// the other users as they were. So the install names user 0, whose state it puts back after.
	prior, err := PriorState(ctx, dev, pkg, 0)
	if err != nil && !errors.Is(err, ErrNotOnDevice) {
		return err
	}
	if err := dev.Install(ctx, file, pkg, 0); err != nil {
		return err
	}
	// pm can report success for a change it didn't make.
	got, err := APK(ctx, dev, pkg)
	if err != nil {
		return err
	}
	if got != sha256 {
		return fmt.Errorf("the device's APK of %s has the SHA-256 %s after the install, not %s", pkg, got, sha256)
	}
	if prior == "" {
		return nil
	}
	return setAppState(ctx, dev, pkg, 0, prior)
}

// RemoveApp uninstalls an app for every user of the device, with its data, and checks that it is
// gone. For an app that the device doesn't have, it fails with ErrNotOnDevice.
func RemoveApp(ctx context.Context, sh Shell, pkg string) error {
	changing.Lock()
	defer changing.Unlock()

	if _, err := readApp(ctx, sh, pkg); err != nil {
		return err
	}
	if _, err := sh.Run(ctx, "pm", "uninstall", pkg); err != nil {
		return err
	}
	// pm can report success for a change it didn't make.
	if _, err := readApp(ctx, sh, pkg); !errors.Is(err, ErrNotOnDevice) {
		if err != nil {
			return err
		}
		return fmt.Errorf("the device still has %s after the uninstall", pkg)
	}
	return nil
}

// Package device reads and changes an Android device through its ADB shell. It is the only part of
// provider that talks to the device.
package device

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
)

// Shell runs a command in a device's shell and returns what the command printed.
type Shell interface {
	Run(ctx context.Context, args ...string) (string, error)
	// RunInput runs a command with input on its standard input, which is for what no command line
	// may show, such as a password: an error shows the command line.
	RunInput(ctx context.Context, input string, args ...string) (string, error)
}

// Device is a device's shell, and the way to install an APK file of this computer on it.
type Device interface {
	Shell
	// Install installs an APK file of an app for one user, over the app's APK if the device has
	// one. The device refuses an APK of another app.
	Install(ctx context.Context, file, pkg string, user int64) error
}

// ADB is the shell of the device with this serial, reached through the adb on PATH. A serial with
// a port, such as 192.0.2.10:5555, is a device on the network.
type ADB struct {
	Serial string
}

// Run runs a command in the device's shell. adb joins its arguments into one line for the
// device's sh, so each argument is quoted for sh first.
func (a ADB) Run(ctx context.Context, args ...string) (string, error) {
	return a.adb(ctx, "shell", quoteAll(args))
}

// RunInput runs a command in the device's shell with input on its standard input.
func (a ADB) RunInput(ctx context.Context, input string, args ...string) (string, error) {
	return a.adbInput(ctx, strings.NewReader(input), "shell", quoteAll(args))
}

// Install installs an APK file of an app for one user, over the app's APK if the device has one.
// With --pkg, Android refuses an APK of another app; Android 8.1 and earlier don't know it. adb
// sends the whole file before it returns: an incremental install would read the rest from this
// computer later.
func (a ADB) Install(ctx context.Context, file, pkg string, user int64) error {
	_, err := a.adb(ctx, "install", "-r", "--no-incremental", "--pkg", pkg, "--user", id(user), file)
	return err
}

// Connect makes sure that adb reaches the device and that the device accepts this computer.
func (a ADB) Connect(ctx context.Context) error {
	if strings.Contains(a.Serial, ":") {
		out, err := a.adb(ctx, "connect", a.Serial)
		if err != nil {
			return err
		}
		// adb connect exits with 0 also when it fails.
		if !strings.Contains(out, "connected to") {
			return fmt.Errorf("adb connect %s: %s", a.Serial, strings.TrimSpace(out))
		}
	}
	out, err := a.adb(ctx, "get-state")
	if err != nil {
		if strings.Contains(err.Error(), "unauthorized") {
			return fmt.Errorf("%s has not accepted this computer: accept it on the device", a.Serial)
		}
		return err
	}
	if state := strings.TrimSpace(out); state != "device" {
		return fmt.Errorf("%s is %s, not ready", a.Serial, state)
	}
	return nil
}

func (a ADB) adb(ctx context.Context, args ...string) (string, error) {
	return a.adbInput(ctx, nil, args...)
}

// adbInput runs adb with input on its standard input, or none if input is nil.
func (a ADB) adbInput(ctx context.Context, input io.Reader, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "adb", append([]string{"-s", a.Serial}, args...)...)
	cmd.Stdin = input
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("adb %s: %w: %s", strings.Join(args, " "), err,
			strings.TrimSpace(stderr.String()+" "+stdout.String()))
	}
	return stdout.String(), nil
}

// quoteAll quotes each argument for sh and joins them into one command line.
func quoteAll(args []string) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
	}
	return strings.Join(quoted, " ")
}

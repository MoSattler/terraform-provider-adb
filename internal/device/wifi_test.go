package device

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The script passes the name, the security and the password to cmd as they were given, and no
// password for an open network.
func TestSaveScript(t *testing.T) {
	// A cmd that prints its arguments, each ended by a NUL.
	bin := t.TempDir()
	stub := "#!/bin/sh\nprintf '%s\\0' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "cmd"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ ssid, security, password string }{
		{"Home", "wpa2", "correct horse"},
		{"Café 5G", "wpa3", ` it's $HOME and "\n" `},
		{"Guest", "open", ""},
	} {
		run := exec.Command("sh", "-c", saveScript, "sh", c.ssid, c.security)
		run.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
		run.Stdin = strings.NewReader(c.password + "\n")
		out, err := run.Output()
		if err != nil {
			t.Fatal(err)
		}
		got := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
		want := []string{"wifi", "add-network", c.ssid, c.security}
		if c.password != "" {
			want = append(want, c.password)
		}
		if !slices.Equal(got, want) {
			t.Errorf("cmd got %q, want %q", got, want)
		}
	}
}

func TestWifiNetwork(t *testing.T) {
	dev := newFake(0)
	if _, ok, err := WifiNetworkID(ctx, dev, "Home", "wpa2"); err != nil || ok {
		t.Fatalf("a device without networks: found %v, err %v", ok, err)
	}
	// A name with spaces, one that ends like a security, and the same name with each security.
	for _, n := range []struct{ ssid, security, password string }{
		{"Home", "wpa2", "password1"},
		{"Home", "wpa3", "password2"},
		{"Café 5G", "wpa2", "password3"},
		{"Guest wpa2", "open", ""},
	} {
		if err := SaveWifiNetwork(ctx, dev, n.ssid, n.security, n.password); err != nil {
			t.Fatal(err)
		}
	}
	if len(dev.networks) != 4 {
		t.Fatalf("the device has %d networks, want 4", len(dev.networks))
	}
	for i, n := range dev.networks {
		if id, ok, err := WifiNetworkID(ctx, dev, n.ssid, n.security); err != nil || !ok || id != n.id {
			t.Errorf("network %d, %s (%s): id %d, found %v, err %v", i, n.ssid, n.security, id, ok, err)
		}
	}
	// Saving again changes the password of the saved network.
	if err := SaveWifiNetwork(ctx, dev, "Home", "wpa2", "password4"); err != nil {
		t.Fatal(err)
	}
	if len(dev.networks) != 4 || dev.networks[0].password != "password4" {
		t.Errorf("after saving again: %+v", dev.networks)
	}
	if err := ForgetWifiNetwork(ctx, dev, "Home", "wpa2"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := WifiNetworkID(ctx, dev, "Home", "wpa2"); ok {
		t.Error("after forgetting it, the device still has the network")
	}
	if _, ok, _ := WifiNetworkID(ctx, dev, "Home", "wpa3"); !ok {
		t.Error("forgetting the network with wpa2 forgot the one with wpa3")
	}
	// A network that the device lacks has nothing to forget.
	if err := ForgetWifiNetwork(ctx, dev, "Home", "wpa2"); err != nil {
		t.Error(err)
	}
}

func TestSaveWifiNetworkFails(t *testing.T) {
	dev := newFake(0)
	// Android refuses a password that is too short, and prints that, but exits with 0.
	if err := SaveWifiNetwork(ctx, dev, "Home", "wpa2", "short"); err == nil || !strings.Contains(err.Error(), "Save failed") {
		t.Errorf("a password that Android refuses: %v", err)
	}
	dev.ignore = true
	if err := SaveWifiNetwork(ctx, dev, "Home", "wpa2", "password1"); err == nil {
		t.Error("no error for a network that the device didn't save")
	}
}

func TestForgetWifiNetworkFailsWhenTheDeviceKeepsIt(t *testing.T) {
	dev := newFake(0)
	if err := SaveWifiNetwork(ctx, dev, "Home", "wpa2", "password1"); err != nil {
		t.Fatal(err)
	}
	dev.ignore = true
	if err := ForgetWifiNetwork(ctx, dev, "Home", "wpa2"); err == nil {
		t.Error("no error for a network that the device kept")
	}
}

func TestSSID(t *testing.T) {
	for _, ssid := range []string{"H", "Home", "Café 5G", "it's \"home\""} {
		if !SSID.MatchString(ssid) {
			t.Errorf("%q is refused", ssid)
		}
	}
	for _, ssid := range []string{"", " Home", "Home ", "Ho\nme", "Home\t"} {
		if SSID.MatchString(ssid) {
			t.Errorf("%q is taken", ssid)
		}
	}
}

// Android 12 prints a network's security types by name, and other output is no list of networks.
func TestWifiNetworkIDReadsAndroid12(t *testing.T) {
	out := printed("Network Id      SSID                         Security type\n" +
		"0            Home                             wpa2-psk/wpa3-sae^\n" +
		"1            Café 5G                          wpa3-sae\n" +
		"2            Guest                            open/owe^\n")
	for _, c := range []struct {
		ssid, security string
		id             int
	}{{"Home", "wpa2", 0}, {"Café 5G", "wpa3", 1}, {"Guest", "open", 2}} {
		if id, ok, err := WifiNetworkID(ctx, out, c.ssid, c.security); err != nil || !ok || id != c.id {
			t.Errorf("%s (%s): id %d, found %v, err %v", c.ssid, c.security, id, ok, err)
		}
	}
	if _, ok, _ := WifiNetworkID(ctx, out, "Home", "wpa3"); ok {
		t.Error("Home's added wpa3 counts as its own security")
	}
	if _, _, err := WifiNetworkID(ctx, printed("cmd: Can't find service: wifi\n"), "Home", "wpa2"); err == nil {
		t.Error("no error for output that is no list of networks")
	}
}

package device

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// WifiSecurities are the kinds of security that the shell saves a Wi-Fi network with. Android keeps
// a saved network by its name and security, so one name can be saved with each.
var WifiSecurities = []string{"open", "owe", "wpa2", "wpa3"}

// The prior states of a Wi-Fi network: whether the device had it saved.
const (
	Saved   = "saved"
	Unsaved = "unsaved"
)

var (
	// SSID matches the names of Wi-Fi networks that the provider saves: printable text, which
	// `cmd wifi list-networks` prints whole. It pads the name with spaces, so a name can't begin or
	// end with one.
	SSID = regexp.MustCompile(`^[^\x00-\x20\x7f](?:[^\x00-\x1f\x7f]*[^\x00-\x20\x7f])?$`)
	// WifiPassword matches the passwords that Android takes for a wpa2 or wpa3 network: 8 to 63
	// printable ASCII characters.
	WifiPassword = regexp.MustCompile(`^[\x20-\x7e]{8,63}$`)
)

// listedSecurity is add-network's name for the security that Android 12 prints as a network's own.
// Android 11 prints add-network's name itself.
var listedSecurity = map[string]string{"wpa2-psk": "wpa2", "wpa3-sae": "wpa3"}

// saveScript saves a network with the name and security in its arguments, and the password on its
// standard input, if it has one.
const saveScript = `IFS= read -r p; [ -z "$p" ] || set -- "$@" "$p"; exec cmd wifi add-network "$@"`

// WifiNetworkID returns the id of the network that the device has saved with this name and
// security, and false if it has none.
func WifiNetworkID(ctx context.Context, sh Shell, ssid, security string) (int, bool, error) {
	out, err := sh.Run(ctx, "cmd", "wifi", "list-networks")
	if err != nil {
		return 0, false, err
	}
	// A header, then a line for each network: its id, its name padded with spaces, and its
	// security.
	lines := strings.Split(strings.TrimSpace(out), "\n")
	switch {
	case lines[0] == "No networks":
		return 0, false, nil
	case !strings.HasPrefix(lines[0], "Network Id"):
		return 0, false, fmt.Errorf("cmd wifi list-networks printed %q", out)
	}
	for _, line := range lines[1:] {
		fields := strings.Fields(line)
		if len(fields) < 3 || ownSecurity(fields[len(fields)-1]) != security {
			continue
		}
		line = strings.TrimSpace(line)
		name := strings.TrimSpace(line[len(fields[0]) : len(line)-len(fields[len(fields)-1])])
		if name != ssid {
			continue
		}
		id, err := strconv.Atoi(fields[0])
		if err != nil {
			return 0, false, fmt.Errorf("cmd wifi list-networks printed %q", line)
		}
		return id, true, nil
	}
	return 0, false, nil
}

// ownSecurity returns add-network's name for a network's own security, from what list-networks
// prints. Android 12 prints the names of a network's security types, its own first, and marks one
// that auto-upgrade added with ^, such as wpa2-psk/wpa3-sae^.
func ownSecurity(listed string) string {
	own, _, _ := strings.Cut(listed, "/")
	own = strings.TrimSuffix(own, "^")
	if s, ok := listedSecurity[own]; ok {
		return s
	}
	return own
}

// SaveWifiNetwork saves a network, over the one that the device has saved with its name and
// security, and checks that the device has it after. The password reaches the device's shell on
// its standard input, so no command line or error on this computer shows it. A device that is on
// the network, or on no Wi-Fi network, joins it when it is saved with another password.
func SaveWifiNetwork(ctx context.Context, sh Shell, ssid, security, password string) error {
	out, err := sh.RunInput(ctx, password+"\n", "sh", "-c", saveScript, "sh", ssid, security)
	if err != nil {
		return err
	}
	// cmd exits with 0 also when the save fails.
	if !strings.Contains(out, "Save successful") {
		return fmt.Errorf("Android didn't save the Wi-Fi network %s: %s", ssid, strings.TrimSpace(out))
	}
	if _, ok, err := WifiNetworkID(ctx, sh, ssid, security); err != nil || !ok {
		if err == nil {
			err = fmt.Errorf("the device lacks the Wi-Fi network %s (%s) after saving it", ssid, security)
		}
		return err
	}
	return nil
}

// ForgetWifiNetwork forgets the network that the device has saved with this name and security, if
// it has one, and checks that it is gone. Forgetting the network that the device is on
// disconnects it.
func ForgetWifiNetwork(ctx context.Context, sh Shell, ssid, security string) error {
	id, ok, err := WifiNetworkID(ctx, sh, ssid, security)
	if err != nil || !ok {
		return err
	}
	out, err := sh.Run(ctx, "cmd", "wifi", "forget-network", strconv.Itoa(id))
	if err != nil {
		return err
	}
	// cmd exits with 0 also when it fails.
	if !strings.Contains(out, "Forget successful") {
		return fmt.Errorf("Android didn't forget the Wi-Fi network %s: %s", ssid, strings.TrimSpace(out))
	}
	if _, ok, err := WifiNetworkID(ctx, sh, ssid, security); err != nil || ok {
		if err == nil {
			err = fmt.Errorf("the device still has the Wi-Fi network %s (%s) after forgetting it", ssid, security)
		}
		return err
	}
	return nil
}

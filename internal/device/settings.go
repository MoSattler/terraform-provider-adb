package device

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Namespaces are the tables of Android's settings. Global settings are the device's; secure and
// system settings are each user's.
var Namespaces = []string{"global", "secure", "system"}

// Unset is what `settings get` prints for a setting that has no value. A setting whose value is
// this text can't be told apart from one without a value.
const Unset = "null"

// SettingKey matches the names of settings.
var SettingKey = regexp.MustCompile(`^[A-Za-z0-9_.:-]+$`)

// Setting returns a setting's value, and false if it has none.
func Setting(ctx context.Context, sh Shell, namespace string, user int64, key string) (string, bool, error) {
	out, err := sh.Run(ctx, "settings", "--user", strconv.FormatInt(user, 10), "get", namespace, key)
	if err != nil {
		return "", false, err
	}
	value := strings.TrimSuffix(out, "\n")
	return value, value != Unset, nil
}

// SetSetting gives a setting a value, or with set false removes its value, and checks that the
// device took it.
func SetSetting(ctx context.Context, sh Shell, namespace string, user int64, key, value string, set bool) error {
	args := []string{"settings", "--user", strconv.FormatInt(user, 10)}
	if set {
		args = append(args, "put", namespace, key, value)
	} else {
		args = append(args, "delete", namespace, key)
	}
	if _, err := sh.Run(ctx, args...); err != nil {
		return err
	}
	got, gotSet, err := Setting(ctx, sh, namespace, user, key)
	if err != nil {
		return err
	}
	if gotSet != set || (set && got != value) {
		return fmt.Errorf("%s setting %s for user %d is %q after the change", namespace, key, user, got)
	}
	return nil
}

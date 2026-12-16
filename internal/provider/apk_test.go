package provider

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestFetch(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	apk := []byte("an APK")
	sum := fmt.Sprintf("%x", sha256.Sum256(apk))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/app.apk" {
			http.NotFound(w, r)
			return
		}
		w.Write(apk)
	}))
	defer server.Close()

	file, err := fetch(ctx, server.URL+"/app.apk", sum)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(file); !bytes.Equal(got, apk) {
		t.Errorf("the file holds %q, want %q", got, apk)
	}
	os.Remove(file)

	// A file with another SHA-256 is refused, and nothing of it is left.
	if _, err := fetch(ctx, server.URL+"/app.apk", strings.Repeat("0", 64)); err == nil || !strings.Contains(err.Error(), sum) {
		t.Errorf("a file with another SHA-256: %v", err)
	}
	if _, err := fetch(ctx, server.URL+"/other.apk", sum); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("a file that isn't there: %v", err)
	}
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

package icewarp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRedactPasswords(t *testing.T) {
	in := []byte(`<commandparams><password>s3cret</password><email>a@b</email></commandparams>`)
	got := redactPasswords(in)
	if strings.Contains(got, "s3cret") {
		t.Fatalf("password leaked: %s", got)
	}
	if !strings.Contains(got, "<password>***</password>") {
		t.Fatalf("password not masked: %s", got)
	}
}

func TestIntrospectWritesRedactedFile(t *testing.T) {
	dir := t.TempDir()
	c := NewClient("http://x/", "admin@x", "pw", WithIntrospection(dir))

	ts := time.Date(2026, 6, 21, 13, 55, 16, 0, time.UTC)
	c.introspect(ts, "authenticate", "req", []byte(`<password>topsecret</password>`))

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("want 1 file, got %d", len(entries))
	}
	name := entries[0].Name()
	if !strings.HasSuffix(name, "-authenticate-req.log") || !strings.HasPrefix(name, "20260621T135516") {
		t.Errorf("unexpected filename %q", name)
	}
	body, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "topsecret") {
		t.Errorf("password leaked into introspection file: %s", body)
	}
}

func TestIntrospectDisabledByDefault(t *testing.T) {
	dir := t.TempDir()
	c := NewClient("http://x/", "admin@x", "pw") // no WithIntrospection
	c.introspectDir = "" // explicit: disabled
	c.introspect(time.Now(), "authenticate", "req", []byte("x"))

	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Errorf("introspection should be off, wrote %d files", len(entries))
	}
}

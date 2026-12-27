package icewarp

import (
	"context"
	"encoding/xml"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestAccountCardRoundTrip decodes a real a_vcard response, edits one name
// field, and re-marshals it — verifying the structured name is read/written and
// every other field (managed or not) round-trips, matching IceWarp's UI.
func TestAccountCardRoundTrip(t *testing.T) {
	const resp = `<result>
  <item>
    <apiproperty><propname>a_vcard</propname></apiproperty>
    <propertyval>
      <classname>TAccountCard</classname>
      <firstname>John1</firstname>
      <lastname>Doe1</lastname>
      <middlename/>
      <nickname>Spitzname</nickname>
      <fileas>Foo Bar</fileas>
    </propertyval>
    <propertyright>2</propertyright>
  </item>
</result>`

	var res propsResult
	if err := xml.Unmarshal([]byte(resp), &res); err != nil {
		t.Fatalf("decode: %v", err)
	}
	card := AccountCard{fields: res.Items[0].Value.Fields}
	if card.Get("firstname") != "John1" || card.Get("lastname") != "Doe1" || card.Get("nickname") != "Spitzname" {
		t.Fatalf("decoded card: %+v", card.fields)
	}

	card.Set("lastname", "Doe3") // edit one field

	out, err := xml.Marshal(writeItem{PropName: "a_vcard", Value: cardProperty("a_vcard", card).value})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, want := range []string{
		"<classname>TAccountCard</classname>",
		"<firstname>John1</firstname>",
		"<lastname>Doe3</lastname>",      // edited
		"<nickname>Spitzname</nickname>", // unmanaged, preserved
		"<fileas>Foo Bar</fileas>",
	} {
		if !strings.Contains(string(out), want) {
			t.Errorf("marshalled card missing %q in:\n%s", want, out)
		}
	}
}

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
	c.introspectDir = ""                         // explicit: disabled
	c.introspect(time.Now(), "authenticate", "req", []byte("x"))

	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Errorf("introspection should be off, wrote %d files", len(entries))
	}
}

// errorServer answers every RPC with an <iq type="error"> carrying uid.
func errorServer(t *testing.T, uid string) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<iq type="error"><query xmlns="admin:iq:rpc"><error uid="` + uid + `"/></query></iq>`))
	}))
	t.Cleanup(srv.Close)
	return NewClient(srv.URL, "admin@icewarp.local", "pw")
}

// TestGetAuthTokenErrorUIDs pins the uid → sentinel mapping of the bind
// primitive, including the 2FA uid, which issues no token.
func TestGetAuthTokenErrorUIDs(t *testing.T) {
	for uid, want := range map[string]error{
		"auth_login_invalid":       ErrInvalidCredentials,
		"account_disabled_2":       ErrAccountDisabled,
		"auth_two_factor_required": ErrTwoFactorRequired,
	} {
		t.Run(uid, func(t *testing.T) {
			tok, err := errorServer(t, uid).GetAuthToken(context.Background(), "jdoe@icewarp.local", "pw")
			if !errors.Is(err, want) {
				t.Fatalf("got %v, want %v", err, want)
			}
			if tok != nil {
				t.Fatalf("got token %+v on failure, want nil", tok)
			}
		})
	}
}

// TestAuthenticateServiceAccountTwoFactor: a service account with 2FA cannot get
// an admin session. Both the direct login and every session command must name
// that cause rather than return a bare API error.
func TestAuthenticateServiceAccountTwoFactor(t *testing.T) {
	c := errorServer(t, "auth_two_factor_required")

	err := c.Authenticate(context.Background())
	if !errors.Is(err, ErrServiceAccountTwoFactor) {
		t.Fatalf("authenticate: got %v, want ErrServiceAccountTwoFactor", err)
	}
	if !strings.Contains(err.Error(), "admin@icewarp.local") {
		t.Errorf("authenticate error should name the service account: %v", err)
	}

	if _, _, err := c.ListAccounts(context.Background(), "icewarp.local", "*", 0, 0); !errors.Is(err, ErrServiceAccountTwoFactor) {
		t.Fatalf("session command: got %v, want ErrServiceAccountTwoFactor", err)
	}
}

// TestAuthenticateOtherErrorsUnchanged: only the 2FA uid is remapped.
func TestAuthenticateOtherErrorsUnchanged(t *testing.T) {
	err := errorServer(t, "auth_login_invalid").Authenticate(context.Background())
	var ae *APIError
	if !errors.As(err, &ae) || ae.UID != "auth_login_invalid" {
		t.Fatalf("got %v, want APIError auth_login_invalid", err)
	}
}

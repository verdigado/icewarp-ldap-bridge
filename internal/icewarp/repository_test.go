package icewarp_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/verdigado/icewarp-ldap-bridge/internal/icewarp"
	"github.com/verdigado/icewarp-ldap-bridge/internal/users"
)

// These tests exercise the IceWarp repository against a fake admin-RPC endpoint
// (httptest), so the real client + XML marshaling run, but no live server is
// needed. Responses are keyed by command name; requests are recorded so we can
// assert the repository drives the API correctly.

var commandRE = regexp.MustCompile(`<commandname>([^<]+)</commandname>`)

type fakeServer struct {
	*httptest.Server
	mu        sync.Mutex
	requests  []string          // raw request bodies, in order
	responses map[string]string // command -> inner <query> payload
}

func newFakeServer(t *testing.T, responses map[string]string) *fakeServer {
	t.Helper()
	fs := &fakeServer{responses: responses}
	fs.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		cmd := ""
		if m := commandRE.FindStringSubmatch(string(body)); m != nil {
			cmd = m[1]
		}

		fs.mu.Lock()
		fs.requests = append(fs.requests, string(body))
		payload, ok := fs.responses[cmd]
		fs.mu.Unlock()

		w.Header().Set("Content-Type", "application/xml")
		if !ok {
			payload = "<result>1</result>" // default: write succeeded
		}
		// Failures are signalled by iq/@type="error", not by the payload.
		respType := "result"
		if strings.HasPrefix(strings.TrimSpace(payload), "<error") {
			respType = "error"
		}
		// sid attribute is required so session commands can authenticate.
		_, _ = io.WriteString(w, `<iq type="`+respType+`" sid="TESTSID"><query xmlns="admin:iq:rpc">`+payload+`</query></iq>`)
	}))
	t.Cleanup(fs.Close)
	return fs
}

// requestFor returns the recorded request body for a command, or "".
func (fs *fakeServer) requestFor(cmd string) string {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	for _, body := range fs.requests {
		if strings.Contains(body, "<commandname>"+cmd+"</commandname>") {
			return body
		}
	}
	return ""
}

func newRepo(t *testing.T, responses map[string]string) (*icewarp.Repository, *fakeServer) {
	fs := newFakeServer(t, responses)
	client := icewarp.NewClient(fs.URL, "admin@icewarp.local", "secret")
	return icewarp.NewRepository(client, "icewarp.local"), fs
}

func TestRepositoryCreate(t *testing.T) {
	repo, fs := newRepo(t, nil) // all writes default to success
	err := repo.Create(context.Background(), users.User{
		Username:    "jdoe",
		DisplayName: "John Doe",
		GivenName:   "John",
		Surname:     "Doe",
		Password:    "pw",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	create := fs.requestFor("createaccount")
	if create == "" {
		t.Fatal("no createaccount request recorded")
	}
	for _, want := range []string{
		"<domainstr>icewarp.local</domainstr>",
		"<propname>u_mailbox</propname></apiproperty><propertyval><classname>TPropertyString</classname><val>jdoe</val>",
		"<propname>u_type</propname></apiproperty><propertyval><classname>TPropertyString</classname><val>0</val>",
		"<propname>u_name</propname></apiproperty><propertyval><classname>TPropertyString</classname><val>John Doe</val>",
		"<propname>a_name</propname></apiproperty><propertyval><classname>TAccountName</classname><name>John</name><surname>Doe</surname>",
	} {
		if !strings.Contains(create, want) {
			t.Errorf("createaccount request missing %q\n got: %s", want, create)
		}
	}

	pw := fs.requestFor("setaccountpassword")
	if !strings.Contains(pw, "<accountemail>jdoe@icewarp.local</accountemail>") || !strings.Contains(pw, "<password>pw</password>") {
		t.Errorf("setaccountpassword request wrong: %s", pw)
	}
}

func TestRepositoryGet(t *testing.T) {
	repo, _ := newRepo(t, map[string]string{
		"getaccountproperties": propsResult(map[string]string{
			"u_name":            `<classname>TPropertyString</classname><val>John Doe</val>`,
			"a_name":            `<classname>TAccountName</classname><name>John</name><surname>Doe</surname>`,
			"u_accountdisabled": `<classname>TPropertyString</classname><val>0</val>`,
		}),
	})

	u, err := repo.Get(context.Background(), "jdoe")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if u.Username != "jdoe" || u.DisplayName != "John Doe" || u.GivenName != "John" ||
		u.Surname != "Doe" || u.Email != "jdoe@icewarp.local" || u.Disabled {
		t.Fatalf("get: unexpected user %+v", u)
	}
	if u.Password != "" {
		t.Error("get must not return a password")
	}
}

func TestRepositoryGetNotFound(t *testing.T) {
	repo, _ := newRepo(t, map[string]string{
		"getaccountproperties": `<error uid="account_invalid"/>`,
	})
	if _, err := repo.Get(context.Background(), "ghost"); !errors.Is(err, users.ErrNotFound) {
		t.Fatalf("get missing: got %v, want ErrNotFound", err)
	}
}

func TestRepositoryListPrefix(t *testing.T) {
	repo, fs := newRepo(t, map[string]string{
		"getaccountsinfolist": `<result>` +
			account("John Doe", "jdoe@icewarp.local", 0) +
			account("Front Desk", "desk@icewarp.local", 7) + // not a user account
			`<offset>0</offset><overallcount>2</overallcount></result>`,
		"getaccountproperties": propsResult(map[string]string{
			"a_name": `<classname>TAccountName</classname><name>John</name><surname>Doe</surname>`,
		}),
	})

	list, err := repo.List(context.Background(), users.Query{UsernamePrefix: "j"})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 || list[0].Username != "jdoe" || list[0].GivenName != "John" || list[0].Surname != "Doe" {
		t.Fatalf("list: unexpected %+v", list)
	}
	if req := fs.requestFor("getaccountsinfolist"); !strings.Contains(req, "<namemask>j*</namemask>") {
		t.Errorf("list namemask not pushed down: %s", req)
	}
}

func TestRepositoryAuthenticate(t *testing.T) {
	cases := []struct {
		name    string
		payload string
		want    error
	}{
		{"valid", `<result><authtoken>ABC123</authtoken></result>`, nil},
		{"wrong-password", `<error uid="auth_login_invalid"/>`, users.ErrInvalidCredentials},
		{"disabled", `<error uid="account_disabled_2"/>`, users.ErrInvalidCredentials},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo, _ := newRepo(t, map[string]string{"getauthtoken": tc.payload})
			err := repo.Authenticate(context.Background(), "jdoe", "pw")
			if !errors.Is(err, tc.want) {
				t.Fatalf("authenticate: got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestRepositoryDelete(t *testing.T) {
	repo, fs := newRepo(t, nil)
	if err := repo.Delete(context.Background(), "jdoe"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if req := fs.requestFor("deleteaccounts"); !strings.Contains(req, "<item>jdoe@icewarp.local</item>") {
		t.Errorf("deleteaccounts request wrong: %s", req)
	}
}

// --- response builders ---

func propsResult(props map[string]string) string {
	var b strings.Builder
	b.WriteString("<result>")
	for name, val := range props {
		b.WriteString("<item><apiproperty><propname>" + name + "</propname></apiproperty><propertyval>" + val + "</propertyval></item>")
	}
	b.WriteString("</result>")
	return b.String()
}

func account(name, email string, accountType int) string {
	return "<item><name>" + name + "</name><email>" + email + "</email>" +
		"<accounttype>" + itoa(accountType) + "</accounttype>" +
		"<accountstate><classname>TAccountState</classname><state>0</state></accountstate></item>"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	return string(rune('0' + n))
}

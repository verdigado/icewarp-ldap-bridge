package icewarp

import (
	"context"
	"errors"
	"testing"

	"github.com/verdigado/icewarp-ldap-bridge/internal/users"
)

// These tests verify the repository's mapping logic by injecting a mock client
// and asserting how it is driven — not by going over HTTP (that is the client's
// own concern, covered by its e2e test).

// mockClient records the calls the repository makes and returns canned results.
type mockClient struct {
	authEmail, authPassword string
	authResult              *AuthToken
	authErr                 error

	getProps Properties
	getErr   error

	listMask     string
	listAccounts []Account
	listTotal    int

	createDomain string
	createProps  []WriteProperty

	pwEmail, pwPassword string
	pwIgnore            bool

	setEmail string
	setProps []WriteProperty

	deleteDomain string
	deleteEmails []string
}

func (m *mockClient) GetAuthToken(_ context.Context, email, password string) (*AuthToken, error) {
	m.authEmail, m.authPassword = email, password
	if m.authErr != nil {
		return nil, m.authErr
	}
	if m.authResult != nil {
		return m.authResult, nil
	}
	return &AuthToken{Token: "ok"}, nil
}

func (m *mockClient) GetAccountProperties(_ context.Context, _ string, _ ...string) (Properties, error) {
	return m.getProps, m.getErr
}

func (m *mockClient) ListAccounts(_ context.Context, _, nameMask string, _, _ int) ([]Account, int, error) {
	m.listMask = nameMask
	return m.listAccounts, m.listTotal, nil
}

func (m *mockClient) CreateAccount(_ context.Context, domain string, props ...WriteProperty) error {
	m.createDomain, m.createProps = domain, props
	return nil
}

func (m *mockClient) SetAccountPassword(_ context.Context, email, password string, ignorePolicy bool) error {
	m.pwEmail, m.pwPassword, m.pwIgnore = email, password, ignorePolicy
	return nil
}

func (m *mockClient) SetAccountProperties(_ context.Context, email string, props ...WriteProperty) error {
	m.setEmail, m.setProps = email, props
	return nil
}

func (m *mockClient) DeleteAccounts(_ context.Context, domain string, emails ...string) error {
	m.deleteDomain, m.deleteEmails = domain, emails
	return nil
}

func newRepo(client accountAPI) *Repository {
	return &Repository{client: client, domain: "icewarp.local"}
}

func TestRepositoryCreate(t *testing.T) {
	mock := &mockClient{}
	err := newRepo(mock).Create(context.Background(), users.User{
		Username:    "jdoe",
		DisplayName: "John Doe",
		GivenName:   "John",
		Surname:     "Doe",
		Password:    "pw",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	if mock.createDomain != "icewarp.local" {
		t.Errorf("create domain: got %q", mock.createDomain)
	}
	assertStringProp(t, mock.createProps, "u_mailbox", "jdoe")
	assertStringProp(t, mock.createProps, "u_type", "0")
	assertStringProp(t, mock.createProps, "u_name", "John Doe")
	if v, ok := propByName(mock.createProps, "a_name"); !ok || v.given != "John" || v.surname != "Doe" {
		t.Errorf("a_name prop: got %+v (present=%v)", v, ok)
	}

	// Password goes through the dedicated command, with policy bypassed.
	if mock.pwEmail != "jdoe@icewarp.local" || mock.pwPassword != "pw" || !mock.pwIgnore {
		t.Errorf("setpassword: got %q %q ignore=%v", mock.pwEmail, mock.pwPassword, mock.pwIgnore)
	}
}

func TestRepositoryCreateWithoutPassword(t *testing.T) {
	mock := &mockClient{}
	if err := newRepo(mock).Create(context.Background(), users.User{Username: "jdoe"}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if mock.pwEmail != "" {
		t.Errorf("setpassword should not be called without a password, got %q", mock.pwEmail)
	}
}

func TestRepositoryGet(t *testing.T) {
	mock := &mockClient{getProps: Properties{
		"u_name":            {Class: "TPropertyString", Val: "John Doe"},
		"a_name":            {Class: "TAccountName", Name: "John", Surname: "Doe"},
		"u_accountdisabled": {Class: "TPropertyString", Val: "0"},
	}}

	u, err := newRepo(mock).Get(context.Background(), "jdoe")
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
	mock := &mockClient{getErr: &APIError{UID: "account_invalid"}}
	if _, err := newRepo(mock).Get(context.Background(), "ghost"); !errors.Is(err, users.ErrNotFound) {
		t.Fatalf("get missing: got %v, want ErrNotFound", err)
	}
}

func TestRepositoryListPrefix(t *testing.T) {
	mock := &mockClient{
		listAccounts: []Account{
			{Name: "John Doe", Email: "jdoe@icewarp.local", AccountType: 0},
			{Name: "Front Desk", Email: "desk@icewarp.local", AccountType: 7}, // not a user
		},
		listTotal: 2,
		getProps:  Properties{"a_name": {Class: "TAccountName", Name: "John", Surname: "Doe"}},
	}

	list, err := newRepo(mock).List(context.Background(), users.Query{UsernamePrefix: "j"})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if mock.listMask != "j*" {
		t.Errorf("namemask pushdown: got %q, want %q", mock.listMask, "j*")
	}
	if len(list) != 1 || list[0].Username != "jdoe" || list[0].GivenName != "John" || list[0].Surname != "Doe" {
		t.Fatalf("list: unexpected %+v", list)
	}
}

func TestRepositoryListExactUsesGet(t *testing.T) {
	mock := &mockClient{getProps: Properties{"u_name": {Class: "TPropertyString", Val: "John Doe"}}}
	list, err := newRepo(mock).List(context.Background(), users.Query{Username: "jdoe"})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if mock.listMask != "" {
		t.Errorf("exact lookup should not call ListAccounts (mask=%q)", mock.listMask)
	}
	if len(list) != 1 || list[0].Username != "jdoe" {
		t.Fatalf("list exact: unexpected %+v", list)
	}
}

func TestRepositoryAuthenticate(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want error
	}{
		{"valid", nil, nil},
		{"wrong-password", ErrInvalidCredentials, users.ErrInvalidCredentials},
		{"disabled", ErrAccountDisabled, users.ErrInvalidCredentials},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mock := &mockClient{authErr: tc.err}
			err := newRepo(mock).Authenticate(context.Background(), "jdoe", "pw")
			if !errors.Is(err, tc.want) {
				t.Fatalf("authenticate: got %v, want %v", err, tc.want)
			}
			if mock.authEmail != "jdoe@icewarp.local" {
				t.Errorf("authenticate email: got %q", mock.authEmail)
			}
		})
	}
}

// TestRepositoryUpdateSurnameOnly is the regression for the Keycloak lastName
// edit: only the surname changes, and the (stale) display name Keycloak echoes
// back must not be rewritten — otherwise IceWarp's u_name<->a_name coupling
// reverts the surname.
func TestRepositoryUpdateSurnameOnly(t *testing.T) {
	mock := &mockClient{getProps: Properties{
		"u_name":            {Class: "TPropertyString", Val: "John Doe2"},
		"a_name":            {Class: "TAccountName", Name: "John", Surname: "Doe2"},
		"u_accountdisabled": {Class: "TPropertyString", Val: "0"},
	}}

	err := newRepo(mock).Update(context.Background(), users.User{
		Username:    "jdoe",
		DisplayName: "John Doe2", // unchanged, as Keycloak resends it
		GivenName:   "John",
		Surname:     "Doe3", // the only real change
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}

	if v, ok := propByName(mock.setProps, "a_name"); !ok || v.given != "John" || v.surname != "Doe3" {
		t.Errorf("a_name prop: got %+v (present=%v), want John/Doe3", v, ok)
	}
	if _, ok := propByName(mock.setProps, "u_name"); ok {
		t.Error("u_name must not be written when only the surname changed (avoids clobbering a_name)")
	}
}

// TestRepositoryUpdateDisplayNameOnly is the converse: a genuine display-name
// change is written even though given/surname are unchanged.
func TestRepositoryUpdateDisplayNameOnly(t *testing.T) {
	mock := &mockClient{getProps: Properties{
		"u_name":            {Class: "TPropertyString", Val: "John Doe"},
		"a_name":            {Class: "TAccountName", Name: "John", Surname: "Doe"},
		"u_accountdisabled": {Class: "TPropertyString", Val: "0"},
	}}

	err := newRepo(mock).Update(context.Background(), users.User{
		Username:    "jdoe",
		DisplayName: "Johnny D",
		GivenName:   "John",
		Surname:     "Doe",
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}

	assertStringProp(t, mock.setProps, "u_name", "Johnny D")
	if _, ok := propByName(mock.setProps, "a_name"); ok {
		t.Error("a_name must not be written when given/surname are unchanged")
	}
}

// TestRepositoryUpdateNoChange writes nothing when nothing changed.
func TestRepositoryUpdateNoChange(t *testing.T) {
	mock := &mockClient{getProps: Properties{
		"u_name":            {Class: "TPropertyString", Val: "John Doe"},
		"a_name":            {Class: "TAccountName", Name: "John", Surname: "Doe"},
		"u_accountdisabled": {Class: "TPropertyString", Val: "0"},
	}}

	err := newRepo(mock).Update(context.Background(), users.User{
		Username:    "jdoe",
		DisplayName: "John Doe",
		GivenName:   "John",
		Surname:     "Doe",
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if mock.setProps != nil {
		t.Errorf("no-op update must not call SetAccountProperties, got %+v", mock.setProps)
	}
}

func TestRepositorySetPassword(t *testing.T) {
	mock := &mockClient{}
	if err := newRepo(mock).SetPassword(context.Background(), "jdoe", "new"); err != nil {
		t.Fatalf("set password: %v", err)
	}
	if mock.pwEmail != "jdoe@icewarp.local" || mock.pwPassword != "new" || !mock.pwIgnore {
		t.Errorf("setpassword: got %q %q ignore=%v", mock.pwEmail, mock.pwPassword, mock.pwIgnore)
	}
}

func TestRepositoryDelete(t *testing.T) {
	mock := &mockClient{}
	if err := newRepo(mock).Delete(context.Background(), "jdoe"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if mock.deleteDomain != "icewarp.local" || len(mock.deleteEmails) != 1 || mock.deleteEmails[0] != "jdoe@icewarp.local" {
		t.Errorf("delete: domain %q emails %v", mock.deleteDomain, mock.deleteEmails)
	}
}

// --- helpers (internal test: can read WriteProperty internals) ---

func propByName(props []WriteProperty, name string) (propertyValue, bool) {
	for _, p := range props {
		if p.propName == name {
			return p.value, true
		}
	}
	return propertyValue{}, false
}

func assertStringProp(t *testing.T, props []WriteProperty, name, want string) {
	t.Helper()
	v, ok := propByName(props, name)
	if !ok || v.class != "TPropertyString" || v.val != want {
		t.Errorf("prop %s: got %+v (present=%v), want TPropertyString=%q", name, v, ok, want)
	}
}

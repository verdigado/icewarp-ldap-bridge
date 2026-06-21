package icewarp

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/verdigado/icewarp-ldap-bridge/internal/users"
)

// Per-operation timeouts. Bind is generous because bad credentials are tarpitted
// ~25-30s server-side (see docs/icewarp-api.md).
const (
	repoBindTimeout = 90 * time.Second
	repoOpTimeout   = 30 * time.Second
)

// accountAPI is the slice of the IceWarp client the repository depends on. The
// repository takes it (satisfied by *Client) rather than the concrete type, so
// tests can inject a mock and verify how the client is driven.
type accountAPI interface {
	GetAuthToken(ctx context.Context, email, password string) (*AuthToken, error)
	GetAccountProperties(ctx context.Context, email string, props ...string) (Properties, error)
	ListAccounts(ctx context.Context, domain, nameMask string, offset, count int) ([]Account, int, error)
	CreateAccount(ctx context.Context, domain string, props ...WriteProperty) error
	SetAccountPassword(ctx context.Context, email, password string, ignorePolicy bool) error
	SetAccountProperties(ctx context.Context, email string, props ...WriteProperty) error
	DeleteAccounts(ctx context.Context, domain string, emails ...string) error
}

var _ accountAPI = (*Client)(nil)

// Repository is a users.Repository backed by the IceWarp admin RPC API. It maps
// a username to the account "<username>@<domain>" and keeps no LDAP knowledge.
type Repository struct {
	client accountAPI
	domain string
}

var _ users.Repository = (*Repository)(nil)

// NewRepository returns an IceWarp-backed user repository for a mail domain.
func NewRepository(client *Client, domain string) *Repository {
	return &Repository{client: client, domain: domain}
}

func (r *Repository) email(username string) string { return username + "@" + r.domain }

func (r *Repository) Authenticate(ctx context.Context, username, password string) error {
	ctx, cancel := context.WithTimeout(ctx, repoBindTimeout)
	defer cancel()

	if _, err := r.client.GetAuthToken(ctx, r.email(username), password); err != nil {
		if errors.Is(err, ErrInvalidCredentials) || errors.Is(err, ErrAccountDisabled) {
			return users.ErrInvalidCredentials
		}
		return err
	}
	return nil
}

func (r *Repository) Get(ctx context.Context, username string) (users.User, error) {
	ctx, cancel := context.WithTimeout(ctx, repoOpTimeout)
	defer cancel()
	return r.fetch(ctx, username)
}

func (r *Repository) List(ctx context.Context, q users.Query) ([]users.User, error) {
	ctx, cancel := context.WithTimeout(ctx, repoOpTimeout)
	defer cancel()

	// Exact-username lookup is a single read.
	if q.Username != "" {
		u, err := r.fetch(ctx, q.Username)
		if errors.Is(err, users.ErrNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return []users.User{u}, nil
	}

	mask := "*"
	if q.UsernamePrefix != "" {
		mask = q.UsernamePrefix + "*"
	}
	accounts, err := r.listAll(ctx, mask)
	if err != nil {
		return nil, err
	}

	out := make([]users.User, 0, len(accounts))
	for _, a := range accounts {
		if a.AccountType != 0 { // users only
			continue
		}
		username := localPart(a.Email)
		u := users.User{
			Username:    username,
			DisplayName: a.Name,
			Email:       a.Email,
			Disabled:    a.Disabled(),
		}
		// IceWarp's list omits given/surname; fetch them per user.
		if p, err := r.client.GetAccountProperties(ctx, a.Email, "a_name"); err == nil {
			u.GivenName = p["a_name"].Name
			u.Surname = p["a_name"].Surname
		}
		out = append(out, u)
	}
	return out, nil
}

func (r *Repository) Create(ctx context.Context, u users.User) error {
	ctx, cancel := context.WithTimeout(ctx, repoOpTimeout)
	defer cancel()

	props := []WriteProperty{
		StringProperty("u_mailbox", u.Username),
		StringProperty("u_type", "0"),
	}
	if u.DisplayName != "" {
		props = append(props, StringProperty("u_name", u.DisplayName))
	}
	if u.GivenName != "" || u.Surname != "" {
		props = append(props, AccountNameProperty("a_name", u.GivenName, u.Surname))
	}
	if err := r.client.CreateAccount(ctx, r.domain, props...); err != nil {
		return mapRepoError(err)
	}
	if u.Password != "" {
		if err := r.client.SetAccountPassword(ctx, r.email(u.Username), u.Password, true); err != nil {
			return mapRepoError(err)
		}
	}
	if u.Disabled {
		if err := r.client.SetAccountProperties(ctx, r.email(u.Username), StringProperty("u_accountdisabled", "1")); err != nil {
			return mapRepoError(err)
		}
	}
	return nil
}

func (r *Repository) Update(ctx context.Context, u users.User) error {
	ctx, cancel := context.WithTimeout(ctx, repoOpTimeout)
	defer cancel()

	// Read the current account and write only the properties that changed.
	// IceWarp couples a_name and u_name: writing a_name (given/surname)
	// recomposes u_name into "Given Family" (see docs/icewarp-api.md). So
	// always rewriting u_name with the display name — which Keycloak echoes
	// back unchanged (and stale) on every modify, even when only sn changed —
	// would clobber the new given/surname. Writing just the diff avoids that.
	cur, err := r.fetch(ctx, u.Username)
	if err != nil {
		return err // fetch already maps account_invalid to users.ErrNotFound
	}

	var props []WriteProperty
	if u.GivenName != cur.GivenName || u.Surname != cur.Surname {
		props = append(props, AccountNameProperty("a_name", u.GivenName, u.Surname))
	}
	if u.DisplayName != "" && u.DisplayName != cur.DisplayName {
		props = append(props, StringProperty("u_name", u.DisplayName))
	}
	if u.Disabled != cur.Disabled {
		disabled := "0"
		if u.Disabled {
			disabled = "1"
		}
		props = append(props, StringProperty("u_accountdisabled", disabled))
	}
	if len(props) == 0 {
		return nil
	}
	if err := r.client.SetAccountProperties(ctx, r.email(u.Username), props...); err != nil {
		return mapRepoError(err)
	}
	return nil
}

func (r *Repository) SetPassword(ctx context.Context, username, password string) error {
	ctx, cancel := context.WithTimeout(ctx, repoOpTimeout)
	defer cancel()
	if err := r.client.SetAccountPassword(ctx, r.email(username), password, true); err != nil {
		return mapRepoError(err)
	}
	return nil
}

func (r *Repository) Delete(ctx context.Context, username string) error {
	ctx, cancel := context.WithTimeout(ctx, repoOpTimeout)
	defer cancel()
	if err := r.client.DeleteAccounts(ctx, r.domain, r.email(username)); err != nil {
		return mapRepoError(err)
	}
	return nil
}

// fetch reads a user's properties without applying its own timeout (the caller
// sets one).
func (r *Repository) fetch(ctx context.Context, username string) (users.User, error) {
	props, err := r.client.GetAccountProperties(ctx, r.email(username), "u_name", "a_name", "u_accountdisabled")
	if err != nil {
		return users.User{}, mapRepoError(err)
	}
	return users.User{
		Username:    username,
		DisplayName: props["u_name"].Val,
		GivenName:   props["a_name"].Name,
		Surname:     props["a_name"].Surname,
		Email:       r.email(username),
		Disabled:    props["u_accountdisabled"].Val == "1",
	}, nil
}

func (r *Repository) listAll(ctx context.Context, mask string) ([]Account, error) {
	const pageSize = 250
	var all []Account
	for offset := 0; ; {
		page, total, err := r.client.ListAccounts(ctx, r.domain, mask, offset, pageSize)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		offset += len(page)
		if len(page) == 0 || offset >= total {
			return all, nil
		}
	}
}

func localPart(email string) string {
	local, _, _ := strings.Cut(email, "@")
	return local
}

// mapRepoError translates IceWarp API errors into users sentinel errors.
func mapRepoError(err error) error {
	var ae *APIError
	if errors.As(err, &ae) && ae.UID == "account_invalid" {
		return users.ErrNotFound
	}
	return err
}

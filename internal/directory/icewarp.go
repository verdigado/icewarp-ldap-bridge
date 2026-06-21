package directory

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/verdigado/icewarp-ldap-bridge/internal/icewarp"
)

// Default per-operation timeouts. The bind path is generous because the IceWarp
// API tarpits bad credentials for ~25-30s (see docs/icewarp-api.md).
const (
	defaultBindTimeout = 90 * time.Second
	defaultOpTimeout   = 30 * time.Second
)

// IceWarpConfig configures the IceWarp-backed Directory.
type IceWarpConfig struct {
	// Domain is the IceWarp mail domain accounts live in, e.g. "icewarp.local".
	Domain string
	// UserBaseDN is the LDAP base under which users are exposed, e.g.
	// "ou=people,dc=icewarp,dc=local". A user with mailbox "jdoe" is presented
	// as "uid=jdoe,<UserBaseDN>".
	UserBaseDN string
	// BindTimeout / OpTimeout override the defaults; zero uses the default.
	BindTimeout time.Duration
	OpTimeout   time.Duration
}

// IceWarp is a Directory backed by the IceWarp admin RPC API. It maps the LDAP
// view the bridge serves (users under UserBaseDN keyed by uid) onto IceWarp
// accounts addressed by email. Filters and scopes that the IceWarp search can't
// express are honored by post-filtering in Go (per docs/icewarp-api.md).
type IceWarp struct {
	client      *icewarp.Client
	domain      string
	baseDN      string // as configured, used to build returned DNs
	baseDNNorm  string // normalized, used for matching
	bindTimeout time.Duration
	opTimeout   time.Duration
}

var _ Directory = (*IceWarp)(nil)

// NewIceWarp builds an IceWarp-backed Directory over an authenticated client.
func NewIceWarp(client *icewarp.Client, cfg IceWarpConfig) *IceWarp {
	bind, op := cfg.BindTimeout, cfg.OpTimeout
	if bind == 0 {
		bind = defaultBindTimeout
	}
	if op == 0 {
		op = defaultOpTimeout
	}
	return &IceWarp{
		client:      client,
		domain:      cfg.Domain,
		baseDN:      cfg.UserBaseDN,
		baseDNNorm:  normalizeDN(cfg.UserBaseDN),
		bindTimeout: bind,
		opTimeout:   op,
	}
}

// Bind validates a user's password via getauthtoken. A wrong password, unknown
// account or disabled account all map to ErrInvalidCredentials.
func (d *IceWarp) Bind(dn, password string) error {
	local, ok := d.localPart(dn)
	if !ok {
		return ErrInvalidCredentials
	}
	ctx, cancel := context.WithTimeout(context.Background(), d.bindTimeout)
	defer cancel()

	if _, err := d.client.GetAuthToken(ctx, d.email(local), password); err != nil {
		if errors.Is(err, icewarp.ErrInvalidCredentials) || errors.Is(err, icewarp.ErrAccountDisabled) {
			return ErrInvalidCredentials
		}
		return err
	}
	return nil
}

// Add provisions a new account. The uid RDN becomes the mailbox; cn maps to the
// display name, givenName/sn to the account name, and userPassword (if present)
// is set as the password.
func (d *IceWarp) Add(e Entry) error {
	local, ok := d.localPart(e.DN)
	if !ok {
		return fmt.Errorf("icewarp: unsupported DN for add: %q", e.DN)
	}
	attrs := lowerKeys(e.Attributes)

	props := []icewarp.WriteProperty{
		icewarp.StringProperty("u_mailbox", local),
		icewarp.StringProperty("u_type", "0"),
	}
	if cn := first(attrs["cn"]); cn != "" {
		props = append(props, icewarp.StringProperty("u_name", cn))
	}
	if given, surname := first(attrs["givenname"]), first(attrs["sn"]); given != "" || surname != "" {
		props = append(props, icewarp.AccountNameProperty("a_name", given, surname))
	}

	ctx, cancel := context.WithTimeout(context.Background(), d.opTimeout)
	defer cancel()

	if err := d.client.CreateAccount(ctx, d.domain, props...); err != nil {
		return mapError(err)
	}
	if pw := first(attrs["userpassword"]); pw != "" {
		if err := d.client.SetAccountPassword(ctx, d.email(local), pw, true); err != nil {
			return mapError(err)
		}
	}
	return nil
}

// Search lists the domain's user accounts, presents each as an LDAP entry, and
// returns those within scope of baseDN that satisfy filter. Survivors are
// enriched with givenName/sn (one extra read per match).
func (d *IceWarp) Search(baseDN string, scope Scope, filter string) ([]Entry, error) {
	ctx, cancel := context.WithTimeout(context.Background(), d.opTimeout)
	defer cancel()

	accounts, err := d.listAll(ctx)
	if err != nil {
		return nil, err
	}

	base := normalizeDN(baseDN)
	var out []Entry
	for _, a := range accounts {
		if a.AccountType != 0 { // users only (0); skip public folders/resources
			continue
		}
		e := d.baseEntry(a)
		if !inScope(normalizeDN(e.DN), base, scope) || !matchFilter(filter, e) {
			continue
		}
		d.enrich(ctx, e)
		out = append(out, e)
	}
	return out, nil
}

// Modify applies attribute changes. userPassword is written via the password
// command; cn maps to the display name and givenName/sn to the account name
// (merged with the current value when only one side changes). Other attributes
// are ignored.
func (d *IceWarp) Modify(dn string, mods []Modification) error {
	local, ok := d.localPart(dn)
	if !ok {
		return ErrNoSuchObject
	}
	email := d.email(local)

	ctx, cancel := context.WithTimeout(context.Background(), d.opTimeout)
	defer cancel()

	var props []icewarp.WriteProperty
	var newGiven, newSurname *string
	for _, m := range mods {
		switch strings.ToLower(m.Attr) {
		case "userpassword":
			if m.Op != ModDelete {
				if err := d.client.SetAccountPassword(ctx, email, first(m.Values), true); err != nil {
					return mapError(err)
				}
			}
		case "cn":
			props = append(props, icewarp.StringProperty("u_name", first(m.Values)))
		case "givenname":
			v := first(m.Values)
			newGiven = &v
		case "sn":
			v := first(m.Values)
			newSurname = &v
		}
	}

	if newGiven != nil || newSurname != nil {
		given, surname := d.currentName(ctx, email)
		if newGiven != nil {
			given = *newGiven
		}
		if newSurname != nil {
			surname = *newSurname
		}
		props = append(props, icewarp.AccountNameProperty("a_name", given, surname))
	}

	if len(props) > 0 {
		if err := d.client.SetAccountProperties(ctx, email, props...); err != nil {
			return mapError(err)
		}
	}
	return nil
}

// Delete removes the account named by the DN's uid.
func (d *IceWarp) Delete(dn string) error {
	local, ok := d.localPart(dn)
	if !ok {
		return ErrNoSuchObject
	}
	ctx, cancel := context.WithTimeout(context.Background(), d.opTimeout)
	defer cancel()

	if err := d.client.DeleteAccounts(ctx, d.domain, d.email(local)); err != nil {
		return mapError(err)
	}
	return nil
}

// --- helpers ---

// listAll pages through every account in the domain.
func (d *IceWarp) listAll(ctx context.Context) ([]icewarp.Account, error) {
	const pageSize = 250
	var all []icewarp.Account
	for offset := 0; ; {
		page, total, err := d.client.ListAccounts(ctx, d.domain, "*", offset, pageSize)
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

// baseEntry builds an LDAP entry from list-level account data (no extra reads).
func (d *IceWarp) baseEntry(a icewarp.Account) Entry {
	local := localPartOfEmail(a.Email)
	attrs := map[string][]string{
		"objectclass": {"top", "person", "organizationalPerson", "inetOrgPerson"},
		"uid":         {local},
		"mail":        {a.Email},
	}
	if a.Name != "" {
		attrs["cn"] = []string{a.Name}
	}
	return Entry{DN: "uid=" + local + "," + d.baseDN, Attributes: attrs}
}

// enrich adds givenName/sn to an entry from the account's a_name property.
func (d *IceWarp) enrich(ctx context.Context, e Entry) {
	given, surname := d.currentName(ctx, d.email(first(e.Attributes["uid"])))
	if given != "" {
		e.Attributes["givenname"] = []string{given}
	}
	if surname != "" {
		e.Attributes["sn"] = []string{surname}
	}
}

// currentName reads the account's givenName/surname (best effort).
func (d *IceWarp) currentName(ctx context.Context, email string) (given, surname string) {
	props, err := d.client.GetAccountProperties(ctx, email, "a_name")
	if err != nil {
		return "", ""
	}
	p := props["a_name"]
	return p.Name, p.Surname
}

// localPart extracts the uid RDN value from a DN directly under UserBaseDN.
func (d *IceWarp) localPart(dn string) (string, bool) {
	norm := normalizeDN(dn)
	suffix := "," + d.baseDNNorm
	if !strings.HasSuffix(norm, suffix) {
		return "", false
	}
	rdn := norm[:len(norm)-len(suffix)]
	attr, val, ok := strings.Cut(rdn, "=")
	if !ok || attr != "uid" || val == "" || strings.Contains(val, ",") {
		return "", false
	}
	return val, true
}

func (d *IceWarp) email(local string) string { return local + "@" + d.domain }

func localPartOfEmail(email string) string {
	local, _, _ := strings.Cut(email, "@")
	return local
}

func first(vals []string) string {
	if len(vals) > 0 {
		return vals[0]
	}
	return ""
}

func lowerKeys(in map[string][]string) map[string][]string {
	out := make(map[string][]string, len(in))
	for k, v := range in {
		out[strings.ToLower(k)] = v
	}
	return out
}

// mapError translates IceWarp API errors into directory sentinel errors.
func mapError(err error) error {
	var ae *icewarp.APIError
	if errors.As(err, &ae) && ae.UID == "account_invalid" {
		return ErrNoSuchObject
	}
	return err
}

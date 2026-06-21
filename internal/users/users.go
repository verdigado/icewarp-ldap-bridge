// Package users defines the bridge's domain model and the repository interface
// its backends implement. This is the persistence seam: a Repository stores and
// retrieves users and validates passwords, in domain terms only. All LDAP
// concerns — DNs, object classes, filters, scopes — live in the ldapserver
// layer, so a repository never sees them.
package users

import (
	"context"
	"errors"
)

// Repository errors. Backends return these; the LDAP layer maps them to result
// codes.
var (
	ErrNotFound           = errors.New("users: not found")
	ErrAlreadyExists      = errors.New("users: already exists")
	ErrInvalidCredentials = errors.New("users: invalid credentials")
)

// User is the domain object the bridge serves. It is backend-agnostic: the
// memory and IceWarp repositories both speak in terms of it.
type User struct {
	// Username is the unique key (LDAP uid / IceWarp mailbox local part).
	Username string
	// DisplayName is the human-readable name (LDAP cn / IceWarp card fileas).
	DisplayName string
	GivenName   string // LDAP givenName / IceWarp card firstname
	Surname     string // LDAP sn / IceWarp card lastname
	MiddleName  string // LDAP initials / IceWarp card middlename
	Nickname    string // LDAP displayName / IceWarp card nickname
	Suffix      string // LDAP generationQualifier / IceWarp card suffix
	Title       string // LDAP personalTitle / IceWarp card title (honorific)
	Email       string // LDAP mail
	Disabled    bool

	// Password is write-only: set it on Create; reads never populate it.
	Password string
}

// Query narrows a List. The fields are pushdown hints — a backend uses them to
// fetch less, but callers must not assume the result is already exact (the LDAP
// layer applies the full filter afterward). An empty Query lists everyone.
type Query struct {
	Username       string // exact username
	UsernamePrefix string // username prefix
}

// Repository is the persistence backend for users.
type Repository interface {
	// Authenticate validates a username/password, returning
	// ErrInvalidCredentials on any failure (wrong password, unknown, disabled).
	Authenticate(ctx context.Context, username, password string) error
	// Get returns one user by username, or ErrNotFound.
	Get(ctx context.Context, username string) (User, error)
	// List returns users matching the query (empty query = all).
	List(ctx context.Context, q Query) ([]User, error)
	// Create adds a new user, or ErrAlreadyExists.
	Create(ctx context.Context, u User) error
	// Update writes a user's profile fields (not the password), or ErrNotFound.
	Update(ctx context.Context, u User) error
	// SetPassword sets a user's password, or ErrNotFound.
	SetPassword(ctx context.Context, username, password string) error
	// Delete removes a user, or ErrNotFound.
	Delete(ctx context.Context, username string) error
}

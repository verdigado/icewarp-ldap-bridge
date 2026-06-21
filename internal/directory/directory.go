// Package directory defines the backend abstraction the LDAP server delegates
// to. Decoupling the protocol layer (gldap) from where entries actually live
// lets us swap a dummy in-memory store for a real IceWarp-backed one without
// touching the server.
package directory

import "errors"

// Sentinel errors a Directory may return. The server maps each to an LDAP
// result code.
var (
	ErrInvalidCredentials = errors.New("directory: invalid credentials")
	ErrNoSuchObject       = errors.New("directory: no such object")
	ErrEntryExists        = errors.New("directory: entry already exists")
)

// Scope mirrors the LDAP search scope (RFC 4511).
type Scope int

const (
	ScopeBaseObject Scope = iota
	ScopeSingleLevel
	ScopeWholeSubtree
)

// ModOp is the kind of change in a Modify operation.
type ModOp int

const (
	ModAdd ModOp = iota
	ModDelete
	ModReplace
)

// Modification is a single attribute change within a Modify operation.
type Modification struct {
	Op     ModOp
	Attr   string
	Values []string
}

// Entry is a directory entry: a distinguished name and its attributes.
// Attribute names are case-insensitive and stored lower-cased.
type Entry struct {
	DN         string
	Attributes map[string][]string
}

// Directory is the backend the LDAP server delegates to. Implementations may
// be backed by anything — an in-memory map, the IceWarp REST API, etc.
type Directory interface {
	// Bind authenticates the given DN with the supplied password.
	Bind(dn, password string) error
	// Add creates a new entry, failing if one already exists at its DN.
	Add(e Entry) error
	// Search returns entries under baseDN matching the scope and filter.
	Search(baseDN string, scope Scope, filter string) ([]Entry, error)
	// Modify applies the changes to the entry at dn.
	Modify(dn string, mods []Modification) error
	// Delete removes the entry at dn.
	Delete(dn string) error
}

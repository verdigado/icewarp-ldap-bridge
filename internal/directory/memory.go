package directory

import (
	"strings"
	"sync"
)

// Memory is a dummy, in-memory Directory implementation intended for local
// development and tests. It is safe for concurrent use.
//
// Passwords are compared in plaintext and the filter matcher only understands
// equality "(attr=value)" and presence "(attr=*)" — enough to satisfy the e2e
// suite, not a real directory.
type Memory struct {
	mu      sync.RWMutex
	entries map[string]Entry // keyed by normalized DN
}

// compile-time check that *Memory satisfies the interface.
var _ Directory = (*Memory)(nil)

// NewMemory returns an empty in-memory directory.
func NewMemory() *Memory {
	return &Memory{entries: make(map[string]Entry)}
}

// Seed inserts an entry directly, bypassing the duplicate check. It is meant
// for pre-populating fixtures (the org tree, an admin account) at startup.
func (m *Memory) Seed(e Entry) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.entries[normalizeDN(e.DN)] = normalizeEntry(e)
}

func (m *Memory) Bind(dn, password string) error {
	m.mu.RLock()
	defer m.mu.RUnlock()

	e, ok := m.entries[normalizeDN(dn)]
	if !ok {
		return ErrInvalidCredentials
	}
	for _, pw := range e.Attributes["userpassword"] {
		if pw == password {
			return nil
		}
	}
	return ErrInvalidCredentials
}

func (m *Memory) Add(e Entry) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	key := normalizeDN(e.DN)
	if _, exists := m.entries[key]; exists {
		return ErrEntryExists
	}
	m.entries[key] = normalizeEntry(e)
	return nil
}

func (m *Memory) Search(baseDN string, scope Scope, filter string) ([]Entry, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	base := normalizeDN(baseDN)
	var out []Entry
	for dn, e := range m.entries {
		if !inScope(dn, base, scope) {
			continue
		}
		if !matchFilter(filter, e) {
			continue
		}
		out = append(out, cloneEntry(e))
	}
	return out, nil
}

func (m *Memory) Modify(dn string, mods []Modification) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	key := normalizeDN(dn)
	e, ok := m.entries[key]
	if !ok {
		return ErrNoSuchObject
	}
	for _, mod := range mods {
		attr := strings.ToLower(mod.Attr)
		switch mod.Op {
		case ModReplace:
			e.Attributes[attr] = append([]string(nil), mod.Values...)
		case ModAdd:
			e.Attributes[attr] = append(e.Attributes[attr], mod.Values...)
		case ModDelete:
			delete(e.Attributes, attr)
		}
	}
	m.entries[key] = e
	return nil
}

func (m *Memory) Delete(dn string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	key := normalizeDN(dn)
	if _, ok := m.entries[key]; !ok {
		return ErrNoSuchObject
	}
	delete(m.entries, key)
	return nil
}

// --- helpers ---

// normalizeDN lower-cases the DN and trims whitespace around its RDN
// components, so "uid=Bob, dc=Example" and "uid=bob,dc=example" compare equal.
func normalizeDN(dn string) string {
	parts := strings.Split(dn, ",")
	for i, p := range parts {
		parts[i] = strings.TrimSpace(p)
	}
	return strings.ToLower(strings.Join(parts, ","))
}

// normalizeEntry returns a copy of e with attribute names lower-cased.
func normalizeEntry(e Entry) Entry {
	out := Entry{DN: e.DN, Attributes: make(map[string][]string, len(e.Attributes))}
	for k, v := range e.Attributes {
		out.Attributes[strings.ToLower(k)] = append([]string(nil), v...)
	}
	return out
}

func cloneEntry(e Entry) Entry {
	return normalizeEntry(e)
}

// inScope reports whether entryDN falls within baseDN for the given scope.
// Both DNs are expected to be normalized.
func inScope(entryDN, baseDN string, scope Scope) bool {
	switch scope {
	case ScopeBaseObject:
		return entryDN == baseDN
	case ScopeSingleLevel:
		idx := strings.Index(entryDN, ",")
		return idx >= 0 && entryDN[idx+1:] == baseDN
	case ScopeWholeSubtree:
		return entryDN == baseDN || strings.HasSuffix(entryDN, ","+baseDN)
	}
	return false
}

// matchFilter implements a deliberately minimal subset of RFC 4515: a single
// equality "(attr=value)" or presence "(attr=*)" assertion, case-insensitive.
// Compound (&|!) filters are not supported.
func matchFilter(filter string, e Entry) bool {
	filter = strings.TrimSpace(filter)
	if filter == "" {
		return true
	}
	if strings.HasPrefix(filter, "(") && strings.HasSuffix(filter, ")") {
		filter = filter[1 : len(filter)-1]
	}
	attr, val, ok := strings.Cut(filter, "=")
	if !ok {
		return false
	}
	vals, present := e.Attributes[strings.ToLower(strings.TrimSpace(attr))]
	if !present {
		return false
	}
	if strings.TrimSpace(val) == "*" {
		return true
	}
	for _, v := range vals {
		if strings.EqualFold(v, val) {
			return true
		}
	}
	return false
}

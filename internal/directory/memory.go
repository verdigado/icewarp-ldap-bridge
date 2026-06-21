package directory

import (
	"errors"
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

// matchFilter implements a subset of RFC 4515 sufficient for Keycloak's
// queries: the boolean operators (&...) (|...) (!...) over leaf assertions that
// are equality "(attr=value)", presence "(attr=*)" or substring "(attr=a*b*)".
// Matching is case-insensitive. Unparseable filters match nothing.
func matchFilter(filter string, e Entry) bool {
	filter = strings.TrimSpace(filter)
	if filter == "" {
		return true
	}
	pred, rest, err := parseFilter(filter)
	if err != nil || strings.TrimSpace(rest) != "" {
		return false
	}
	return pred(e)
}

// parseFilter parses one parenthesized filter from the front of s, returning a
// predicate, the unconsumed remainder, and any parse error.
func parseFilter(s string) (func(Entry) bool, string, error) {
	if len(s) == 0 || s[0] != '(' {
		return nil, s, errors.New("filter: expected '('")
	}
	s = s[1:] // consume '('
	if len(s) == 0 {
		return nil, s, errors.New("filter: unexpected end")
	}

	switch s[0] {
	case '&', '|', '!':
		op := s[0]
		s = s[1:]
		var preds []func(Entry) bool
		for len(s) > 0 && s[0] == '(' {
			var p func(Entry) bool
			var err error
			p, s, err = parseFilter(s)
			if err != nil {
				return nil, s, err
			}
			preds = append(preds, p)
		}
		if len(s) == 0 || s[0] != ')' {
			return nil, s, errors.New("filter: expected ')'")
		}
		s = s[1:] // consume ')'
		return combine(op, preds)

	default:
		end := strings.IndexByte(s, ')')
		if end < 0 {
			return nil, s, errors.New("filter: unterminated assertion")
		}
		pred := leafPredicate(s[:end])
		return pred, s[end+1:], nil
	}
}

func combine(op byte, preds []func(Entry) bool) (func(Entry) bool, string, error) {
	switch op {
	case '&':
		return func(e Entry) bool {
			for _, p := range preds {
				if !p(e) {
					return false
				}
			}
			return true
		}, "", nil
	case '|':
		return func(e Entry) bool {
			for _, p := range preds {
				if p(e) {
					return true
				}
			}
			return false
		}, "", nil
	default: // '!'
		if len(preds) != 1 {
			return nil, "", errors.New("filter: '!' takes exactly one filter")
		}
		p := preds[0]
		return func(e Entry) bool { return !p(e) }, "", nil
	}
}

// leafPredicate builds a predicate from a leaf assertion like "uid=jdoe",
// "objectClass=*" (presence) or "uid=jd*" (substring).
func leafPredicate(leaf string) func(Entry) bool {
	attr, val, ok := strings.Cut(leaf, "=")
	if !ok {
		return func(Entry) bool { return false }
	}
	attr = strings.ToLower(strings.TrimSpace(attr))
	val = strings.TrimSpace(val)

	return func(e Entry) bool {
		vals, present := e.Attributes[attr]
		if !present {
			return false
		}
		if val == "*" { // presence
			return true
		}
		if strings.Contains(val, "*") { // substring
			parts := strings.Split(val, "*")
			for _, v := range vals {
				if substringMatch(parts, v) {
					return true
				}
			}
			return false
		}
		for _, v := range vals { // equality
			if strings.EqualFold(v, val) {
				return true
			}
		}
		return false
	}
}

// substringMatch reports whether v matches the substring pattern given as the
// pieces between '*' wildcards (parts[0] is the required prefix, parts[last]
// the required suffix, the rest must appear in order).
func substringMatch(parts []string, v string) bool {
	lv := strings.ToLower(v)
	if !strings.HasPrefix(lv, strings.ToLower(parts[0])) {
		return false
	}
	pos := len(parts[0])
	for _, part := range parts[1 : len(parts)-1] {
		lp := strings.ToLower(part)
		idx := strings.Index(lv[pos:], lp)
		if idx < 0 {
			return false
		}
		pos += idx + len(lp)
	}
	suffix := strings.ToLower(parts[len(parts)-1])
	return len(lv)-pos >= len(suffix) && strings.HasSuffix(lv, suffix)
}

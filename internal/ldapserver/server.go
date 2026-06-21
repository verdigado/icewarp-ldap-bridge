// Package ldapserver adapts the gldap protocol server onto a
// directory.Directory backend, translating LDAP requests into backend calls
// and backend errors into LDAP result codes.
package ldapserver

import (
	"errors"
	"sync"

	"github.com/jimlambrt/gldap"
	"github.com/verdigado/icewarp-ldap-bridge/internal/directory"
)

// rootDSE is the capability advertisement returned for a Root DSE query. It
// lists the controls the server actually honors — notably paged results, which
// Keycloak probes for before deciding whether to page.
var rootDSE = map[string][]string{
	"objectClass":          {"top"},
	"supportedLDAPVersion": {"3"},
	"supportedControl":     {gldap.ControlTypePaging},
	"vendorName":           {"IceWarp LDAP Bridge"},
}

// Server is a gldap-based LDAP server backed by a directory.Directory.
type Server struct {
	dir    directory.Directory
	server *gldap.Server

	mu     sync.Mutex
	authed map[int]struct{} // connection IDs that completed a successful bind
}

// New builds a Server over dir. Extra gldap options (logging, TLS, timeouts)
// are forwarded to the underlying gldap.Server.
func New(dir directory.Directory, opts ...gldap.Option) (*Server, error) {
	s := &Server{dir: dir, authed: make(map[int]struct{})}

	gs, err := gldap.NewServer(opts...)
	if err != nil {
		return nil, err
	}

	mux, err := gldap.NewMux()
	if err != nil {
		return nil, err
	}
	if err := errors.Join(
		mux.Bind(s.bind),
		mux.Search(s.search),
		mux.Add(s.add),
		mux.Modify(s.modify),
		mux.Delete(s.delete),
	); err != nil {
		return nil, err
	}
	if err := gs.Router(mux); err != nil {
		return nil, err
	}

	s.server = gs
	return s, nil
}

// Run starts listening on addr (e.g. ":3389") and blocks until Stop is called.
func (s *Server) Run(addr string) error { return s.server.Run(addr) }

// Stop shuts the server down.
func (s *Server) Stop() error { return s.server.Stop() }

// Ready reports whether the server is accepting connections.
func (s *Server) Ready() bool { return s.server.Ready() }

// --- connection auth state ---

func (s *Server) markAuthed(connID int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.authed[connID] = struct{}{}
}

func (s *Server) isAuthed(connID int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.authed[connID]
	return ok
}

// --- handlers ---

func (s *Server) bind(w *gldap.ResponseWriter, r *gldap.Request) {
	resp := r.NewBindResponse(gldap.WithResponseCode(gldap.ResultInvalidCredentials))
	defer func() { _ = w.Write(resp) }()

	m, err := r.GetSimpleBindMessage()
	if err != nil {
		return
	}
	if err := s.dir.Bind(m.UserName, string(m.Password)); err != nil {
		return // leave the InvalidCredentials code
	}
	s.markAuthed(r.ConnectionID())
	resp.SetResultCode(gldap.ResultSuccess)
}

func (s *Server) search(w *gldap.ResponseWriter, r *gldap.Request) {
	resp := r.NewSearchDoneResponse()
	defer func() { _ = w.Write(resp) }()

	m, err := r.GetSearchMessage()
	if err != nil {
		resp.SetResultCode(gldap.ResultProtocolError)
		return
	}

	// The Root DSE (empty base, base scope) advertises server capabilities and
	// is readable without authentication — clients query it on connect.
	if m.BaseDN == "" && directory.Scope(m.Scope) == directory.ScopeBaseObject {
		_ = w.Write(r.NewSearchResponseEntry("", gldap.WithAttributes(rootDSE)))
		resp.SetResultCode(gldap.ResultSuccess)
		return
	}

	if !s.isAuthed(r.ConnectionID()) {
		resp.SetResultCode(gldap.ResultInsufficientAccessRights)
		return
	}

	entries, err := s.dir.Search(m.BaseDN, directory.Scope(m.Scope), m.Filter)
	if err != nil {
		resp.SetResultCode(resultCode(err))
		return
	}
	for _, e := range entries {
		_ = w.Write(r.NewSearchResponseEntry(e.DN, gldap.WithAttributes(e.Attributes)))
	}
	resp.SetResultCode(gldap.ResultSuccess)
}

func (s *Server) add(w *gldap.ResponseWriter, r *gldap.Request) {
	resp := r.NewResponse(
		gldap.WithApplicationCode(gldap.ApplicationAddResponse),
		gldap.WithResponseCode(gldap.ResultInsufficientAccessRights),
	)
	defer func() { _ = w.Write(resp) }()

	if !s.isAuthed(r.ConnectionID()) {
		return
	}
	m, err := r.GetAddMessage()
	if err != nil {
		resp.SetResultCode(gldap.ResultProtocolError)
		return
	}

	attrs := make(map[string][]string, len(m.Attributes))
	for _, a := range m.Attributes {
		attrs[a.Type] = a.Vals
	}
	if err := s.dir.Add(directory.Entry{DN: m.DN, Attributes: attrs}); err != nil {
		resp.SetResultCode(resultCode(err))
		return
	}
	resp.SetResultCode(gldap.ResultSuccess)
}

func (s *Server) modify(w *gldap.ResponseWriter, r *gldap.Request) {
	resp := r.NewModifyResponse(gldap.WithResponseCode(gldap.ResultInsufficientAccessRights))
	defer func() { _ = w.Write(resp) }()

	if !s.isAuthed(r.ConnectionID()) {
		return
	}
	m, err := r.GetModifyMessage()
	if err != nil {
		resp.SetResultCode(gldap.ResultProtocolError)
		return
	}

	mods := make([]directory.Modification, 0, len(m.Changes))
	for _, c := range m.Changes {
		vals := make([]string, len(c.Modification.Vals))
		for i, v := range c.Modification.Vals {
			vals[i] = unwrapBERString(v)
		}
		mods = append(mods, directory.Modification{
			Op:     modOp(c.Operation),
			Attr:   c.Modification.Type,
			Values: vals,
		})
	}
	if err := s.dir.Modify(m.DN, mods); err != nil {
		resp.SetResultCode(resultCode(err))
		return
	}
	resp.SetResultCode(gldap.ResultSuccess)
}

func (s *Server) delete(w *gldap.ResponseWriter, r *gldap.Request) {
	resp := r.NewResponse(
		gldap.WithApplicationCode(gldap.ApplicationDelResponse),
		gldap.WithResponseCode(gldap.ResultInsufficientAccessRights),
	)
	defer func() { _ = w.Write(resp) }()

	if !s.isAuthed(r.ConnectionID()) {
		return
	}
	m, err := r.GetDeleteMessage()
	if err != nil {
		resp.SetResultCode(gldap.ResultProtocolError)
		return
	}
	if err := s.dir.Delete(m.DN); err != nil {
		resp.SetResultCode(resultCode(err))
		return
	}
	resp.SetResultCode(gldap.ResultSuccess)
}

// --- mapping helpers ---

func resultCode(err error) int {
	switch {
	case errors.Is(err, directory.ErrInvalidCredentials):
		return gldap.ResultInvalidCredentials
	case errors.Is(err, directory.ErrNoSuchObject):
		return gldap.ResultNoSuchObject
	case errors.Is(err, directory.ErrEntryExists):
		return gldap.ResultEntryAlreadyExists
	default:
		return gldap.ResultOperationsError
	}
}

// unwrapBERString works around a gldap v0.1.14 bug: ModifyMessage values arrive
// still wrapped in their BER octet-string TLV (tag 0x04, a length, then the
// bytes) rather than decoded. It peels that wrapper off when present and
// returns anything else unchanged.
func unwrapBERString(v string) string {
	b := []byte(v)
	if len(b) < 2 || b[0] != 0x04 { // 0x04 == ASN.1 OCTET STRING tag
		return v
	}
	length := int(b[1])
	rest := b[2:]
	if length&0x80 != 0 { // long-form length: low 7 bits = number of length bytes
		n := length & 0x7f
		if n == 0 || n > len(rest) {
			return v
		}
		length = 0
		for i := 0; i < n; i++ {
			length = length<<8 | int(rest[i])
		}
		rest = rest[n:]
	}
	if length != len(rest) {
		return v // not the simple single-value TLV we expect; leave it alone
	}
	return string(rest)
}

func modOp(op int64) directory.ModOp {
	switch op {
	case gldap.DeleteAttribute:
		return directory.ModDelete
	case gldap.ReplaceAttribute:
		return directory.ModReplace
	default:
		return directory.ModAdd
	}
}

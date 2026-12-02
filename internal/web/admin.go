package web

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"

	"github.com/shoui000/ruboxd/internal/accounts"
)

// adminUserRow is one line of the admin's user list (mockup B-admin-usuarios).
type adminUserRow struct {
	ID          int64
	Username    string
	Detail      string // "29 avaliações · 2 convites"
	Indent      int    // 0..4, the CSS class of the tree level
	Branch      bool   // shows the "└" of invited people
	Admin       bool
	Banned      bool
	CanBeBanned bool
	CanReset    bool // another admin's link comes only from the command line (#112)
}

type adminUsersData struct {
	Tabs  adminTabs
	Users []adminUserRow
	Count int
}

// plural writes "1 avaliação" or "2 avaliações".
func plural(n int64, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// handleAdmin opens the first admin tab: Pendentes when reviews are on.
func (s *Server) handleAdmin(w http.ResponseWriter, r *http.Request) {
	if s.reviews != nil {
		http.Redirect(w, r, "/admin/pendentes", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/admin/usuarios", http.StatusSeeOther)
}

// handleAdminUsers shows the invite tree (SPEC §2, "Usuários"). The gate
// already turned away everyone who is not an admin.
func (s *Server) handleAdminUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.accounts.Users(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	tabs, err := s.tabs(r, "usuarios")
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	d := adminUsersData{Count: len(users), Tabs: tabs}
	me := userFrom(r).ID
	for _, u := range users {
		d.Users = append(d.Users, adminUserRow{
			ID:          u.ID,
			Username:    u.Username,
			Detail:      plural(u.ReviewCount, "avaliação", "avaliações") + " · " + plural(u.InviteCount, "convite", "convites"),
			Indent:      min(u.Depth, 4),
			Branch:      u.Depth > 0,
			Admin:       u.Admin,
			Banned:      u.Banned,
			CanBeBanned: !u.Admin && !u.Banned,
			CanReset:    !u.Admin || u.ID == me,
		})
	}
	p := s.pageFor(r, "Admin", "")
	p.Data = d
	s.page(w, r, http.StatusOK, "admin_users", p)
}

// banData is the ban confirmation (mockup B-admin-banir).
type banData struct {
	ID       int64
	Username string
	Invites  int      // usable invites that the ban revokes
	Invited  []string // people they invited, who keep their accounts
	Reason   string
	Error    string
	Blocked  bool // an admin: the page explains and offers no form
}

// banTarget reads the user in /admin/usuarios/{id}/banir, or answers 404.
func (s *Server) banTarget(w http.ResponseWriter, r *http.Request) (banData, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.handleNotFound(w, r)
		return banData{}, false
	}
	ctx := r.Context()
	target, err := s.accounts.ByID(ctx, id)
	if err != nil {
		s.handleNotFound(w, r)
		return banData{}, false
	}
	d := banData{ID: target.ID, Username: target.Username}
	if target.BannedAt.Valid {
		http.Redirect(w, r, "/admin/usuarios", http.StatusSeeOther)
		return banData{}, false
	}
	if target.Role == accounts.RoleAdmin || target.ID == userFrom(r).ID {
		d.Blocked = true
		d.Error = "Administradores não podem ser banidos."
	}
	invs, err := s.accounts.ListInvites(ctx, id)
	if err != nil {
		s.serverError(w, r, err)
		return banData{}, false
	}
	for _, inv := range invs {
		if inv.State == accounts.InvitePending {
			d.Invites++
		}
	}
	users, err := s.accounts.Users(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return banData{}, false
	}
	for _, u := range users {
		if u.InvitedBy == id {
			d.Invited = append(d.Invited, u.Username)
		}
	}
	return d, true
}

func (s *Server) handleBanPage(w http.ResponseWriter, r *http.Request) {
	if d, ok := s.banTarget(w, r); ok {
		s.banPage(w, r, http.StatusOK, d)
	}
}

func (s *Server) banPage(w http.ResponseWriter, r *http.Request, status int, d banData) {
	p := s.pageFor(r, "Banir "+d.Username, "")
	p.Data = d
	s.page(w, r, status, "admin_ban", p)
}

// handleBan bans the user and goes back to the list.
func (s *Server) handleBan(w http.ResponseWriter, r *http.Request) {
	d, ok := s.banTarget(w, r)
	if !ok {
		return
	}
	d.Reason = r.PostFormValue("motivo")
	admin := userFrom(r)
	res, err := s.accounts.Ban(r.Context(), *admin, d.ID, d.Reason)
	switch {
	case errors.Is(err, accounts.ErrBanReason):
		d.Error = fmt.Sprintf("Escreva o motivo, com até %d caracteres.", accounts.MaxBanReason)
		s.banPage(w, r, http.StatusUnprocessableEntity, d)
		return
	case errors.Is(err, accounts.ErrBanAdmin), errors.Is(err, accounts.ErrBanSelf):
		d.Error = "Administradores não podem ser banidos."
		s.banPage(w, r, http.StatusUnprocessableEntity, d)
		return
	case errors.Is(err, accounts.ErrForbidden):
		s.page(w, r, http.StatusForbidden, "forbidden", s.pageFor(r, "Acesso negado", ""))
		return
	case errors.Is(err, accounts.ErrUserNotFound):
		s.handleNotFound(w, r)
		return
	case err != nil:
		s.serverError(w, r, err)
		return
	}
	if !res.AlreadyBanned {
		s.log.InfoContext(r.Context(), "user banned", slog.Int64("admin_id", admin.ID), slog.Int64("user_id", d.ID),
			slog.Int64("invites_revoked", res.InvitesRevoked))
	}
	http.Redirect(w, r, "/admin/usuarios", http.StatusSeeOther)
}

// resetLinkData is the page with a new password reset link, shown once.
type resetLinkData struct {
	Username string
	Link     string
}

// handleCreateReset makes a password reset link for the user and shows it
// once (ADR 0001: only the hash is stored). The page is the POST's answer,
// so the link never goes to the session table.
func (s *Server) handleCreateReset(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.handleNotFound(w, r)
		return
	}
	ctx := r.Context()
	admin := userFrom(r)
	token, _, err := s.accounts.CreatePasswordReset(ctx, *admin, id)
	switch {
	case errors.Is(err, accounts.ErrUserNotFound):
		s.handleNotFound(w, r)
		return
	case errors.Is(err, accounts.ErrBanned):
		http.Redirect(w, r, "/admin/usuarios", http.StatusSeeOther)
		return
	case errors.Is(err, accounts.ErrForbidden), errors.Is(err, accounts.ErrResetAdmin):
		s.page(w, r, http.StatusForbidden, "forbidden", s.pageFor(r, "Acesso negado", ""))
		return
	case err != nil:
		s.serverError(w, r, err)
		return
	}
	target, err := s.accounts.ByID(ctx, id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.log.InfoContext(ctx, "password reset link created", slog.Int64("admin_id", admin.ID), slog.Int64("user_id", id))
	p := s.pageFor(r, "Link de senha", "")
	p.Data = resetLinkData{Username: target.Username, Link: s.baseURL(r) + "/redefinir?token=" + token}
	s.page(w, r, http.StatusOK, "admin_reset_link", p)
}

// adminInviteRow is one invite on the admin's page of a user's invites.
type adminInviteRow struct {
	ID int64
	inviteRow
}

type adminInvitesData struct {
	ID       int64
	Username string
	Rows     []adminInviteRow
	Pending  int
	Admin    bool // no quota: the page does not speak of one
}

// inviteOwner reads the user in /admin/usuarios/{id}/convites..., or
// answers 404.
func (s *Server) inviteOwner(w http.ResponseWriter, r *http.Request) (adminInvitesData, []accounts.Invite, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.handleNotFound(w, r)
		return adminInvitesData{}, nil, false
	}
	ctx := r.Context()
	target, err := s.accounts.ByID(ctx, id)
	if err != nil {
		s.handleNotFound(w, r)
		return adminInvitesData{}, nil, false
	}
	invs, err := s.accounts.ListInvites(ctx, id)
	if err != nil {
		s.serverError(w, r, err)
		return adminInvitesData{}, nil, false
	}
	return adminInvitesData{ID: target.ID, Username: target.Username, Admin: target.Role == accounts.RoleAdmin}, invs, true
}

// handleAdminInvites lists a user's invites, with a button to revoke each
// one still waiting for a sign-up (SPEC §2).
func (s *Server) handleAdminInvites(w http.ResponseWriter, r *http.Request) {
	d, invs, ok := s.inviteOwner(w, r)
	if !ok {
		return
	}
	now := s.clock.Now()
	for _, inv := range invs {
		row := inviteRowFor(inv, now)
		if row.Pending {
			d.Pending++
		}
		d.Rows = append(d.Rows, adminInviteRow{ID: inv.ID, inviteRow: row})
	}
	p := s.pageFor(r, "Convites de "+d.Username, "")
	p.Data = d
	s.page(w, r, http.StatusOK, "admin_invites", p)
}

// handleAdminRevokeInvite revokes one invite of the user and goes back to
// their invites. The invite must be one the user in the path created, so a
// wrong link never revokes someone else's.
func (s *Server) handleAdminRevokeInvite(w http.ResponseWriter, r *http.Request) {
	d, invs, ok := s.inviteOwner(w, r)
	if !ok {
		return
	}
	invID, err := strconv.ParseInt(r.PathValue("invite"), 10, 64)
	if err != nil || !slices.ContainsFunc(invs, func(inv accounts.Invite) bool { return inv.ID == invID }) {
		s.handleNotFound(w, r)
		return
	}
	ctx := r.Context()
	admin := userFrom(r)
	back := fmt.Sprintf("/admin/usuarios/%d/convites", d.ID)
	switch err := s.accounts.RevokeInvite(ctx, *admin, invID); {
	case errors.Is(err, accounts.ErrInviteUsed):
		// Used in the meantime: the list shows who signed up with it.
	case errors.Is(err, accounts.ErrForbidden):
		s.page(w, r, http.StatusForbidden, "forbidden", s.pageFor(r, "Acesso negado", ""))
		return
	case err != nil:
		s.serverError(w, r, err)
		return
	default:
		s.log.InfoContext(ctx, "invite revoked", slog.Int64("admin_id", admin.ID), slog.Int64("user_id", d.ID), slog.Int64("invite_id", invID))
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

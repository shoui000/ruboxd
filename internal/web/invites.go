package web

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/shoui000/ruboxd/internal/accounts"
	"github.com/shoui000/ruboxd/internal/meals"
)

// inviteRow is one line of the "Seus convites" list (mockup B-convites).
type inviteRow struct {
	Title, Detail string
	State         accounts.InviteState
	Pending       bool // the only state that asks for attention (SPEC §11.2 pill)
}

type invitesData struct {
	FormID    string // one-time id of the "Gerar convite" form
	NewLink   string // the link of the invite just created, shown once
	Quota     accounts.Quota
	Dots      []bool // one per invite of the quota, true when used
	TTLDays   int
	Rows      []inviteRow
	CanMore   bool
	Exhausted bool
}

var monthsPT = [...]string{"jan.", "fev.", "mar.", "abr.", "mai.", "jun.", "jul.", "ago.", "set.", "out.", "nov.", "dez."}

// shortDate formats t as "2 out." in America/Sao_Paulo.
func shortDate(t time.Time) string {
	l := t.In(meals.Location)
	return fmt.Sprintf("%d %s", l.Day(), monthsPT[l.Month()-1])
}

func inviteRowFor(inv accounts.Invite, now time.Time) inviteRow {
	created := "criado em " + shortDate(inv.CreatedAt)
	switch inv.State {
	case accounts.InviteUsed:
		return inviteRow{"Usado por " + inv.UsedBy, created + " · cadastro em " + shortDate(inv.UsedAt), inv.State, false}
	case accounts.InviteExpired:
		return inviteRow{"Não foi usado", created + " · expirou em " + shortDate(inv.ExpiresAt), inv.State, false}
	case accounts.InviteRevoked:
		return inviteRow{"Cancelado", created + " · cancelado em " + shortDate(inv.RevokedAt), inv.State, false}
	}
	return inviteRow{"Aguardando cadastro", created + " · expira " + expiresIn(inv.ExpiresAt.Sub(now)), inv.State, true}
}

// handleInvites shows the user's invite quota and invites (SPEC §2).
func (s *Server) handleInvites(w http.ResponseWriter, r *http.Request) {
	s.handleInvitesWith(w, r, "")
}

func (s *Server) handleInvitesWith(w http.ResponseWriter, r *http.Request, newLink string) {
	ctx := r.Context()
	user := userFrom(r)
	quota, err := s.accounts.InviteQuota(ctx, *user)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	invs, err := s.accounts.ListInvites(ctx, user.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	now := s.clock.Now()
	d := invitesData{
		NewLink:   newLink,
		Quota:     quota,
		TTLDays:   int(math.Round(s.accounts.InviteLifetime().Hours() / 24)),
		CanMore:   quota.Unlimited || quota.Left() > 0,
		Exhausted: !quota.Unlimited && quota.Left() == 0,
	}
	if !quota.Unlimited {
		for i := range quota.Limit {
			d.Dots = append(d.Dots, i < quota.Used)
		}
	}
	for _, inv := range invs {
		d.Rows = append(d.Rows, inviteRowFor(inv, now))
	}
	s.invitesPage(w, r, d)
}

func (s *Server) invitesPage(w http.ResponseWriter, r *http.Request, d invitesData) {
	if d.CanMore {
		// A fresh id per page: resubmitting an old form (F5 after
		// creating) must not spend another invite of the quota.
		id, err := randomID()
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		s.sessions.Put(r.Context(), sessionInviteForm, id)
		d.FormID = id
	}
	p := s.pageFor(r, "Convites", "convites")
	p.Data = d
	s.page(w, r, http.StatusOK, "invites", p)
}

// sessionInviteForm holds the id of the last "Gerar convite" form shown.
const sessionInviteForm = "invite_form"

func randomID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("random id: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

// handleCreateInvite creates an invite and shows its link once (ADR 0001:
// only the hash is stored, so the link cannot be shown again). The page is
// the POST's answer, not a redirect: keeping the token for a later GET
// would put it in the session table.
func (s *Server) handleCreateInvite(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	want := s.sessions.PopString(ctx, sessionInviteForm)
	if got := r.PostFormValue("form_id"); want == "" || subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
		// An old form (resubmitted with F5, or a second tab): create nothing.
		http.Redirect(w, r, "/convites", http.StatusSeeOther)
		return
	}
	user := userFrom(r)
	// The form id also goes to the database: a double tap sends the same
	// form twice before either request saves the session.
	token, _, err := s.accounts.CreateInviteOnce(ctx, *user, want)
	if errors.Is(err, accounts.ErrQuotaExhausted) || errors.Is(err, accounts.ErrDuplicateRequest) {
		http.Redirect(w, r, "/convites", http.StatusSeeOther)
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.log.InfoContext(ctx, "invite created", slog.Int64("user_id", user.ID))
	s.handleInvitesWith(w, r, s.baseURL(r)+"/cadastro?convite="+token)
}

// baseURL is RUBOXD_BASE_URL, or the address the request came to.
func (s *Server) baseURL(r *http.Request) string {
	if s.publicURL != "" {
		return strings.TrimRight(s.publicURL, "/")
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

package web

import (
	"fmt"
	"math"
	"net/http"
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
	p := s.pageFor(r, "Convites", "convites")
	p.Data = d
	s.page(w, r, http.StatusOK, "invites", p)
}

package web

import (
	"fmt"
	"net/http"
	"time"

	"github.com/shoui000/ruboxd/internal/accounts"
	"github.com/shoui000/ruboxd/internal/meals"
	"github.com/shoui000/ruboxd/internal/profile"
	"github.com/shoui000/ruboxd/internal/today"
)

// profileData is what the Profile page shows (SPEC §2, mockup B-perfil).
type profileData struct {
	Username    string
	Since       string // "set. 2026"
	InvitedBy   string
	ReviewCount int64
	AvgX2       float64
	InvitesText string // "1 de 2 usados · 1 aguardando cadastro"
	Admin       bool   // shows the shortcut to /admin
	Reviews     []profileReview
	// Truncated tells the list stopped at profile.MaxReviews.
	// TODO(#102): paginate instead.
	Truncated bool
}

type profileReview struct {
	MealID   int64
	Title    string // "Almoço de 30 nov."
	RatingX2 int
	Comment  string
	Status   string // "validada"
}

// reviewStatusPT describes a review's status to its author.
var reviewStatusPT = map[string]string{
	"valid":   "validada",
	"pending": "pendente: comeu algo diferente, aguardando revisão",
	"invalid": "invalidada pela moderação",
}

// monthYear formats t as "set. 2026" in America/Sao_Paulo.
func monthYear(t time.Time) string {
	l := t.In(meals.Location)
	return fmt.Sprintf("%s %d", monthsPT[l.Month()-1], l.Year())
}

// invitesSummary is the line under "Meus convites".
func invitesSummary(q accounts.Quota, pending int) string {
	s := fmt.Sprintf("%d de %d usados", q.Used, q.Limit)
	switch {
	case q.Unlimited && q.Used == 1:
		s = "1 criado"
	case q.Unlimited:
		s = fmt.Sprintf("%d criados", q.Used)
	}
	switch {
	case pending == 1:
		s += " · 1 aguardando cadastro"
	case pending > 1:
		s += fmt.Sprintf(" · %d aguardando cadastro", pending)
	}
	return s
}

// handleProfile shows the signed-in user's own profile.
func (s *Server) handleProfile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := userFrom(r)
	p, err := s.profiles.Load(ctx, *user)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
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
	pending := 0
	for _, inv := range invs {
		if inv.State == accounts.InvitePending {
			pending++
		}
	}
	d := profileData{
		Username:    p.Username,
		Since:       monthYear(p.Since),
		InvitedBy:   p.InvitedBy,
		ReviewCount: p.ReviewCount,
		AvgX2:       p.AvgX2,
		InvitesText: invitesSummary(quota, pending),
		Admin:       user.Role == accounts.RoleAdmin,
		Truncated:   len(p.Reviews) == profile.MaxReviews,
	}
	for _, rv := range p.Reviews {
		t, err := time.ParseInLocation(meals.DateLayout, rv.Date, meals.Location)
		if err != nil {
			s.serverError(w, r, fmt.Errorf("review of meal %d: %w", rv.MealID, err))
			return
		}
		d.Reviews = append(d.Reviews, profileReview{
			MealID:   rv.MealID,
			Title:    today.KindLabel(rv.Kind) + " de " + shortDate(t),
			RatingX2: rv.RatingX2,
			Comment:  rv.Comment,
			Status:   reviewStatusPT[rv.Status],
		})
	}
	pg := s.pageFor(r, "Perfil", "perfil")
	pg.Data = d
	s.page(w, r, http.StatusOK, "profile", pg)
}

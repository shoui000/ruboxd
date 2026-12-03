package web

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/shoui000/ruboxd/internal/accounts"
	"github.com/shoui000/ruboxd/internal/meals"
	"github.com/shoui000/ruboxd/internal/profile"
	"github.com/shoui000/ruboxd/internal/reviews"
	"github.com/shoui000/ruboxd/internal/scraper"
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
	// Older links to the next page of reviews; empty when there is none.
	Older string
	// Companions (SPEC §2, §4): the "acompanhado" share ("62%", "" without
	// reviews), the tags received and who they ate with most.
	Accompanied string
	Tags        []profileTag
	EatenWith   []profileFriend
}

// profileTag is a tag received: "leo_ec almoçou com você".
type profileTag struct {
	ReviewID int64
	Author   string
	Verb     string // "almoçou"
	When     string // "almoço de 30 nov."
}

// profileFriend is a line of "Com quem mais comeu"; Pct sizes its bar
// against the first one, in steps of 10 (a CSS class: the CSP has no
// inline styles).
type profileFriend struct {
	Username string
	Meals    int64
	Pct      int64
}

// tagVerbs say what the author did with the user, by meal.
var tagVerbs = map[scraper.Kind]string{
	scraper.Desjejum: "tomou café",
	scraper.Almoco:   "almoçou",
	scraper.Jantar:   "jantou",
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
	}
	if p.ReviewCount > 0 {
		d.Accompanied = fmt.Sprintf("%d%%", (p.Accompanied*100+p.ReviewCount/2)/p.ReviewCount)
	}
	for _, tg := range p.Tags {
		t, err := time.ParseInLocation(meals.DateLayout, tg.Date, meals.Location)
		if err != nil {
			s.serverError(w, r, fmt.Errorf("tag on review %d: %w", tg.ReviewID, err))
			return
		}
		d.Tags = append(d.Tags, profileTag{
			ReviewID: tg.ReviewID, Author: tg.Author, Verb: tagVerbs[tg.Kind],
			When: strings.ToLower(today.KindLabel(tg.Kind)) + " de " + shortDate(t),
		})
	}
	for _, c := range p.EatenWith {
		d.EatenWith = append(d.EatenWith, profileFriend{Username: c.Username, Meals: c.Meals, Pct: max(10, (c.Meals*10+p.EatenWith[0].Meals/2)/p.EatenWith[0].Meals*10)})
	}
	if d.Reviews, err = profileReviews(p.Reviews); err != nil {
		s.serverError(w, r, err)
		return
	}
	if p.MoreReviews {
		d.Older = olderHref(p.Reviews)
	}
	pg := s.pageFor(r, "Perfil", "perfil")
	pg.Data = d
	s.page(w, r, http.StatusOK, "profile", pg)
}

// handleUntag removes the user's own tag from a review ("Não estava") and
// goes back to the profile.
func (s *Server) handleUntag(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.handleNotFound(w, r)
		return
	}
	user := userFrom(r)
	err = s.reviews.Untag(r.Context(), user.ID, id)
	switch {
	case errors.Is(err, reviews.ErrNotTagged):
		s.handleNotFound(w, r)
		return
	case err != nil:
		s.serverError(w, r, err)
		return
	}
	s.log.InfoContext(r.Context(), "companion tag removed", slog.Int64("user_id", user.ID), slog.Int64("review_id", id))
	http.Redirect(w, r, "/perfil#marcacoes", http.StatusSeeOther)
}

// likesSuffix completes a review's status: " · 3 curtidas" (mockup
// B-perfil), nothing without likes.
func likesSuffix(n int64) string {
	switch n {
	case 0:
		return ""
	case 1:
		return " · 1 curtida"
	}
	return fmt.Sprintf(" · %d curtidas", n)
}

// profileReviews turns the user's reviews into lines of the list.
func profileReviews(rs []profile.Review) ([]profileReview, error) {
	out := make([]profileReview, 0, len(rs))
	for _, rv := range rs {
		t, err := time.ParseInLocation(meals.DateLayout, rv.Date, meals.Location)
		if err != nil {
			return nil, fmt.Errorf("review of meal %d: %w", rv.MealID, err)
		}
		out = append(out, profileReview{
			MealID:   rv.MealID,
			Title:    today.KindLabel(rv.Kind) + " de " + shortDate(t),
			RatingX2: rv.RatingX2,
			Comment:  rv.Comment,
			Status:   reviewStatusPT[rv.Status] + likesSuffix(rv.Likes),
		})
	}
	return out, nil
}

// olderHref links to the reviews after the last one of rs.
func olderHref(rs []profile.Review) string {
	return "/perfil/avaliacoes?antes=" + profile.CursorAfter(rs[len(rs)-1]).String()
}

// myReviewsData is a page of the user's older reviews (issue #102).
type myReviewsData struct {
	From    string // "30 nov."
	Reviews []profileReview
	Older   string
}

// handleMyReviews lists the user's reviews older than ?antes=, a cursor
// from the Profile or the previous page.
func (s *Server) handleMyReviews(w http.ResponseWriter, r *http.Request) {
	c, ok := profile.ParseCursor(r.URL.Query().Get("antes"))
	if !ok {
		s.handleNotFound(w, r)
		return
	}
	rs, more, err := s.profiles.ReviewsBefore(r.Context(), userFrom(r).ID, c)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	t, _ := time.ParseInLocation(meals.DateLayout, c.Date, meals.Location)
	d := myReviewsData{From: shortDate(t)}
	if d.Reviews, err = profileReviews(rs); err != nil {
		s.serverError(w, r, err)
		return
	}
	if more {
		d.Older = olderHref(rs)
	}
	p := s.pageFor(r, "Minhas avaliações", "perfil")
	p.Data = d
	s.page(w, r, http.StatusOK, "my_reviews", p)
}

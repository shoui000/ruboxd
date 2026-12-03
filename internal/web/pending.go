package web

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/shoui000/ruboxd/internal/accounts"
	"github.com/shoui000/ruboxd/internal/reviews"
)

// adminTabs is the tab bar of the admin pages.
type adminTabs struct {
	Current    string // pendentes, usuarios, pratos
	Pending    int
	ShowPend   bool // reviews are on
	ShowDishes bool // menus are on
}

// tabs counts the pending reviews for the tab bar.
func (s *Server) tabs(r *http.Request, current string) (adminTabs, error) {
	t := adminTabs{Current: current, ShowPend: s.reviews != nil, ShowDishes: s.menus != nil}
	if s.reviews == nil {
		return t, nil
	}
	p, err := s.reviews.Pending(r.Context())
	t.Pending = len(p)
	return t, err
}

type pendingData struct {
	Tabs  adminTabs
	Cards []pendingCard
}

type pendingCard struct {
	ID       int64
	Author   string
	When     string // "almoço de 30 nov."
	Rating   string
	Comment  string
	Version  string // "Cardápio (v2)"
	Rows     []pendingRow
	Others   string // "Outras 2 avaliações desta refeição relataram o mesmo (ana.l e bia_m)."
	MealHref string
}

type pendingRow struct {
	Label              string
	Official, Reported string
	Differs            bool
}

// handleAdminPending shows the reviews waiting for a decision (SPEC §2,
// "Pendentes"). The gate already turned away everyone who is not an admin.
func (s *Server) handleAdminPending(w http.ResponseWriter, r *http.Request) {
	pending, err := s.reviews.Pending(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	d := pendingData{Tabs: adminTabs{Current: "pendentes", Pending: len(pending), ShowPend: true, ShowDishes: s.menus != nil}}
	for _, p := range pending {
		c := pendingCard{
			ID: p.ID, Author: p.Author, When: mealWhen(p.Date, p.Kind), Rating: formatStars(p.RatingX2),
			Comment: p.Comment, Version: "Cardápio (v" + strconv.FormatInt(p.VersionNo, 10) + ")",
			MealHref: mealURL(p.MealID, 1),
		}
		for _, row := range p.Rows {
			c.Rows = append(c.Rows, pendingRow{
				Label: componentName(row.Component, row.SectionTitle), Official: joinOr(row.Official), Reported: joinOr(row.Reported), Differs: row.Differs,
			})
		}
		switch n := len(p.Others); {
		case n == 1:
			c.Others = "Outra avaliação desta refeição relatou o mesmo (" + p.Others[0] + ")."
		case n > 1:
			c.Others = "Outras " + strconv.Itoa(n) + " avaliações desta refeição relataram o mesmo (" + listPT(p.Others) + ")."
		}
		d.Cards = append(d.Cards, c)
	}
	p := s.pageFor(r, "Pendentes", "")
	p.Data = d
	s.page(w, r, http.StatusOK, "admin_pending", p)
}

// joinOr lists dish names, or "—" for none.
func joinOr(names []string) string {
	if len(names) == 0 {
		return "—"
	}
	return listPT(names)
}

// handleAdminDecide applies ?acao= (validar, promover or invalidar) to
// pending review {id} and goes back to the list. A review someone else
// decided already just leaves the list.
func (s *Server) handleAdminDecide(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.handleNotFound(w, r)
		return
	}
	decide := map[string]func() error{
		"validar":   func() error { return s.reviews.Validate(r.Context(), *userFrom(r), id) },
		"promover":  func() error { return s.reviews.Promote(r.Context(), *userFrom(r), id) },
		"invalidar": func() error { return s.reviews.Invalidate(r.Context(), *userFrom(r), id) },
	}[r.PostFormValue("acao")]
	if decide == nil {
		http.Error(w, "ação desconhecida", http.StatusBadRequest)
		return
	}
	switch err := decide(); {
	case errors.Is(err, reviews.ErrReviewNotFound):
		s.handleNotFound(w, r)
		return
	case errors.Is(err, accounts.ErrForbidden):
		s.page(w, r, http.StatusForbidden, "forbidden", s.pageFor(r, "Acesso negado", ""))
		return
	case err != nil && !errors.Is(err, reviews.ErrNotPending):
		s.serverError(w, r, err)
		return
	}
	s.log.InfoContext(r.Context(), "pending review decided", "review_id", id, "action", r.PostFormValue("acao"), "admin_id", userFrom(r).ID)
	http.Redirect(w, r, "/admin/pendentes", http.StatusSeeOther)
}

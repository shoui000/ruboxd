package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/shoui000/ruboxd/internal/accounts"
	"github.com/shoui000/ruboxd/internal/menus"
)

type adminDishesData struct {
	Tabs   adminTabs
	Dishes []menus.DishRef
	Error  string
}

// mergeData is the confirmation of a merge: what stays and what goes.
type mergeData struct {
	Keep, Gone menus.DishRef
}

// handleAdminDishes lists the dishes with the merge form (SPEC §2,
// "Pratos"). The gate already turned away everyone who is not an admin.
func (s *Server) handleAdminDishes(w http.ResponseWriter, r *http.Request) {
	dishes, err := s.menus.Dishes(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	tabs, err := s.tabs(r, "pratos")
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	p := s.pageFor(r, "Pratos · Admin", "")
	d := adminDishesData{Tabs: tabs, Dishes: dishes}
	if r.URL.Query().Get("erro") == "par" {
		d.Error = "Escolha dois pratos diferentes."
	}
	p.Data = d
	s.page(w, r, http.StatusOK, "admin_dishes", p)
}

// mergePair reads ?fica= and ?sai= (or the form fields) and finds both
// dishes. ok is false when the response was already written.
func (s *Server) mergePair(w http.ResponseWriter, r *http.Request, keepID, goneID string) (mergeData, bool) {
	keep, err1 := strconv.ParseInt(keepID, 10, 64)
	gone, err2 := strconv.ParseInt(goneID, 10, 64)
	if err1 != nil || err2 != nil || keep == gone {
		http.Redirect(w, r, "/admin/pratos?erro=par", http.StatusSeeOther)
		return mergeData{}, false
	}
	dishes, err := s.menus.Dishes(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return mergeData{}, false
	}
	var d mergeData
	for _, x := range dishes {
		switch x.ID {
		case keep:
			d.Keep = x
		case gone:
			d.Gone = x
		}
	}
	if d.Keep.ID == 0 || d.Gone.ID == 0 {
		s.handleNotFound(w, r)
		return mergeData{}, false
	}
	return d, true
}

// handleMergePage asks to confirm merging ?sai= into ?fica=.
func (s *Server) handleMergePage(w http.ResponseWriter, r *http.Request) {
	d, ok := s.mergePair(w, r, r.URL.Query().Get("fica"), r.URL.Query().Get("sai"))
	if !ok {
		return
	}
	p := s.pageFor(r, "Juntar pratos · Admin", "")
	p.Data = d
	s.page(w, r, http.StatusOK, "admin_merge", p)
}

// handleMerge merges the dish sai into fica and opens the dish that stays.
func (s *Server) handleMerge(w http.ResponseWriter, r *http.Request) {
	d, ok := s.mergePair(w, r, r.PostFormValue("fica"), r.PostFormValue("sai"))
	if !ok {
		return
	}
	admin := userFrom(r)
	if admin == nil || admin.Role != accounts.RoleAdmin {
		s.page(w, r, http.StatusForbidden, "forbidden", s.pageFor(r, "Acesso negado", ""))
		return
	}
	err := s.menus.MergeDishes(r.Context(), admin.ID, d.Keep.ID, d.Gone.ID)
	switch {
	case errors.Is(err, menus.ErrDishNotFound):
		s.handleNotFound(w, r)
		return
	case err != nil:
		s.serverError(w, r, err)
		return
	}
	s.log.InfoContext(r.Context(), "dishes merged", "kept", d.Keep.ID, "absorbed", d.Gone.ID, "admin_id", admin.ID)
	http.Redirect(w, r, "/pratos/"+url.PathEscape(strconv.FormatInt(d.Keep.ID, 10)), http.StatusSeeOther)
}

package web

import (
	"context"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// postRevoke sends the revoke button of invite inv on user id's invites
// page, with the token of that page.
func (f loginFixture) postRevoke(t *testing.T, cookie *http.Cookie, id, inv string, withCSRF bool) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{}
	if withCSRF {
		m := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindStringSubmatch(f.get(t, cookie, "/perfil").Body.String())
		if m == nil {
			t.Fatal("no csrf_token")
		}
		form.Set("csrf_token", html.UnescapeString(m[1]))
	}
	req := httptest.NewRequest(http.MethodPost, "/admin/usuarios/"+id+"/convites/"+inv+"/revogar", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)
	return rec
}

// inviteIDs returns the ids of the invites username created, oldest first.
func (f loginFixture) inviteIDs(t *testing.T, username string) []string {
	t.Helper()
	rows, err := f.db.Query(`SELECT i.id FROM invites i JOIN users u ON u.id = i.created_by WHERE u.username = ? ORDER BY i.id`, username)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, strconvID(id))
	}
	return ids
}

func TestAdminInvitesPage(t *testing.T) {
	f, ana, leo, leoID := adminSetup(t)
	ids := f.inviteIDs(t, "leo_ec") // [used by bia_m, pending]
	rec := f.get(t, ana, "/admin/usuarios/"+leoID+"/convites")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := regexp.MustCompile(`>\s+<`).ReplaceAllString(html.UnescapeString(rec.Body.String()), "><")
	for _, want := range []string{
		"<h1>Convites de leo_ec</h1>",
		"O convite não volta para a cota de leo_ec.",
		`<span class="invite-title">Usado por bia_m</span>`,
		`<span class="pill off">usado</span>`,
		`<span class="invite-title">Aguardando cadastro</span>`,
		// Revoking cannot be undone, so the button asks once more.
		`<details class="invite-confirm"><summary class="invite-revoke"><span class="when-closed">Revogar</span><span class="when-open">Cancelar</span></summary><form method="post" action="/admin/usuarios/` + leoID + `/convites/` + ids[1] + `/revogar"><input type="hidden" name="csrf_token"`,
		`aria-label="Confirmar: revogar o convite criado em `,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(body, "/convites/"+ids[0]+"/revogar") {
		t.Error("the page offers to revoke a used invite")
	}
	if code := f.get(t, leo, "/admin/usuarios/"+leoID+"/convites").Code; code != http.StatusForbidden {
		t.Errorf("regular user = %d, want 403", code)
	}
	for _, path := range []string{"/admin/usuarios/999/convites", "/admin/usuarios/abc/convites"} {
		if code := f.get(t, ana, path).Code; code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, code)
		}
	}
	// An admin has no quota, so the page does not speak of one.
	anaUser, err := f.users.ByUsername(context.Background(), "ana.l")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.users.CreateInvite(context.Background(), anaUser); err != nil {
		t.Fatal(err)
	}
	if page := html.UnescapeString(f.get(t, ana, "/admin/usuarios/"+strconvID(anaUser.ID)+"/convites").Body.String()); !strings.Contains(page, "Revogar um convite impede o cadastro com o link.") || strings.Contains(page, "cota") {
		t.Error("an admin's invites page should not speak of a quota")
	}
	list := html.UnescapeString(f.get(t, ana, "/admin/usuarios").Body.String())
	if !strings.Contains(list, `<a href="/admin/usuarios/`+leoID+`/convites" aria-label="Convites de leo_ec">Convites</a>`) {
		t.Error("the user menu lacks the Convites link")
	}
}

func TestAdminRevokeInvite(t *testing.T) {
	f, ana, leo, leoID := adminSetup(t)
	ids := f.inviteIDs(t, "leo_ec")
	anaInvite := f.inviteIDs(t, "ana.l")[0]
	pending := ids[1]

	for _, tc := range []struct {
		name   string
		cookie *http.Cookie
		id     string
		inv    string
		csrf   bool
		want   int
	}{
		{"without CSRF", ana, leoID, pending, false, http.StatusForbidden},
		{"regular user", leo, leoID, pending, true, http.StatusForbidden},
		{"missing user", ana, "999", pending, true, http.StatusNotFound},
		{"invite of another user", ana, leoID, anaInvite, true, http.StatusNotFound},
		{"missing invite", ana, leoID, "999", true, http.StatusNotFound},
		{"bad invite id", ana, leoID, "abc", true, http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if rec := f.postRevoke(t, tc.cookie, tc.id, tc.inv, tc.csrf); rec.Code != tc.want {
				t.Errorf("status = %d, want %d", rec.Code, tc.want)
			}
		})
	}
	var revoked int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM invites WHERE revoked_at IS NOT NULL`).Scan(&revoked); err != nil || revoked != 0 {
		t.Fatalf("a refused request revoked %d invites (%v)", revoked, err)
	}

	back := "/admin/usuarios/" + leoID + "/convites"
	rec := f.postRevoke(t, ana, leoID, pending, true)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != back {
		t.Fatalf("revoke = %d to %q, want 303 to %s", rec.Code, rec.Header().Get("Location"), back)
	}
	body := html.UnescapeString(f.get(t, ana, back).Body.String())
	if !strings.Contains(body, `<span class="invite-title">Cancelado</span>`) || !strings.Contains(body, "Nenhum convite aguardando cadastro.") {
		t.Error("the page does not show the invite as revoked")
	}
	var audits int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = 'invite.revoke' AND target_id = ?`, pending).Scan(&audits); err != nil || audits != 1 {
		t.Errorf("audit entries = %d (%v), want 1", audits, err)
	}
	if !strings.Contains(f.logs.String(), "invite revoked") {
		t.Errorf("no log of the revoke:\n%s", f.logs)
	}

	// A used invite stays used: the request goes back to the list.
	rec = f.postRevoke(t, ana, leoID, ids[0], true)
	if rec.Code != http.StatusSeeOther {
		t.Errorf("revoking a used invite = %d, want 303", rec.Code)
	}
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM invites WHERE revoked_at IS NOT NULL`).Scan(&revoked); err != nil || revoked != 1 {
		t.Errorf("revoked invites = %d (%v), want 1", revoked, err)
	}
}

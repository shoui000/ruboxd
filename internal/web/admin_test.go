package web

import (
	"context"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// postBan sends the ban form of user id with the token of the ban page.
func (f loginFixture) postBan(t *testing.T, cookie *http.Cookie, id, reason string, withCSRF bool) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{"motivo": {reason}}
	if withCSRF {
		// The token of the ban form itself; the profile's when the page
		// has no form (an admin's).
		re := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`)
		page := f.get(t, cookie, "/admin/usuarios/"+id+"/banir").Body.String()
		m := re.FindStringSubmatch(page)
		if !strings.Contains(page, `name="motivo"`) {
			m = re.FindStringSubmatch(f.get(t, cookie, "/perfil").Body.String())
		}
		if m == nil {
			t.Fatal("no csrf_token")
		}
		form.Set("csrf_token", html.UnescapeString(m[1]))
	}
	req := httptest.NewRequest(http.MethodPost, "/admin/usuarios/"+id+"/banir", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)
	return rec
}

// adminSetup: ana.l (admin) invited leo_ec, who invited bia_m and has one
// more invite still usable.
func adminSetup(t *testing.T) (f loginFixture, ana, leo *http.Cookie, leoID string) {
	t.Helper()
	f = newLoginFixture(t)
	id := f.signUpLeo(t)
	ctx := context.Background()
	leoUser, err := f.users.ByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	tok, _, err := f.users.CreateInvite(ctx, leoUser)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.users.SignUp(ctx, tok, "bia_m", "senha-da-bia-123"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.users.CreateInvite(ctx, leoUser); err != nil {
		t.Fatal(err)
	}
	return f, f.signIn(t, "ana.l", anaPassword), f.signIn(t, "leo_ec", leoPassword), strconvID(id)
}

func strconvID(id int64) string { return strconv.FormatInt(id, 10) }

func TestAdminUsersPage(t *testing.T) {
	f, ana, _, leoID := adminSetup(t)
	rec := f.get(t, ana, "/admin/usuarios")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	// Whitespace between tags is layout, not content.
	body := regexp.MustCompile(`>\s+<`).ReplaceAllString(html.UnescapeString(rec.Body.String()), "><")
	for _, want := range []string{
		"3 contas.",
		`<li class="depth-0"><span class="user-text"><span class="user-name">ana.l</span><span class="muted small">0 avaliações · 1 convite</span></span><span class="pill">admin</span>`,
		`<li class="depth-1"><span class="branch" aria-hidden="true">└</span><span class="user-text"><span class="user-name">leo_ec</span><span class="muted small">0 avaliações · 2 convites</span></span>`,
		`<summary aria-label="Ações para leo_ec">`,
		`<form method="post" action="/admin/usuarios/` + leoID + `/senha">`,
		`<a class="user-action" href="/admin/usuarios/` + leoID + `/banir" aria-label="Banir leo_ec">Banir</a>`,
		`<li class="depth-2">`, ">bia_m<",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(body, `aria-label="Banir ana.l"`) {
		t.Error("the page offers to ban an admin")
	}
}

func TestBanFlow(t *testing.T) {
	f, ana, leo, leoID := adminSetup(t)

	page := html.UnescapeString(f.get(t, ana, "/admin/usuarios/"+leoID+"/banir").Body.String())
	for _, want := range []string{
		"Banir leo_ec?", "As sessões de leo_ec terminam agora",
		"O convite ainda não usado é revogado (1).", "Quem leo_ec já convidou continua com a conta (bia_m).", "As avaliações de leo_ec continuam.",
		`name="motivo"`, "Banir leo_ec</button>",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("ban page lacks %q", want)
		}
	}

	// Once the pending invite expires, there is nothing left to revoke.
	f.clock.Advance(f.users.InviteLifetime() + time.Hour)
	if page := html.UnescapeString(f.get(t, ana, "/admin/usuarios/"+leoID+"/banir").Body.String()); !strings.Contains(page, "Não há convite ainda válido para revogar.") {
		t.Error("an expired invite is counted as one to revoke")
	}

	if rec := f.postBan(t, ana, leoID, "spam", false); rec.Code != http.StatusForbidden {
		t.Errorf("ban without CSRF = %d, want 403", rec.Code)
	}
	rec := f.postBan(t, ana, leoID, "   ", true)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(html.UnescapeString(rec.Body.String()), "Escreva o motivo, com até 500 caracteres.") {
		t.Errorf("ban without a reason = %d, want 422 with the message", rec.Code)
	}
	if code := f.get(t, leo, "/").Code; code != http.StatusOK {
		t.Fatalf("leo_ec was banned by a refused form (GET / = %d)", code)
	}
	if rec := f.postBan(t, leo, leoID, "eu mesmo", true); rec.Code != http.StatusForbidden {
		t.Errorf("a regular user banning = %d, want 403", rec.Code)
	}

	rec = f.postBan(t, ana, leoID, "Comentários <b>ofensivos</b>.", true)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/usuarios" {
		t.Fatalf("ban = %d to %q, want 303 to /admin/usuarios", rec.Code, rec.Header().Get("Location"))
	}
	// The open session of leo_ec ends at once.
	if rec := f.get(t, leo, "/"); rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("banned user's session: GET / = %d to %q, want a redirect to /login", rec.Code, rec.Header().Get("Location"))
	}
	var reason string
	if err := f.db.QueryRow(`SELECT json_extract(data, '$.reason') FROM audit_log WHERE action = 'user.ban'`).Scan(&reason); err != nil || reason != "Comentários <b>ofensivos</b>." {
		t.Errorf("audit reason = %q, %v", reason, err)
	}
	if !strings.Contains(f.logs.String(), "user banned") || strings.Contains(f.logs.String(), "ofensivos") {
		t.Errorf("log should record the ban without the reason:\n%s", f.logs)
	}

	list := html.UnescapeString(f.get(t, ana, "/admin/usuarios").Body.String())
	if !strings.Contains(list, `<span class="user-name is-banned">leo_ec</span>`) || !strings.Contains(list, `<span class="pill off">banido</span>`) {
		t.Error("the list does not show leo_ec as banned")
	}
	if strings.Contains(list, `aria-label="Banir leo_ec"`) {
		t.Error("the list still offers to ban leo_ec")
	}
	// The ban page of someone already banned goes back to the list.
	if rec := f.get(t, ana, "/admin/usuarios/"+leoID+"/banir"); rec.Code != http.StatusSeeOther {
		t.Errorf("ban page of a banned user = %d, want 303", rec.Code)
	}
}

func TestBanPageRefusesAdmins(t *testing.T) {
	f, ana, _, _ := adminSetup(t)
	anaUser, err := f.users.ByUsername(context.Background(), "ana.l")
	if err != nil {
		t.Fatal(err)
	}
	id := strconvID(anaUser.ID)
	body := html.UnescapeString(f.get(t, ana, "/admin/usuarios/"+id+"/banir").Body.String())
	if !strings.Contains(body, "Administradores não podem ser banidos.") || strings.Contains(body, `name="motivo"`) {
		t.Error("the ban page of an admin should explain and show no form")
	}
	if rec := f.postBan(t, ana, id, "teste", true); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("banning an admin = %d, want 422", rec.Code)
	}
}

func TestBanPageNotFound(t *testing.T) {
	f, ana, _, _ := adminSetup(t)
	for _, path := range []string{"/admin/usuarios/999/banir", "/admin/usuarios/abc/banir"} {
		if code := f.get(t, ana, path).Code; code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, code)
		}
	}
}

func TestProfileLinksToAdminOnlyForAdmins(t *testing.T) {
	f, ana, leo, _ := adminSetup(t)
	if !strings.Contains(f.get(t, ana, "/perfil").Body.String(), `href="/admin"`) {
		t.Error("admin's profile lacks the Administração link")
	}
	if strings.Contains(f.get(t, leo, "/perfil").Body.String(), `href="/admin"`) {
		t.Error("a regular user's profile links to /admin")
	}
}

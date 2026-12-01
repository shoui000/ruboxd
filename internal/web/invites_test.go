package web

import (
	"context"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shoui000/ruboxd/internal/db/dbq"
)

func TestShortDate(t *testing.T) {
	for in, want := range map[time.Time]string{
		time.Date(2026, 10, 2, 15, 0, 0, 0, time.UTC): "2 out.",
		time.Date(2026, 12, 1, 2, 0, 0, 0, time.UTC):  "30 nov.", // 23:00 in Brasília
		time.Date(2026, 3, 9, 12, 0, 0, 0, time.UTC):  "9 mar.",
	} {
		if got := shortDate(in); got != want {
			t.Errorf("shortDate(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestInvitesPageUser(t *testing.T) {
	ctx := context.Background()
	f := newLoginFixture(t)
	f.addUser(t)
	leo, err := f.users.ByUsername(ctx, "leo_ec")
	if err != nil {
		t.Fatal(err)
	}
	cookie := f.signIn(t, "leo_ec", leoPassword)

	empty := html.UnescapeString(f.get(t, cookie, "/convites").Body.String())
	for _, want := range []string{"0 de 2", "Você ainda não convidou ninguém.", "Cada pessoa pode convidar 2 pessoas no total", "expira em 14 dias", `<a href="/convites" aria-current="page">Convites</a>`} {
		if !strings.Contains(empty, want) {
			t.Errorf("empty page lacks %q", want)
		}
	}

	used, _, err := f.users.CreateInvite(ctx, leo)
	if err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(24 * time.Hour)
	if _, err := f.users.SignUp(ctx, used, "bia_m", "senha-da-bia-123"); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(24 * time.Hour)
	if _, _, err := f.users.CreateInvite(ctx, leo); err != nil {
		t.Fatal(err)
	}

	rec := f.get(t, cookie, "/convites")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := html.UnescapeString(rec.Body.String())
	for _, want := range []string{
		"2 de 2",
		`<span class="used"></span><span class="used"></span>`,
		"Você já usou seus 2 convites",
		"Aguardando cadastro", "criado em 3 dez. · expira em 14 dias", `<span class="pill">pendente</span>`,
		"Usado por bia_m", "criado em 1 dez. · cadastro em 2 dez.", `<span class="pill off">usado</span>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Index(body, "Aguardando cadastro") > strings.Index(body, "Usado por bia_m") {
		t.Error("invites are not newest first")
	}
}

func TestInvitesPageAdmin(t *testing.T) {
	f := newLoginFixture(t)
	cookie := f.signIn(t, "ana.l", anaPassword)
	body := html.UnescapeString(f.get(t, cookie, "/convites").Body.String())
	if !strings.Contains(body, "Como admin, você pode convidar quantas pessoas quiser") || strings.Contains(body, " de 2") {
		t.Error("admin page does not show an unlimited quota")
	}
	if strings.Contains(body, "quota-dots") {
		t.Error("admin page shows quota dots")
	}
}

func TestInvitesPageNeedsLogin(t *testing.T) {
	f := newLoginFixture(t)
	if rec := f.get(t, nil, "/convites"); rec.Code != http.StatusSeeOther {
		t.Errorf("without session = %d, want 303 to the login", rec.Code)
	}
}

// invitesForm GETs /convites and returns the csrf token and form id.
func (f loginFixture) invitesForm(t *testing.T, cookie *http.Cookie) (csrf, formID string) {
	t.Helper()
	body := f.get(t, cookie, "/convites").Body.String()
	c := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindStringSubmatch(body)
	id := regexp.MustCompile(`name="form_id" value="([^"]+)"`).FindStringSubmatch(body)
	if c == nil {
		t.Fatal("no csrf_token on the invites page")
	}
	if id == nil {
		return html.UnescapeString(c[1]), ""
	}
	return html.UnescapeString(c[1]), html.UnescapeString(id[1])
}

func (f loginFixture) postInvite(t *testing.T, cookie *http.Cookie, csrf, formID string) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{"csrf_token": {csrf}, "form_id": {formID}}
	req := httptest.NewRequest(http.MethodPost, "/convites", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Host = "ruboxd.example.org"
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)
	return rec
}

func TestCreateInviteShowsLinkOnce(t *testing.T) {
	ctx := context.Background()
	f := newLoginFixture(t)
	f.addUser(t)
	cookie := f.signIn(t, "leo_ec", leoPassword)
	csrf, formID := f.invitesForm(t, cookie)
	if formID == "" {
		t.Fatal("the page has no Gerar convite form")
	}

	rec := f.postInvite(t, cookie, csrf, formID)
	if rec.Code != http.StatusOK {
		t.Fatalf("create = %d", rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("the page with the link is cacheable: %q", cc)
	}
	body := html.UnescapeString(rec.Body.String())
	m := regexp.MustCompile(`id="invite-link" class="mono" readonly value="http://ruboxd\.example\.org/cadastro\?convite=([A-Za-z0-9_-]{43})"`).FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no invite link on the page:\n%s", body)
	}
	if _, err := f.users.CheckInvite(ctx, m[1]); err != nil {
		t.Errorf("the link's invite does not work: %v", err)
	}
	for _, want := range []string{"Convite criado", "Este link aparece só agora.", `data-copy="invite-link"`, "1 de 2", "Aguardando cadastro", `src="/static/copy.js?v=`} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(f.logs.String(), m[1]) {
		t.Error("the invite token was logged")
	}

	// Resubmitting the same form (F5) creates nothing.
	if rec := f.postInvite(t, cookie, csrf, formID); rec.Code != http.StatusSeeOther {
		t.Errorf("resubmit = %d, want 303", rec.Code)
	}
	// The plain page never shows a link again.
	if strings.Contains(f.get(t, cookie, "/convites").Body.String(), "invite-link") {
		t.Error("the link is shown again")
	}
	q, _ := f.users.InviteQuota(ctx, mustUser(t, f, "leo_ec"))
	if q.Used != 1 {
		t.Errorf("invites created = %d, want 1", q.Used)
	}
}

func mustUser(t *testing.T, f loginFixture, username string) dbq.User {
	t.Helper()
	u, err := f.users.ByUsername(context.Background(), username)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestCreateInviteQuotaAndForgedForm(t *testing.T) {
	ctx := context.Background()
	f := newLoginFixture(t)
	f.addUser(t)
	cookie := f.signIn(t, "leo_ec", leoPassword)

	csrf, _ := f.invitesForm(t, cookie)
	if rec := f.postInvite(t, cookie, csrf, "inventado"); rec.Code != http.StatusSeeOther {
		t.Errorf("forged form id = %d, want 303", rec.Code)
	}
	if rec := f.postInvite(t, cookie, csrf, ""); rec.Code != http.StatusSeeOther {
		t.Errorf("empty form id = %d, want 303", rec.Code)
	}
	for range 2 {
		csrf, id := f.invitesForm(t, cookie)
		if rec := f.postInvite(t, cookie, csrf, id); rec.Code != http.StatusOK {
			t.Fatalf("create = %d", rec.Code)
		}
	}
	body := f.get(t, cookie, "/convites").Body.String()
	if strings.Contains(body, `name="form_id"`) || !strings.Contains(body, `disabled aria-describedby="quota-note"`) {
		t.Error("quota exhausted but the button still works")
	}
	q, _ := f.users.InviteQuota(ctx, mustUser(t, f, "leo_ec"))
	if q.Used != 2 {
		t.Errorf("invites created = %d, want 2 (the forged forms created none)", q.Used)
	}
}

func TestCreateInviteNeedsCSRF(t *testing.T) {
	f := newLoginFixture(t)
	cookie := f.signIn(t, "ana.l", anaPassword)
	_, id := f.invitesForm(t, cookie)
	if rec := f.postInvite(t, cookie, "", id); rec.Code != http.StatusForbidden {
		t.Errorf("without CSRF = %d, want 403", rec.Code)
	}
}

func TestBaseURL(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/convites", nil)
	r.Host = "10.0.0.5:8080"
	s := &Server{}
	if got := s.baseURL(r); got != "http://10.0.0.5:8080" {
		t.Errorf("without RUBOXD_BASE_URL = %q", got)
	}
	s.publicURL = "https://ruboxd.example.org/"
	if got := s.baseURL(r); got != "https://ruboxd.example.org" {
		t.Errorf("with RUBOXD_BASE_URL = %q", got)
	}
}

func TestCreateInviteDoubleSubmit(t *testing.T) {
	// A double tap sends the same form twice at once: both requests read the
	// session before either saves it, so the session alone cannot stop the
	// second. Only one invite may be created.
	ctx := context.Background()
	f := newLoginFixture(t)
	f.addUser(t)
	cookie := f.signIn(t, "leo_ec", leoPassword)
	csrf, id := f.invitesForm(t, cookie)

	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			f.postInvite(t, cookie, csrf, id)
		}()
	}
	close(start)
	wg.Wait()
	q, _ := f.users.InviteQuota(ctx, mustUser(t, f, "leo_ec"))
	if q.Used != 1 {
		t.Errorf("one form submitted 4 times at once created %d invites, want 1", q.Used)
	}
}

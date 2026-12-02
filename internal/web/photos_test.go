package web

import (
	"bytes"
	"html"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// pngBytes is a small valid PNG upload.
func pngBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 40, 20))
	for x := range 40 {
		img.Set(x, 5, color.RGBA{200, 30, 30, 255})
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// csrfFor returns the session's CSRF token, read from the profile page.
func (f loginFixture) csrfFor(t *testing.T, cookie *http.Cookie) string {
	t.Helper()
	m := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindStringSubmatch(f.get(t, cookie, "/perfil").Body.String())
	if m == nil {
		t.Fatal("no csrf_token")
	}
	return html.UnescapeString(m[1])
}

// postPhoto uploads file as the "foto" field of meal's review page; a nil
// file sends the form without one.
func (f loginFixture) postPhoto(t *testing.T, cookie *http.Cookie, meal string, file []byte, withCSRF bool) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if withCSRF {
		if err := mw.WriteField("csrf_token", f.csrfFor(t, cookie)); err != nil {
			t.Fatal(err)
		}
	}
	if file != nil {
		fw, err := mw.CreateFormFile("foto", "IMG_0001.png")
		if err != nil {
			t.Fatal(err)
		}
		fw.Write(file)
	}
	mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/avaliar/"+meal+"/fotos", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)
	return rec
}

func (f loginFixture) postDeletePhoto(t *testing.T, cookie *http.Cookie, id, meal string) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{"csrf_token": {f.csrfFor(t, cookie)}, "refeicao": {meal}}
	req := httptest.NewRequest(http.MethodPost, "/fotos/"+id+"/apagar", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)
	return rec
}

func (f loginFixture) photoFiles(t *testing.T) int {
	t.Helper()
	n := 0
	filepath.WalkDir(f.photos, func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return err
	})
	return n
}

var photoLinkRe = regexp.MustCompile(`<a href="/fotos/([0-9a-f]{32})"><img src="/fotos/([0-9a-f]{32})" alt="Foto da sua avaliação"`)

func TestPhotoUploadAndServe(t *testing.T) {
	f, _, leo := moderationSetup(t) // leo_ec reviewed lunch (meal 1)
	rec := f.postPhoto(t, leo, "1", pngBytes(t), true)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/avaliar/1#fotos" {
		t.Fatalf("upload = %d to %q, want 303 to /avaliar/1#fotos\n%s", rec.Code, rec.Header().Get("Location"), rec.Body)
	}
	if !strings.Contains(f.logs.String(), "photo added") {
		t.Error("no log of the upload")
	}
	page := f.get(t, leo, "/avaliar/1").Body.String()
	m := photoLinkRe.FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("the review page does not show the photo:\n%s", page)
	}
	if !strings.Contains(page, `action="/fotos/`) || !strings.Contains(page, `name="refeicao" value="1"`) {
		t.Error("the photo lacks its Remover form")
	}

	for _, key := range m[1:] {
		rec := f.get(t, leo, "/fotos/"+key)
		h := rec.Header()
		if rec.Code != http.StatusOK || h.Get("Content-Type") != "image/jpeg" || h.Get("X-Content-Type-Options") != "nosniff" ||
			!strings.HasPrefix(h.Get("Cache-Control"), "private") {
			t.Errorf("GET /fotos/%s = %d %v", key, rec.Code, h)
		}
		if _, _, err := image.Decode(bytes.NewReader(rec.Body.Bytes())); err != nil {
			t.Errorf("served file is not an image: %v", err)
		}
	}
	// Only signed-in users see photos.
	if rec := f.get(t, nil, "/fotos/"+m[1]); rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("signed out: GET photo = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	for _, key := range []string{"0123456789abcdef0123456789abcdef", "..%2F..%2Fetc", "abc"} {
		if code := f.get(t, leo, "/fotos/"+key).Code; code != http.StatusNotFound {
			t.Errorf("GET /fotos/%s = %d, want 404", key, code)
		}
	}
}

func TestPhotoUploadRefuses(t *testing.T) {
	f, ana, leo := moderationSetup(t)
	f.exec(`INSERT INTO meals (id, date, kind) VALUES (9, '2026-11-30', 'almoco')`)
	f.exec(`INSERT INTO menu_versions (id, meal_id, version_no, content_hash, source, created_at, last_seen_at, is_current) VALUES (9, 9, 1, randomblob(32), 'rss', '2026-11-30', '2026-11-30', 1)`)

	if rec := f.postPhoto(t, leo, "1", pngBytes(t), false); rec.Code != http.StatusForbidden {
		t.Errorf("without CSRF = %d, want 403", rec.Code)
	}
	for _, tc := range []struct {
		name   string
		meal   string
		file   []byte
		wantIn string
	}{
		{"no file", "1", nil, msgPhotoMissing},
		{"not an image", "1", []byte("GIF89a not really"), msgPhotoFormat},
		{"broken PNG", "1", append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 40)...), "Não deu para ler"},
		{"no review of the meal", "9", pngBytes(t), msgPhotoNoReview},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := f.postPhoto(t, leo, tc.meal, tc.file, true)
			if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(html.UnescapeString(rec.Body.String()), tc.wantIn) {
				t.Errorf("status = %d, want 422 with %q", rec.Code, tc.wantIn)
			}
		})
	}
	// Three photos, then the form is gone and the server refuses.
	for range 3 {
		if rec := f.postPhoto(t, leo, "1", pngBytes(t), true); rec.Code != http.StatusSeeOther {
			t.Fatalf("upload = %d", rec.Code)
		}
	}
	if strings.Contains(f.get(t, leo, "/avaliar/1").Body.String(), `name="foto"`) {
		t.Error("the review page offers a 4th photo")
	}
	rec := f.postPhoto(t, leo, "1", pngBytes(t), true)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), msgPhotoLimit) {
		t.Errorf("4th photo = %d, want 422 with the limit", rec.Code)
	}
	if n := f.photoFiles(t); n != 6 {
		t.Errorf("%d files, want 6", n)
	}
	// Ana's review has no photos and still offers the form.
	if !strings.Contains(f.get(t, ana, "/avaliar/1").Body.String(), `enctype="multipart/form-data"`) {
		t.Error("ana.l's review page lacks the upload form")
	}
}

func TestPhotoSectionBeforeTheReview(t *testing.T) {
	f, _, leo := moderationSetup(t)
	f.exec(`DELETE FROM reviews WHERE id = 2`)
	body := html.UnescapeString(f.get(t, leo, "/avaliar/1").Body.String())
	if !strings.Contains(body, "Envie a avaliação primeiro; depois dá para pôr fotos.") || strings.Contains(body, `name="foto"`) {
		t.Error("without a review, the page should explain instead of offering the upload")
	}
}

func TestPhotoDelete(t *testing.T) {
	f, ana, leo := moderationSetup(t)
	f.postPhoto(t, leo, "1", pngBytes(t), true)
	var id string
	if err := f.db.QueryRow(`SELECT id FROM review_photos`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	// Someone else's photo: not even an admin removes it here (no reason).
	if rec := f.postDeletePhoto(t, ana, id, "1"); rec.Code != http.StatusForbidden {
		t.Errorf("admin without reason = %d, want 403", rec.Code)
	}
	if code := f.postDeletePhoto(t, leo, "999", "1").Code; code != http.StatusNotFound {
		t.Errorf("missing photo = %d, want 404", code)
	}
	rec := f.postDeletePhoto(t, leo, id, "1")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/avaliar/1#fotos" {
		t.Fatalf("delete = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	if n := f.photoFiles(t); n != 0 {
		t.Errorf("%d files left", n)
	}
	if !strings.Contains(f.logs.String(), "photo deleted") {
		t.Error("no log of the delete")
	}
}

func TestModerateDeleteReviewWithPhotos(t *testing.T) {
	f, ana, leo := moderationSetup(t)
	f.postPhoto(t, leo, "1", pngBytes(t), true)
	// The files are gone already: the review still goes, with a warning.
	if err := os.RemoveAll(f.photos); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.photos, nil, 0o600); err != nil { // a file where the directory was
		t.Fatal(err)
	}
	rec := f.postModerate(t, ana, "2", "avaliacao", "Spam.", true)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("delete review = %d, want 303", rec.Code)
	}
	if n := f.countRows(t, `SELECT COUNT(*) FROM reviews WHERE id = 2`); n != 0 {
		t.Error("the review is still there")
	}
	if !strings.Contains(f.logs.String(), "photo files left after moderation") {
		t.Errorf("no warning about the files:\n%s", f.logs)
	}
}

func TestPhotoDeleteWithFilesGone(t *testing.T) {
	f, _, leo := moderationSetup(t)
	f.postPhoto(t, leo, "1", pngBytes(t), true)
	var id string
	if err := f.db.QueryRow(`SELECT id FROM review_photos`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(f.photos); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.photos, nil, 0o600); err != nil { // a file where the directory was
		t.Fatal(err)
	}
	if rec := f.postDeletePhoto(t, leo, id, "1"); rec.Code != http.StatusSeeOther {
		t.Errorf("delete with the files gone = %d, want 303", rec.Code)
	}
	if n := f.countRows(t, `SELECT COUNT(*) FROM review_photos`); n != 0 {
		t.Error("the photo row is still there")
	}
	if !strings.Contains(f.logs.String(), "photo files left") {
		t.Errorf("no warning about the files:\n%s", f.logs)
	}
}

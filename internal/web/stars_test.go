package web

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestFormatStars(t *testing.T) {
	// Whole ratings keep the decimal, as in the mockups (B-hoje, B-perfil).
	for x2, want := range map[int]string{1: "0,5", 2: "1,0", 7: "3,5", 8: "4,0", 10: "5,0"} {
		if got := formatStars(x2); got != want {
			t.Errorf("formatStars(%d) = %q, want %q", x2, got, want)
		}
	}
	for x2, want := range map[float64]string{6.5: "3,3", 10: "5,0", 1: "0,5", 7.333: "3,7"} {
		if got := formatAvgStars(x2); got != want {
			t.Errorf("formatAvgStars(%v) = %q, want %q", x2, got, want)
		}
	}
}

func TestStarOptions(t *testing.T) {
	opts := StarInput{Name: "nota", Value: 7}.Options()
	if len(opts) != 10 {
		t.Fatalf("%d options, want 10", len(opts))
	}
	for i, o := range opts {
		if o.Value != i+1 || o.ID != "nota-"+itoa(o.Value) {
			t.Errorf("option %d = %+v", i, o)
		}
		if o.Checked != (o.Value == 7) {
			t.Errorf("option %d checked = %v", o.Value, o.Checked)
		}
	}
	if opts[0].Label != "0,5 estrela" || opts[1].Label != "1 estrela" || opts[2].Label != "1,5 estrela" ||
		opts[3].Label != "2 estrelas" || opts[9].Label != "5 estrelas" {
		t.Errorf("labels = %q %q %q %q %q", opts[0].Label, opts[1].Label, opts[2].Label, opts[3].Label, opts[9].Label)
	}
}

// renderStars renders the "stars" partial for in.
func renderStars(t *testing.T, in StarInput) string {
	t.Helper()
	srv := newTestServer(t)
	if err := srv.tpl.addPage("estrelas", `{{define "main"}}{{template "stars" .Data}}{{end}}`); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	if err := srv.tpl.render(rec, http.StatusOK, "estrelas", Page{Data: in}); err != nil {
		t.Fatal(err)
	}
	body := rec.Body.String()
	i, j := strings.Index(body, `<fieldset`), strings.Index(body, `</fieldset>`)
	if i < 0 || j < 0 {
		t.Fatal("no fieldset rendered")
	}
	return body[i : j+len(`</fieldset>`)]
}

func TestStarsPartial(t *testing.T) {
	html := renderStars(t, StarInput{Name: "nota", Legend: "Nota geral", Value: 7, Required: true})

	radios := regexp.MustCompile(`<input type="radio" id="nota-(\d+)" name="nota" value="(\d+)"( checked)? required>`).FindAllStringSubmatch(html, -1)
	if len(radios) != 10 {
		t.Fatalf("found %d required radios named nota, want 10:\n%s", len(radios), html)
	}
	for i, r := range radios {
		if r[1] != r[2] || r[2] != itoa(i+1) {
			t.Errorf("radio %d: id %s, value %s; want ascending 1..10 (arrow keys follow the DOM order)", i, r[1], r[2])
		}
		if (r[3] != "") != (i+1 == 7) {
			t.Errorf("radio %s checked = %v, want only 7", r[2], r[3] != "")
		}
	}
	for _, want := range []string{
		`<legend>Nota geral <span class="muted">· obrigatória</span></legend>`,
		`<label for="nota-7" class="star-half"><span class="sr-only">3,5 estrelas</span></label>`,
		`<label for="nota-1" class="star-half"><span class="sr-only">0,5 estrela</span></label>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(html, "Sem nota") || strings.Contains(html, "stars-sm") {
		t.Error("overall rating rendered as a clearable small input")
	}
}

func TestStarsPartialQuickRating(t *testing.T) {
	html := renderStars(t, StarInput{Name: "prato-12", Legend: "Arroz", Small: true, Clearable: true})
	for _, want := range []string{
		`<fieldset class="stars stars-sm">`,
		`<input type="radio" id="prato-12-0" name="prato-12" value="" checked>`, // no rating yet
		`<label for="prato-12-0" class="star-clear">Sem nota</label>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q in\n%s", want, html)
		}
	}
	if strings.Contains(html, "required") || strings.Contains(html, "obrigatória") {
		t.Error("optional rating marked as required")
	}
	if strings.Contains(html, `value="1" checked`) {
		t.Error("a star is checked with Value 0")
	}

	rated := renderStars(t, StarInput{Name: "prato-12", Legend: "Arroz", Small: true, Clearable: true, Value: 4})
	if strings.Contains(rated, `value="" checked`) || !strings.Contains(rated, `value="4" checked`) {
		t.Error("with a rating, the clear option is still checked")
	}
}

// The fill rules exist for every value, so each choice paints its stars.
func TestStarsCSSCoversEveryValue(t *testing.T) {
	css, err := staticFS.ReadFile("static/app.css")
	if err != nil {
		t.Fatal(err)
	}
	for v := 1; v <= 10; v++ {
		rule := `.stars-row:has(input[value="` + itoa(v) + `"]:checked) .star-half:nth-of-type(-n+` + itoa(v) + `)`
		if !strings.Contains(string(css), rule) {
			t.Errorf("app.css lacks %s", rule)
		}
	}
}

func itoa(i int) string { return strconv.Itoa(i) }

// The quick rating keeps 24px stars, but each half is a 24px-wide target
// (WCAG 2.2 2.5.8): the star is drawn across the seam of its two labels (#72).
func TestStarsCSSQuickRatingTargets(t *testing.T) {
	css, err := staticFS.ReadFile("static/app.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range []string{
		".stars-sm .star-half {\n  width: var(--star);",
		".stars-sm .star-half:nth-of-type(odd) {\n  -webkit-mask-position: calc(var(--star) / 2) center;",
		".stars-sm .star-half:nth-of-type(even) {\n  margin-right: 0;",
	} {
		if !strings.Contains(string(css), rule) {
			t.Errorf("app.css lacks\n%s", rule)
		}
	}
}

package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestReviewFormReport(t *testing.T) {
	f := newLoginFixture(t)
	f.seedToday(t) // lunch v1 (rss) and v2 (current): frango (prato principal) and a <script> dessert
	f.addUser(t)
	// An unknown section cannot be reported (Save only takes known components).
	f.exec(`INSERT INTO menu_items (menu_version_id, component, section_title, dish_id, position, tags) VALUES (2, 'outro', 'Ceia', 1, 2, '[]')`)
	leo := f.signIn(t, "leo_ec", leoPassword)

	page := flat(f.get(t, leo, "/avaliar/1").Body.String())
	if !strings.Contains(page, `<p class="report-toggle"><a href="/avaliar/1?versao=2&diferente=1">Comeu algo diferente das versões acima?</a></p>`) {
		t.Error("the form lacks the discreet link")
	}
	if strings.Contains(page, `name="diferente"`) {
		t.Error("the closed form already reports")
	}

	page = flat(f.get(t, leo, "/avaliar/1?versao=2&diferente=1").Body.String())
	for _, want := range []string{
		`<a href="/avaliar/1?versao=2&diferente=0">Cancelar — comi o que estava no cardápio</a>`,
		`<input type="hidden" name="diferente" value="1">`,
		"Preencha só o que mudou. A avaliação fica pendente até um admin revisar.",
		`<input type="hidden" name="relato-0-componente" value="prato_principal"><label class="report-field"><span class="muted">Prato principal</span><input type="text" name="relato-0-texto" value="Frango grelhado" maxlength="200" autocomplete="off"></label>`,
		`name="relato-1-texto" value="<script>alert(1)</script>"`,
		`name="relato-0-nota"`,
		">Enviar para revisão</button>",
		`href="/avaliar/1?versao=1&diferente=1"`, // switching versions keeps the report open
	} {
		if !strings.Contains(page, want) {
			t.Errorf("report form lacks %q", want)
		}
	}
	if strings.Contains(page, `name="prato-prato_principal-1"`) {
		t.Error("the report form still has the menu's dish ratings")
	}
	if strings.Contains(page, `name="relato-2-texto"`) || strings.Contains(page, `value="outro"`) {
		t.Error("the unknown section became a report field")
	}
	if raw := f.get(t, leo, "/avaliar/1?versao=2&diferente=1").Body.String(); strings.Contains(raw, `value="<script>`) {
		t.Error("a dish name was not escaped")
	}
}

func TestSaveReviewReport(t *testing.T) {
	ctx := context.Background()
	f := newLoginFixture(t)
	f.seedToday(t)
	f.addUser(t)
	leo := f.signIn(t, "leo_ec", leoPassword)
	leoUser, _ := f.users.ByUsername(ctx, "leo_ec")

	rec := f.postReview(t, leo, "1", url.Values{
		"versao": {"2"}, "nota": {"5"}, "diferente": {"1"},
		"prato-prato_principal-1": {"8"}, // ignored with a report
		"relato-0-componente":     {"prato_principal"}, "relato-0-texto": {"Peixe empanado"}, "relato-0-nota": {"3"},
		"relato-1-componente": {"sobremesa"}, "relato-1-texto": {""},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("save = %d: %s", rec.Code, rec.Body.String())
	}
	mine, err := f.reviews.Mine(ctx, leoUser.ID, 1)
	if err != nil || mine == nil {
		t.Fatal(mine, err)
	}
	if mine.Status != "pending" || len(mine.Served) != 1 || mine.Served[0].Text != "Peixe empanado" || mine.Served[0].RatingX2 != 3 || len(mine.Dishes) != 0 {
		t.Errorf("saved review = %+v", mine)
	}

	// Coming back opens the report with what was saved.
	page := flat(f.get(t, leo, "/avaliar/1").Body.String())
	if !strings.Contains(page, `name="relato-0-texto" value="Peixe empanado"`) || strings.Contains(page, `name="relato-1-texto"`) || !strings.Contains(page, "Enviar para revisão") {
		t.Error("the saved report is not shown back")
	}
	// The pill on Today says it waits for an admin.
	if !strings.Contains(f.get(t, leo, "/?refeicao=almoco").Body.String(), "aguardando revisão") {
		t.Error("Today does not mark the pending review")
	}
	// Cancelling and saving without a report makes it valid again.
	if !strings.Contains(flat(f.get(t, leo, "/avaliar/1?diferente=0").Body.String()), `name="prato-prato_principal-1"`) {
		t.Error("cancelling does not bring back the dish ratings")
	}
	f.postReview(t, leo, "1", url.Values{"versao": {"2"}, "nota": {"5"}})
	if mine, _ := f.reviews.Mine(ctx, leoUser.ID, 1); mine.Status != "valid" || len(mine.Served) != 0 {
		t.Errorf("after cancelling: %+v", mine)
	}
}

func TestSaveReviewReportErrors(t *testing.T) {
	f := newLoginFixture(t)
	f.seedToday(t)
	f.addUser(t)
	leo := f.signIn(t, "leo_ec", leoPassword)
	tests := []struct {
		name string
		form url.Values
		want string
	}{
		{"nothing said", url.Values{"relato-0-componente": {"prato_principal"}, "relato-0-texto": {" "}}, "Diga o que foi servido em pelo menos um prato."},
		{"forged component", url.Values{"relato-0-componente": {"petisco"}, "relato-0-texto": {"Coxinha"}}, "Confira os pratos relatados"},
		{"text too long", url.Values{"relato-0-componente": {"salada"}, "relato-0-texto": {strings.Repeat("a", 201)}}, "Confira os pratos relatados"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.form.Set("versao", "2")
			tt.form.Set("nota", "5")
			tt.form.Set("diferente", "1")
			rec := f.postReview(t, leo, "1", tt.form)
			page := flat(rec.Body.String())
			if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(page, tt.want) {
				t.Errorf("= %d, lacks %q", rec.Code, tt.want)
			}
			// The form comes back in report mode with what was typed.
			if !strings.Contains(page, `<input type="hidden" name="diferente" value="1">`) || !strings.Contains(page, `name="relato-0-texto"`) {
				t.Error("the report is not kept after the error")
			}
		})
	}
	// Too many rows: the form reads one more than the limit, and Save refuses.
	form := url.Values{"versao": {"2"}, "nota": {"5"}, "diferente": {"1"}}
	for i := 0; i < 25; i++ {
		form.Set(reportField(i, "componente"), "salada")
		form.Set(reportField(i, "texto"), "Couve")
	}
	if rec := f.postReview(t, leo, "1", form); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("25 rows = %d, want 422", rec.Code)
	}
	if n := f.countRows(t, `SELECT COUNT(*) FROM reviews r JOIN users u ON u.id = r.user_id WHERE u.username = 'leo_ec'`); n != 0 {
		t.Errorf("%d reviews saved by bad reports", n)
	}
}

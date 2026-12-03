package reviews

import (
	"context"
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/shoui000/ruboxd/internal/accounts"
	"github.com/shoui000/ruboxd/internal/db/dbq"
)

// pendingFixture: leo_ec and bia_m report frango instead of peixe on the
// 12-01 lunch (v2), caio.r too but an admin invalidated him; leo_ec also
// reports a juice the site does not know.
func pendingFixture(t *testing.T) (fixture, int64, int64) {
	t.Helper()
	ctx := context.Background()
	f := newFixture(t)
	f.exec(`INSERT INTO users (id, username, password_hash, role, created_at) VALUES (3, 'bia_m', 'x', 'user', ?), (4, 'caio.r', 'x', 'user', ?)`, noon, noon)
	leo, err := f.s.Save(ctx, 2, 1, Input{VersionID: 2, RatingX2: 5, Comment: "Era frango.", Different: true, Served: []ServedItem{
		{Component: "prato_principal", Text: "Frango", RatingX2: 8},
		{Component: "salada", Text: "Alface", RatingX2: 6},
		{Component: "suco", Text: "Caju", RatingX2: 4},
	}})
	if err != nil {
		t.Fatal(err)
	}
	bia, err := f.s.Save(ctx, 3, 1, Input{VersionID: 2, RatingX2: 7, Different: true, Served: []ServedItem{{Component: "prato_principal", Text: " frango "}}})
	if err != nil {
		t.Fatal(err)
	}
	caio, err := f.s.Save(ctx, 4, 1, Input{VersionID: 2, RatingX2: 3, Different: true, Served: []ServedItem{{Component: "prato_principal", Text: "Frango"}}})
	if err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE reviews SET status = 'invalid' WHERE id = ?`, caio)
	// ana.l's ordinary review is not pending.
	if _, err := f.s.Save(ctx, 1, 1, Input{VersionID: 2, RatingX2: 9}); err != nil {
		t.Fatal(err)
	}
	return f, leo, bia
}

func TestPending(t *testing.T) {
	f, leo, bia := pendingFixture(t)
	got, err := f.s.Pending(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != leo || got[1].ID != bia {
		t.Fatalf("Pending = %+v, want leo_ec's and bia_m's", got)
	}
	p := got[0]
	if p.Author != "leo_ec" || p.Date != "2026-12-01" || p.RatingX2 != 5 || p.Comment != "Era frango." || p.VersionNo != 2 {
		t.Errorf("pending = %+v", p)
	}
	wantRows := []ReportRow{
		{Component: "prato_principal", Official: []string{"Peixe"}, Reported: []string{"Frango"}, Differs: true},
		{Component: "salada", Official: []string{"Alface"}, Reported: []string{"Alface"}},
		{Component: "suco", Reported: []string{"Caju"}, Differs: true},
	}
	if diff := cmp.Diff(wantRows, p.Rows); diff != "" {
		t.Errorf("Rows (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"bia_m"}, p.Others); diff != "" {
		t.Errorf("Others (-want +got):\n%s (caio.r was invalidated)", diff)
	}
	if diff := cmp.Diff([]string{"leo_ec"}, got[1].Others); diff != "" {
		t.Errorf("bia_m's Others (-want +got):\n%s", diff)
	}
}

func TestValidateAndInvalidate(t *testing.T) {
	ctx := context.Background()
	f, leo, bia := pendingFixture(t)
	admin, user := dbq.User{ID: 1}, dbq.User{ID: 2}

	if err := f.s.Validate(ctx, user, leo); !errors.Is(err, accounts.ErrForbidden) {
		t.Errorf("a user validates: %v", err)
	}
	if err := f.s.Validate(ctx, admin, 999); !errors.Is(err, ErrReviewNotFound) {
		t.Errorf("unknown review: %v", err)
	}
	if err := f.s.Validate(ctx, admin, leo); err != nil {
		t.Fatal(err)
	}
	if n := f.count(`SELECT COUNT(*) FROM reviews WHERE id = ? AND status = 'valid' AND moderated_by = 1 AND moderated_at IS NOT NULL`, leo); n != 1 {
		t.Error("the review is not valid and signed by the admin")
	}
	// Known reported dishes keep their ratings; the unknown juice does not count.
	if n := f.count(`SELECT COUNT(*) FROM review_item_ratings WHERE review_id = ?`, leo); n != 2 ||
		f.count(`SELECT rating_x2 FROM review_item_ratings WHERE review_id = ? AND component = 'prato_principal' AND dish_id = 1`, leo) != 8 {
		t.Errorf("dish ratings after validating: %d", n)
	}
	if err := f.s.Validate(ctx, admin, leo); !errors.Is(err, ErrNotPending) {
		t.Errorf("validating twice: %v", err)
	}

	if err := f.s.Invalidate(ctx, admin, bia); err != nil {
		t.Fatal(err)
	}
	if n := f.count(`SELECT COUNT(*) FROM reviews WHERE id = ? AND status = 'invalid' AND moderated_by = 1`, bia); n != 1 {
		t.Error("bia_m's review is not invalid")
	}
	if err := f.s.Invalidate(ctx, admin, leo); !errors.Is(err, ErrNotPending) {
		t.Errorf("invalidating a valid review: %v", err)
	}
	if left, _ := f.s.Pending(ctx); len(left) != 0 {
		t.Errorf("%d still pending", len(left))
	}
	for action, id := range map[string]int64{"review.validate": leo, "review.invalidate": bia} {
		if n := f.count(`SELECT COUNT(*) FROM audit_log WHERE action = ? AND target_id = ? AND actor_id = 1 AND data NOT LIKE '%reason%'`, action, id); n != 1 {
			t.Errorf("%d %s entries in the audit log", n, action)
		}
	}
}

func TestReportRowsSameDishesInAnotherOrder(t *testing.T) {
	rows := reportRows(
		[]VersionItem{{Component: "salada", Name: "Alface"}, {Component: "salada", Name: "Tomate"}},
		[]ServedItem{{Component: "salada", Text: "tomate"}, {Component: "salada", Text: "ALFACE"}},
	)
	if len(rows) != 1 || rows[0].Differs {
		t.Errorf("rows = %+v, want one equal row", rows)
	}
}

func TestSameReports(t *testing.T) {
	// leo_ec says the prato principal had frango besides the menu's peixe.
	p := Pending{ID: 1, Rows: reportRows(
		[]VersionItem{{Component: "prato_principal", Name: "Peixe"}, {Component: "salada", Name: "Alface"}},
		[]ServedItem{{Component: "prato_principal", Text: "Peixe"}, {Component: "prato_principal", Text: "Frango"}, {Component: "salada", Text: "Alface"}},
	)}
	meal := []dbq.ListMealReportsRow{
		{ReviewID: 1, Username: "leo_ec", Component: "prato_principal", RawText: "Frango"}, // himself
		{ReviewID: 2, Username: "bia_m", Component: "prato_principal", RawText: "Peixe"},   // only the menu's dish
		{ReviewID: 3, Username: "caio.r", Component: "salada", RawText: "Alface"},          // a row that did not change
		{ReviewID: 4, Username: "duda_s", Component: "sobremesa", RawText: "Frango"},       // another component
		{ReviewID: 5, Username: "enzo.p", Component: "prato_principal", RawText: "FRANGO"},
		{ReviewID: 6, Username: "enzo.p", Component: "prato_principal", RawText: "frango"}, // once each
	}
	if diff := cmp.Diff([]string{"enzo.p"}, sameReports(p, meal)); diff != "" {
		t.Errorf("sameReports (-want +got):\n%s", diff)
	}
}

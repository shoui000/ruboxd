package reviews

import (
	"context"
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestParseCompanions(t *testing.T) {
	for in, want := range map[string][]string{
		"":                         nil,
		"@ana.l, bia_m":            {"ana.l", "bia_m"},
		"  BIA_M  bia_m;@Leo_EC\n": {"bia_m", "leo_ec"},
		",,, @ ;":                  nil,
	} {
		if got := ParseCompanions(in); !cmp.Equal(got, want) {
			t.Errorf("ParseCompanions(%q) = %q, want %q", in, got, want)
		}
	}
	if got := ParseCompanions("ana.l", "bia_m ana.l"); !cmp.Equal(got, []string{"ana.l", "bia_m"}) {
		t.Errorf("several fields = %q", got)
	}
}

// companionFixture adds bia_m (3) and a banned caio (4) to the fixture.
func companionFixture(t *testing.T) fixture {
	t.Helper()
	f := newFixture(t)
	f.exec(`INSERT INTO users (id, username, password_hash, role, created_at, banned_at) VALUES
		(3, 'bia_m', 'x', 'user', ?1, NULL), (4, 'caio', 'x', 'user', ?1, ?1)`, noon)
	return f
}

func lunchWith(companions []string, extra int) Input {
	return Input{VersionID: 2, RatingX2: 7, Companions: companions, Extra: extra}
}

func TestSaveCompanions(t *testing.T) {
	ctx := context.Background()
	f := companionFixture(t)
	// leo_ec tags himself too: skipped, not an error.
	if _, err := f.s.Save(ctx, 2, 1, lunchWith([]string{"@bia_m, ANA.L leo_ec"}, 2)); err != nil {
		t.Fatal(err)
	}
	r, err := f.s.Mine(ctx, 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !cmp.Equal(r.Companions, []string{"ana.l", "bia_m"}) || r.Extra != 2 {
		t.Errorf("companions = %q +%d, want [ana.l bia_m] +2", r.Companions, r.Extra)
	}
	// Saving again replaces them.
	if _, err := f.s.Save(ctx, 2, 1, lunchWith([]string{"bia_m"}, 0)); err != nil {
		t.Fatal(err)
	}
	r, _ = f.s.Mine(ctx, 2, 1)
	if !cmp.Equal(r.Companions, []string{"bia_m"}) || r.Extra != 0 {
		t.Errorf("after editing: companions = %q +%d", r.Companions, r.Extra)
	}
}

func TestSaveCompanionsRejects(t *testing.T) {
	ctx := context.Background()
	many := []string{}
	for i := range MaxCompanions + 1 {
		name := "user" + itoa(i)
		many = append(many, name)
	}
	for _, tc := range []struct {
		name string
		in   Input
		want error
		bad  *CompanionError
	}{
		{"unknown and banned", lunchWith([]string{"ninguem caio bia_m"}, 0), nil, &CompanionError{Unknown: []string{"ninguem", "caio"}}},
		{"too many", lunchWith(many, 0), ErrTooManyCompanions, nil},
		{"negative extra", lunchWith(nil, -1), ErrExtra, nil},
		{"extra too big", lunchWith(nil, MaxExtra+1), ErrExtra, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := companionFixture(t)
			for i := range MaxCompanions + 1 {
				f.exec(`INSERT INTO users (id, username, password_hash, role, created_at) VALUES (?, ?, 'x', 'user', ?)`, 10+i, "user"+itoa(i), noon)
			}
			_, err := f.s.Save(ctx, 2, 1, tc.in)
			if tc.bad != nil {
				var ce *CompanionError
				if !errors.As(err, &ce) || !cmp.Equal(ce, tc.bad) {
					t.Fatalf("err = %v, want %+v", err, tc.bad)
				}
			} else if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if n := f.count(`SELECT COUNT(*) FROM reviews`); n != 0 {
				t.Error("a refused review was saved")
			}
		})
	}
	// The limits themselves are accepted.
	f := companionFixture(t)
	for i := range MaxCompanions {
		f.exec(`INSERT INTO users (id, username, password_hash, role, created_at) VALUES (?, ?, 'x', 'user', ?)`, 10+i, "user"+itoa(i), noon)
	}
	if _, err := f.s.Save(ctx, 2, 1, lunchWith(many[:MaxCompanions], MaxExtra)); err != nil {
		t.Errorf("10 companions and +20: %v", err)
	}
}

func TestUntag(t *testing.T) {
	ctx := context.Background()
	f := companionFixture(t)
	id, err := f.s.Save(ctx, 2, 1, lunchWith([]string{"bia_m ana.l"}, 0))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.s.Untag(ctx, 3, id); err != nil {
		t.Fatal(err)
	}
	r, _ := f.s.Mine(ctx, 2, 1)
	if !cmp.Equal(r.Companions, []string{"ana.l"}) {
		t.Errorf("after untag: %q", r.Companions)
	}
	if err := f.s.Untag(ctx, 3, id); !errors.Is(err, ErrNotTagged) {
		t.Errorf("second untag: err = %v, want ErrNotTagged", err)
	}
	// The author cannot tag bia_m there again...
	_, err = f.s.Save(ctx, 2, 1, lunchWith([]string{"bia_m ana.l"}, 0))
	var ce *CompanionError
	if !errors.As(err, &ce) || !cmp.Equal(ce.Declined, []string{"bia_m"}) {
		t.Errorf("tagging again: err = %v, want bia_m declined", err)
	}
	// ...but keeps editing the review without her.
	if _, err := f.s.Save(ctx, 2, 1, lunchWith([]string{"ana.l"}, 1)); err != nil {
		t.Errorf("editing without bia_m: %v", err)
	}
	// The decline is per review: another meal may tag her.
	f.exec(`INSERT INTO reviews (id, user_id, meal_id, menu_version_id, rating_x2, created_at, updated_at) VALUES (60, 2, 2, 3, 6, ?1, ?1)`, noon)
	if err := f.s.Untag(ctx, 3, 60); !errors.Is(err, ErrNotTagged) {
		t.Errorf("untag where never tagged: err = %v", err)
	}
	if n := f.count(`SELECT COUNT(*) FROM review_companion_declines`); n != 1 {
		t.Errorf("%d declines, want 1", n)
	}
}

func TestTaggableUsernames(t *testing.T) {
	f := companionFixture(t)
	got, err := f.s.TaggableUsernames(context.Background())
	if err != nil || !cmp.Equal(got, []string{"ana.l", "bia_m", "leo_ec"}) {
		t.Errorf("TaggableUsernames = %q, %v; want everyone not banned", got, err)
	}
}
